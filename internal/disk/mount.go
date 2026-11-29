package disk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"ddeck/internal/i18n"
)

// MountRoot is where ddeck mounts partitions chosen in the file browser.
const MountRoot = "/mnt/ddeck"

// notMountable are filesystem types ddeck does not offer to mount, with the reason.
var notMountable = map[string][2]string{
	"swap":              {"swap", "swap"},
	"crypto_LUKS":       {"encrypted (LUKS)", "chiffrée (LUKS)"},
	"LVM2_member":       {"LVM volume", "volume LVM"},
	"linux_raid_member": {"RAID member", "membre RAID"},
	"zfs_member":        {"ZFS pool", "pool ZFS"},
	"BitLocker":         {"encrypted (BitLocker)", "chiffrée (BitLocker)"},
}

// Mountable tells whether ddeck can mount a filesystem type, and if not, why.
func Mountable(fstype string) (bool, string) {
	if fstype == "" {
		return false, i18n.S("no filesystem", "aucun système de fichiers")
	}
	if r, ok := notMountable[fstype]; ok {
		return false, i18n.S(r[0], r[1])
	}
	return true, ""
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
		return "", fmt.Errorf("%s", oneLine(out))
	}
	return dir, nil
}

// Unmount flushes and unmounts dir, then removes it if it is empty.
func Unmount(dir string) error {
	exec.Command("sync", "-f", dir).Run()
	if out, err := exec.Command("umount", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("%s", oneLine(out))
	}
	os.Remove(dir) // only succeeds if empty
	return nil
}

// oneLine turns command output into a single line, for the status bar.
func oneLine(out []byte) string { return strings.Join(strings.Fields(string(out)), " ") }
