package disk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"ddeck/internal/i18n"
)

// An image file is represented as a Disk with Type "image": Path is the file,
// Name its base name and Size the size of the disk data it holds.

// NewImage describes an image file holding size bytes of disk data.
func NewImage(path string, size int64) Disk {
	return Disk{Name: filepath.Base(path), Path: path, Type: "image", Size: size}
}

// IsImage is true for an image file.
func (d Disk) IsImage() bool { return d.Type == "image" }

// Compressed is true for a zstd-compressed image (.zst).
func (d Disk) Compressed() bool { return d.IsImage() && IsCompressedImage(d.Path) }

// IsCompressedImage tells from the file name whether an image is zstd-compressed.
func IsCompressedImage(path string) bool { return strings.HasSuffix(strings.ToLower(path), ".zst") }

// IsImageFile is true for the image names ddeck can restore (.img, .img.zst).
func IsImageFile(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".img") || strings.HasSuffix(n, ".img.zst")
}

// HasZstd tells whether the zstd tool is installed.
func HasZstd() bool {
	_, err := exec.LookPath("zstd")
	return err == nil
}

var zstdSizeRe = regexp.MustCompile(`Decompressed Size:.*\((\d+) B\)`)

// ImageSize returns how many bytes of disk data an image file holds.
func ImageSize(path string) (int64, error) {
	if !IsCompressedImage(path) {
		st, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		return st.Size(), nil
	}
	out, err := exec.Command("zstd", "-lv", path).CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("zstd -lv: %s", strings.TrimSpace(string(out)))
	}
	return parseZstdSize(string(out))
}

func parseZstdSize(out string) (int64, error) {
	m := zstdSizeRe.FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("%s", i18n.S("unknown decompressed size", "taille décompressée inconnue"))
	}
	return strconv.ParseInt(m[1], 10, 64)
}

// DisksOf returns the whole disks (e.g. /dev/sdb) that hold the filesystem
// containing path, following partitions, LUKS and LVM.
func DisksOf(path string) []string {
	src, err := exec.Command("findmnt", "-n", "-o", "SOURCE", "-T", path).Output()
	if err != nil {
		return nil
	}
	dev := strings.TrimSpace(string(src))
	if i := strings.IndexByte(dev, '['); i > 0 { // btrfs subvolume: /dev/sda2[/@home]
		dev = dev[:i]
	}
	if !strings.HasPrefix(dev, "/dev/") {
		return nil // tmpfs, overlay, network share…
	}
	out, err := exec.Command("lsblk", "-s", "-n", "-r", "-o", "PATH,TYPE", dev).Output()
	if err != nil {
		return nil
	}
	return parseDisksOf(string(out))
}

func parseDisksOf(out string) []string {
	var disks []string
	seen := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && (f[1] == "disk" || f[1] == "loop") && !seen[f[0]] {
			seen[f[0]] = true
			disks = append(disks, f[0])
		}
	}
	return disks
}
