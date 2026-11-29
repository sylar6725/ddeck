package disk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// MountRoot is where ddeck mounts partitions chosen in the file browser.
const MountRoot = "/mnt/ddeck"

// Volume is a partition (or a whole disk without partitions) holding a filesystem.
type Volume struct {
	Path   string // /dev/sdb1
	Disk   string // /dev/sdb
	FSType string
	Size   int64
	Label  string // model of the disk
}

// notMountable are filesystem types ddeck does not offer to mount.
var notMountable = map[string]bool{
	"swap": true, "crypto_LUKS": true, "LVM2_member": true,
	"linux_raid_member": true, "zfs_member": true, "BitLocker": true,
}

// MountableVolumes lists unmounted filesystems of the given disks.
// skip returns true for disks that must not be offered (source disk, busy disk…).
func MountableVolumes(disks []Disk, skip func(Disk) bool) []Volume {
	var out []Volume
	for _, d := range disks {
		if d.IsImage() || skip(d) {
			continue
		}
		if len(d.Parts) == 0 {
			if d.FSType != "" && !notMountable[d.FSType] && len(d.Mountpoints) == 0 {
				out = append(out, Volume{Path: d.Path, Disk: d.Path, FSType: d.FSType, Size: d.Size, Label: d.Label()})
			}
			continue
		}
		for _, p := range d.Parts {
			if p.FSType != "" && !notMountable[p.FSType] && len(p.Mountpoints) == 0 {
				out = append(out, Volume{Path: p.Path, Disk: d.Path, FSType: p.FSType, Size: p.Size, Label: d.Label()})
			}
		}
	}
	return out
}

// MountDir is the directory where Mount puts a volume.
func MountDir(dev string) string { return filepath.Join(MountRoot, filepath.Base(dev)) }

// Mount mounts dev under MountRoot (read-only if ro) and returns the directory.
func Mount(dev string, ro bool) (string, error) {
	dir := MountDir(dev)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	args := []string{dev, dir}
	if ro {
		args = []string{"-o", "ro", dev, dir}
	}
	if out, err := exec.Command("mount", args...).CombinedOutput(); err != nil {
		os.Remove(dir)
		return "", fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return dir, nil
}

// Unmount flushes and unmounts dir, then removes it if it is empty.
func Unmount(dir string) error {
	exec.Command("sync", "-f", dir).Run()
	if out, err := exec.Command("umount", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	os.Remove(dir) // only succeeds if empty
	return nil
}
