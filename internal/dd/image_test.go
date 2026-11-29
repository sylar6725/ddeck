package dd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ddeck/internal/disk"
)

func TestIsReadError(t *testing.T) {
	for _, l := range []string{
		"dd: error reading '/dev/sda': Input/output error",
		"gnudd: error reading '/dev/sda': Input/output error", // Ubuntu 26.04
	} {
		if !IsReadError(l) {
			t.Errorf("read error not recognized: %s", l)
		}
	}
	if IsReadError("1024 bytes (1.0 kB) copied, 1 s, 1 kB/s") {
		t.Error("progress line taken as a read error")
	}
}

func TestOptimizeModes(t *testing.T) {
	src := disk.Disk{Name: "sda", Path: "/dev/sda", Tran: "sata", Type: "disk", Rota: true, Size: 1000}
	dst := disk.Disk{Name: "sdb", Path: "/dev/sdb", Tran: "sata", Type: "disk", Rota: true, Size: 1000}

	p := Optimize(src, dst)
	if p.Mode != DiskToDisk || !strings.Contains(p.Command(), "conv=noerror,sync,fsync") {
		t.Errorf("disk→disk: %s", p.Command())
	}

	b := Optimize(src, disk.NewImage("/mnt/x/dd-sda.img.zst", 1000))
	cmd := b.Command()
	if b.Mode != Backup || !b.Compressed || strings.Contains(cmd, "of=") || strings.Contains(cmd, "oflag") ||
		!strings.Contains(cmd, "conv=noerror,sync ") || !strings.Contains(cmd, "| zstd") || !strings.Contains(cmd, "--stream-size=1000") {
		t.Errorf("backup: %s", cmd)
	}

	r := Optimize(disk.NewImage("/mnt/x/dd-sda.img", 1000), dst)
	cmd = r.Command()
	if r.Mode != Restore || r.Compressed || !strings.Contains(cmd, "if=/mnt/x/dd-sda.img") ||
		strings.Contains(cmd, "noerror") || strings.Contains(cmd, "iflag=fullblock,direct") || !strings.Contains(cmd, "oflag=direct") {
		t.Errorf("restore: %s", cmd)
	}

	rz := Optimize(disk.NewImage("/mnt/x/dd-sda.img.zst", 1000), dst)
	if cmd := rz.Command(); !strings.HasPrefix(cmd, "zstd -dc /mnt/x/dd-sda.img.zst | "+ddName()+" of=/dev/sdb") || strings.Contains(cmd, "if=") {
		t.Errorf("compressed restore: %s", cmd)
	}
}

func TestCompare(t *testing.T) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte("0123456789"), 100_000)
	a, b := filepath.Join(dir, "a.img"), filepath.Join(dir, "b.img")
	os.WriteFile(a, data, 0o644)
	os.WriteFile(b, data, 0o644)
	src, dst := disk.NewImage(a, int64(len(data))), disk.NewImage(b, int64(len(data)))

	at, err := compare(context.Background(), src, dst, src.Size, 4096, func(int64, float64) {})
	if err != nil || at != -1 {
		t.Fatalf("identical files: at=%d err=%v", at, err)
	}
	changed := bytes.Clone(data)
	changed[123_456] ^= 0xff
	os.WriteFile(b, changed, 0o644)
	if at, err := compare(context.Background(), src, dst, src.Size, 4096, func(int64, float64) {}); err != nil || at != 123_456 {
		t.Fatalf("mismatch: at=%d err=%v", at, err)
	}
}

// run starts the job and waits for its DoneMsg (or VerifyDoneMsg when verify).
func run(t *testing.T, j *Job, verify bool) any {
	t.Helper()
	msgs := make(chan any, 1000)
	send := func(m any) { msgs <- m }
	if verify {
		j.StartVerify(send)
	} else if err := j.Start(send); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(60 * time.Second)
	for {
		select {
		case m := <-msgs:
			switch m := m.(type) {
			case ProgressMsg:
				j.Apply(m)
			case DoneMsg:
				j.Finish(m)
				return m
			case VerifyDoneMsg:
				j.FinishVerify(m)
				return m
			}
		case <-timeout:
			t.Fatal("timeout")
		}
	}
}

func noDirect(p Plan) Plan { // tmpfs refuses O_DIRECT
	strip := func(in []string) []string {
		var out []string
		for _, a := range in {
			a = strings.Replace(a, ",direct", "", 1)
			if a != "oflag=direct" {
				out = append(out, a)
			}
		}
		return out
	}
	p.Args, p.Tail = strip(p.Args), strip(p.Tail)
	return p
}

func backupData(t *testing.T) (string, []byte) {
	if _, gnu := Binary(); !gnu {
		t.Skip("GNU dd absent")
	}
	dir := t.TempDir()
	data := bytes.Repeat([]byte("ddeck image "), 1<<19) // 6 MiB
	src := filepath.Join(dir, "disk.raw")
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, data
}

func TestBackupAndVerify(t *testing.T) {
	dir, data := backupData(t)
	src := disk.Disk{Name: "loop9", Path: filepath.Join(dir, "disk.raw"), Type: "loop", Model: "Test Disk", Serial: "S123", Size: int64(len(data))}
	img := disk.NewImage(filepath.Join(dir, "dd-loop9-test.img"), src.Size)
	j := NewJob(1, src, img, noDirect(Optimize(src, img)))

	done := run(t, j, false).(DoneMsg)
	if j.Status != Done {
		t.Fatalf("status %v: %s", j.Status, j.Err)
	}
	got, _ := os.ReadFile(img.Path)
	if !bytes.Equal(got, data) {
		t.Fatal("image differs from the disk")
	}
	want := sha256.Sum256(data)
	if done.SHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("sha256 %s", done.SHA256)
	}
	info, err := os.ReadFile(InfoPath(img.Path))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Test Disk", "S123", done.SHA256, statusComplete} {
		if !strings.Contains(string(info), s) {
			t.Errorf("info file lacks %q:\n%s", s, info)
		}
	}
	if sum, ok := ReadInfoSummary(img.Path); !ok || sum.Incomplete || len(sum.Lines) == 0 {
		t.Errorf("summary %+v", sum)
	}

	v := run(t, j, true).(VerifyDoneMsg)
	if v.Err != nil || v.MismatchAt != -1 || j.VerifyState != VerifyOK {
		t.Fatalf("verify: %+v state %v", v, j.VerifyState)
	}
}

func TestCompressedBackupRestore(t *testing.T) {
	dir, data := backupData(t)
	if !disk.HasZstd() {
		t.Skip("zstd absent")
	}
	src := disk.Disk{Name: "loop9", Path: filepath.Join(dir, "disk.raw"), Type: "loop", Size: int64(len(data))}
	img := disk.NewImage(filepath.Join(dir, "dd-loop9.img.zst"), src.Size)
	j := NewJob(1, src, img, noDirect(Optimize(src, img)))
	run(t, j, false)
	if j.Status != Done {
		t.Fatalf("backup %v: %s", j.Status, j.Err)
	}
	if size, err := disk.ImageSize(img.Path); err != nil || size != src.Size {
		t.Fatalf("image size %d %v", size, err)
	}
	if v := run(t, j, true).(VerifyDoneMsg); v.MismatchAt != -1 || v.Err != nil {
		t.Fatalf("verify compressed: %+v", v)
	}

	out := filepath.Join(dir, "restored.raw")
	os.WriteFile(out, nil, 0o644)
	dst := disk.Disk{Name: "loop8", Path: out, Type: "loop", Size: src.Size}
	r := NewJob(2, img, dst, noDirect(Optimize(img, dst)))
	run(t, r, false)
	if r.Status != Done {
		t.Fatalf("restore %v: %s", r.Status, r.Err)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, data) {
		t.Fatal("restored data differs")
	}
}

func TestIsGNUVersion(t *testing.T) {
	cases := map[string]bool{
		"dd (GNU coreutils) 9.4\nCopyright (C) 2023 Free Software Foundation, Inc.":                                  true,
		"dd (coreutils) 9.7\nPackaged by Ubuntu (9.7-3ubuntu2.1)\nCopyright (C) 2025 Free Software Foundation, Inc.": true,
		"dd (uutils coreutils) 0.10.0": false,
		"BusyBox v1.36.1":              false,
	}
	for out, want := range cases {
		if isGNUVersion(out) != want {
			t.Errorf("%q: want %v", out, want)
		}
	}
}
