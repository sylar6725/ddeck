package disk

import "testing"

func TestFirstPart(t *testing.T) {
	if p := firstPart("/dev/sdc disk\n/dev/sdc1 part\n"); p != "/dev/sdc1" {
		t.Fatalf("got %q", p)
	}
	if p := firstPart("/dev/nvme1n1 disk\n/dev/nvme1n1p1 part\n"); p != "/dev/nvme1n1p1" {
		t.Fatalf("got %q", p)
	}
	if p := firstPart("/dev/sdc disk\n"); p != "" {
		t.Fatalf("got %q", p)
	}
}

func TestBlank(t *testing.T) {
	d := Disk{Name: "sdc", Path: "/dev/sdc", Type: "disk"}
	empty := Content{Checked: true}
	if !Blank(d, empty) {
		t.Error("empty disk not blank")
	}
	if Blank(d, Content{}) {
		t.Error("unread disk taken as blank")
	}
	if Blank(d, Content{Checked: true, NonZero: true}) {
		t.Error("disk with data taken as blank")
	}
	withPart := d
	withPart.Parts = []Part{{Path: "/dev/sdc1"}}
	if Blank(withPart, empty) {
		t.Error("partitioned disk taken as blank")
	}
	if Blank(NewImage("/x/a.img", 10), empty) {
		t.Error("image taken as blank")
	}
}
