package disk

import "testing"

func TestParseZstdSize(t *testing.T) {
	out := `*** Zstandard CLI (64-bit) v1.5.5, by Yann Collet ***
dd-sda.img.zst
# Zstandard Frames: 1
Window Size: 8.00 MiB (8388608 B)
Compressed Size: 1.27 GiB (1363149824 B)
Decompressed Size: 465.76 GiB (500107862016 B)
Ratio: 365.8714   Check: XXH64 3a8f`
	if n, err := parseZstdSize(out); err != nil || n != 500107862016 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := parseZstdSize("Decompressed Size: unknown"); err == nil {
		t.Error("unknown size accepted")
	}
}

func TestParseDisksOf(t *testing.T) {
	// lsblk -s -r -o PATH,TYPE /dev/mapper/vg-home: LVM on LUKS on sda3
	out := "/dev/mapper/vg-home lvm\n/dev/mapper/crypt crypt\n/dev/sda3 part\n/dev/sda disk\n"
	if d := parseDisksOf(out); len(d) != 1 || d[0] != "/dev/sda" {
		t.Fatalf("%v", d)
	}
}

func TestImageHelpers(t *testing.T) {
	img := NewImage("/mnt/x/dd-sda.img.zst", 10)
	if !img.IsImage() || !img.Compressed() || img.Kind() != KindImage || img.Name != "dd-sda.img.zst" {
		t.Errorf("%+v", img)
	}
	for name, ok := range map[string]bool{"a.img": true, "A.IMG.ZST": true, "a.iso": false, "a.img.gz": false} {
		if IsImageFile(name) != ok {
			t.Errorf("IsImageFile(%q) != %v", name, ok)
		}
	}
}

func TestMountableVolumes(t *testing.T) {
	disks := []Disk{
		{Name: "sda", Path: "/dev/sda", Model: "SYS", Parts: []Part{
			{Path: "/dev/sda1", FSType: "vfat", Mountpoints: []string{"/boot/efi"}},
			{Path: "/dev/sda2", FSType: "crypto_LUKS"},
		}},
		{Name: "sdb", Path: "/dev/sdb", Model: "DATA", Parts: []Part{
			{Path: "/dev/sdb1", FSType: "ext4", Size: 100},
			{Path: "/dev/sdb2", FSType: "swap"},
			{Path: "/dev/sdb3"},
		}},
		{Name: "sdc", Path: "/dev/sdc", FSType: "exfat", Size: 64}, // no partition table
		{Name: "sdd", Path: "/dev/sdd", Parts: []Part{{Path: "/dev/sdd1", FSType: "ntfs"}}},
	}
	got := MountableVolumes(disks, func(d Disk) bool { return d.Path == "/dev/sdd" })
	var paths []string
	for _, v := range got {
		paths = append(paths, v.Path)
	}
	if len(paths) != 2 || paths[0] != "/dev/sdb1" || paths[1] != "/dev/sdc" {
		t.Fatalf("%v", paths)
	}
	if MountDir("/dev/sdb1") != "/mnt/ddeck/sdb1" {
		t.Error(MountDir("/dev/sdb1"))
	}
}
