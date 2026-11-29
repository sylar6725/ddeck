//go:build e2e

// End-to-end test on a real block device. It needs root, losetup, sfdisk and mkfs.ext4:
//
//	sudo go test -tags e2e ./internal/disk/
package disk

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2EFormatBlankDisk(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if !HasFormatTools() {
		t.Skip("sfdisk or mkfs.ext4 missing")
	}
	f := filepath.Join(t.TempDir(), "blank.raw")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(f, 64<<20); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("losetup", "-f", "-P", "--show", f).Output() // -P: partitions show up
	if err != nil {
		t.Fatal(err)
	}
	dev := strings.TrimSpace(string(out))
	t.Cleanup(func() { exec.Command("losetup", "-d", dev).Run() })

	part, err := Format(dev)
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := exec.Command("blkid", "-o", "value", "-s", "TYPE", part).Output()
	label, _ := exec.Command("blkid", "-o", "value", "-s", "LABEL", part).Output()
	if strings.TrimSpace(string(fs)) != "ext4" || strings.TrimSpace(string(label)) != FormatLabel {
		t.Fatalf("%s: type %q label %q", part, fs, label)
	}
	dir, err := Mount(part, false)
	if err != nil {
		t.Fatal(err)
	}
	defer Unmount(dir)
	if err := os.WriteFile(filepath.Join(dir, "probe"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("partition not writable: %v", err)
	}
	if err := Unmount(dir); err != nil {
		t.Fatal(err)
	}
}
