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
	if err := os.WriteFile(f, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(f, size); err != nil {
		t.Fatal(err)
	}
	dev := sh(t, "losetup", "-f", "--show", f)
	t.Cleanup(func() { exec.Command("losetup", "-d", dev).Run() })
	return dev
}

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
	j := NewJob(1, src, dst, plan)
	run(t, j, false)
	if j.Status != Done {
		t.Fatalf("status %v: %s", j.Status, j.Err)
	}
	if v := run(t, j, true).(VerifyDoneMsg); v.MismatchAt != -1 || v.Err != nil {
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

	src := blockDisk("/dev/mapper/"+name, sectors*512)
	dst := blockDisk(loopDev(t, sectors*512, nil), sectors*512)
	j := NewJob(1, src, dst, Optimize(src, dst))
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
