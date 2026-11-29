package disk

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// HasFormatTools reports whether sfdisk and mkfs.ext4 are installed.
func HasFormatTools() bool {
	for _, t := range []string{"sfdisk", "mkfs.ext4"} {
		if _, err := exec.LookPath(t); err != nil {
			return false
		}
	}
	return true
}

// FormatLabel is the filesystem label of the partitions ddeck creates.
const FormatLabel = "ddeck"

// Format writes a GPT table with one ext4 partition over the whole disk dev
// and returns the partition path. Everything on dev is lost.
func Format(dev string) (string, error) {
	sf := exec.Command("sfdisk", "--quiet", "--wipe", "always", "--wipe-partitions", "always", "--label", "gpt", dev)
	sf.Stdin = strings.NewReader(",,L\n") // one Linux partition, whole disk
	if out, err := sf.CombinedOutput(); err != nil {
		return "", fmt.Errorf("sfdisk: %s", strings.TrimSpace(string(out)))
	}
	part := ""
	for i := 0; i < 20 && part == ""; i++ { // the kernel and udev need a moment
		exec.Command("udevadm", "settle").Run()
		out, _ := exec.Command("lsblk", "-n", "-r", "-o", "PATH,TYPE", dev).Output()
		if part = firstPart(string(out)); part == "" {
			time.Sleep(250 * time.Millisecond)
		}
	}
	if part == "" {
		return "", fmt.Errorf("the new partition of %s did not appear", dev)
	}
	if out, err := exec.Command("mkfs.ext4", "-F", "-q", "-L", FormatLabel, part).CombinedOutput(); err != nil {
		return "", fmt.Errorf("mkfs.ext4: %s", strings.TrimSpace(string(out)))
	}
	return part, nil
}

// firstPart returns the first partition path of `lsblk -n -r -o PATH,TYPE` output.
func firstPart(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[1] == "part" {
			return f[0]
		}
	}
	return ""
}

// Blank is true for a whole disk with no partition, no filesystem and only
// zeros where ddeck sampled it: ddeck may then partition it without asking
// for YES.
func Blank(d Disk, c Content) bool {
	return !d.IsImage() && len(d.Parts) == 0 && d.FSType == "" && d.PTType == "" && c.Empty()
}
