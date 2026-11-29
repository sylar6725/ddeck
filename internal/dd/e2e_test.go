//go:build e2e

// End-to-end tests on real block devices. They need root, losetup and dmsetup:
//
//	sudo go test -tags e2e ./internal/dd/
package dd

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ddeck/internal/disk"
)

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// loopDev creates a loop device of size bytes, filled with data if not nil.
func loopDev(t *testing.T, size int64, data []byte) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "disk.raw")
	fh, err := os.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(size); err != nil {
		t.Fatal(err)
	}
	// The loop device may read the backing file with direct I/O: flush it first.
	if err := fh.Sync(); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	dev := sh(t, "losetup", "-f", "--show", f)
	t.Cleanup(func() { exec.Command("losetup", "-d", dev).Run() })
	settle()
	return dev
}

// settle waits for udev to create the device nodes.
func settle() { exec.Command("udevadm", "settle").Run() }

func needRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
}

func blockDisk(path string, size int64) disk.Disk {
	return disk.Disk{Name: filepath.Base(path), Path: path, Type: "disk", Size: size, LogSec: 512, PhySec: 512}
}

// A disk whose size is not a multiple of bs, cloned to a disk of the same size:
// conv=sync must not write past the end.
func TestE2ESameSizeClone(t *testing.T) {
	needRoot(t)
	size := int64(50<<20 + 3*512)
	data := make([]byte, size)
	rand.Read(data)
	src := blockDisk(loopDev(t, size, data), size)
	dst := blockDisk(loopDev(t, size, nil), size)

	plan := Optimize(src, dst)
	if len(plan.Tail) == 0 {
		t.Fatal("expected a tail copy")
	}
	t.Log(plan.Command())
	j := NewJob(1, src, dst, plan)
	run(t, j, false)
	if j.Status != Done {
		t.Fatalf("status %v: %s", j.Status, j.Err)
	}
	if v := run(t, j, true).(VerifyDoneMsg); v.MismatchAt != -1 || v.Err != nil {
		t.Logf("cmp: %s", cmpOut(src.Path, dst.Path))
		t.Fatalf("verify: %+v", v)
	}
}

// Unreadable sectors: the copy goes on, counts the errors and fills with zeros.
func TestE2EBadSectors(t *testing.T) {
	needRoot(t)
	const sectors = 32 << 11 // 32 MiB
	data := bytes.Repeat([]byte{0xAB}, sectors*512)
	under := loopDev(t, sectors*512, data)

	// 1 MiB of errors in the middle of the disk.
	name := fmt.Sprintf("ddeck-bad-%d", os.Getpid())
	table := fmt.Sprintf("0 16384 linear %s 0\n16384 2048 error\n18432 %d linear %s 18432\n",
		under, sectors-18432, under)
	cmd := exec.Command("dmsetup", "create", name)
	cmd.Stdin = strings.NewReader(table)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dmsetup: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("dmsetup", "remove", name).Run() })
	settle()
	probe, _ := exec.Command(ddName(), "if=/dev/mapper/"+name, "of=/dev/null", "bs=1M", "skip=8", "count=1").CombinedOutput()
	t.Logf("direct dd on the bad area: %s", strings.TrimSpace(string(probe)))

	src := blockDisk("/dev/mapper/"+name, sectors*512)
	dst := blockDisk(loopDev(t, sectors*512, nil), sectors*512)
	plan := Optimize(src, dst)
	t.Log(plan.Command())
	j := NewJob(1, src, dst, plan)
	run(t, j, false)
	if j.Status != Done {
		t.Fatalf("status %v: %s", j.Status, j.Err)
	}
	if j.ReadErrors == 0 {
		t.Fatal("read errors not counted")
	}
	got, err := os.ReadFile(dst.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:8<<20], data[:8<<20]) || !bytes.Equal(got[len(got)-8<<20:], data[len(data)-8<<20:]) {
		t.Fatal("data around the bad area was not copied")
	}
	if !bytes.Equal(got[8<<20:9<<20], make([]byte, 1<<20)) {
		t.Fatal("bad area not filled with zeros")
	}
	t.Logf("%d read errors", j.ReadErrors)
}

func cmpOut(a, b string) string {
	out, _ := exec.Command("cmp", a, b).CombinedOutput()
	return strings.TrimSpace(string(out))
}
