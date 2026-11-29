package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"ddeck/internal/dd"
	"ddeck/internal/disk"
	"ddeck/internal/version"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestVerifyToggleInConfirm(t *testing.T) {
	m := testModel()
	src, dst := m.disks[0], m.disks[1]
	m.src, m.dst = &src, &dst
	m.confirm = confirmState{plan: dd.Optimize(src, dst)}
	m.state = stConfirm
	m.Update(key("v"))
	if !m.confirm.verify {
		t.Fatal("v must switch verification on")
	}
	if v := checkSize(t, m, "confirm verify"); !strings.Contains(v, "Verify after the copy") {
		t.Error("verify line missing")
	}
	// While typing YES, v still toggles and is not typed.
	m.confirm.needOui = true
	m.Update(key("v"))
	if m.confirm.verify || m.confirm.input != "" {
		t.Fatalf("verify=%v input=%q", m.confirm.verify, m.confirm.input)
	}
}

func TestVerifyToggleOnRunningJob(t *testing.T) {
	m := testModel()
	j := dd.NewJob(1, m.disks[0], m.disks[1], dd.Optimize(m.disks[0], m.disks[1])) // Running by default
	m.jobs = []*dd.Job{j}
	m.prev, m.state = stSource, stJobs
	m.Update(key("v"))
	if !j.Verify {
		t.Fatal("v on a running copy must queue a verification")
	}
	if v := checkSize(t, m, "jobs"); !strings.Contains(v, "+verify") {
		t.Error("+verify tag missing")
	}
	m.Update(key("v"))
	if j.Verify {
		t.Fatal("second v must cancel it")
	}
}

func TestEndJobNotifiesAndReleases(t *testing.T) {
	m := testModel()
	var notes []string
	released := false
	m.notify = func(s string) { notes = append(notes, s) }
	m.release = func() { released = true }
	j := dd.NewJob(1, m.disks[0], m.disks[1], dd.Optimize(m.disks[0], m.disks[1]))
	m.jobs = []*dd.Job{j}
	m.Update(dd.DoneMsg{ID: 1, Err: errors.New("boom")})
	if j.Status != dd.Failed || len(notes) != 1 || !strings.Contains(notes[0], "failed") || !released {
		t.Fatalf("status %v notes %v released %v", j.Status, notes, released)
	}

	k := dd.NewJob(2, m.disks[0], m.disks[1], dd.Optimize(m.disks[0], m.disks[1]))
	m.jobs = append(m.jobs, k)
	m.Update(dd.DoneMsg{ID: 2, ReadErrors: 3})
	if !strings.Contains(notes[1], "3 read errors") {
		t.Fatalf("notes %v", notes)
	}
	if v := checkSize(t, m, "read errors"); !strings.Contains(v, "3 read errors") {
		t.Error("read errors not shown")
	}
}

func TestBrowserFolders(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"sub", ".hidden", "lost+found", "systemd-private-abc"} {
		os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "a.img"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.img.txt"), []byte("ddeck disk image\n=====\nStatus: COMPLETE\nModel: Test Disk 32G\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.img.zst"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)

	m := testModel()
	m.openBrowser(browseRestore)
	m.openFolder(dir)
	names := map[string]bkind{}
	for _, e := range m.browse.entries {
		names[e.name] = e.kind
	}
	if len(names) != 4 || names["sub"] != bkDir || names["a.img"] != bkFile || names["b.img.zst"] != bkFile || names[".."] != bkParent {
		t.Fatalf("entries %v", names)
	}
	if !hidden("/", "proc") || hidden("/home", "proc") {
		t.Error("/proc must be hidden at the root only")
	}

	pick := func(name string) {
		for i, e := range m.browse.entries {
			if e.name == name {
				m.browse.cur = i
			}
		}
	}
	pick("a.img")
	if v := checkSize(t, m, "preview"); !strings.Contains(v, "Test Disk 32G") {
		t.Error("preview lacks the model of the original disk")
	}
	pick("b.img.zst")
	if v := checkSize(t, m, "preview without info"); !strings.Contains(v, "No info file") {
		t.Error("missing 'no info file'")
	}

	pick("sub")
	m.Update(key("enter"))
	if m.browse.dir != filepath.Join(dir, "sub") {
		t.Fatalf("enter: dir %s", m.browse.dir)
	}
	m.Update(key("left"))
	if m.browse.dir != dir {
		t.Fatalf("left: dir %s", m.browse.dir)
	}
	m.Update(key("esc"))
	if m.browse.step != stepPlaces || m.state != stBrowse {
		t.Fatal("Esc must go back to the disks")
	}

	// Backup: folders only, [ Save here ], new folder, S.
	m = testModel()
	src := m.disks[0]
	m.src, m.state = &src, stDest
	m.openBrowser(browseBackup)
	m.openFolder(dir)
	if m.browse.entries[0].kind != bkSaveHere {
		t.Fatal("backup folders start with [ Save here ]")
	}
	for _, e := range m.browse.entries {
		if e.kind == bkFile {
			t.Fatal("backup lists only folders")
		}
	}
	m.Update(key("n"))
	for _, r := range "lab 2" {
		m.Update(key(string(r)))
	}
	if !m.typing() || m.browse.newDir != "lab 2" {
		t.Fatalf("typing %v name %q", m.typing(), m.browse.newDir)
	}
	checkSize(t, m, "new folder")
	m.Update(key("enter"))
	if m.browse.dir != filepath.Join(dir, "lab 2") || m.browse.editing {
		t.Fatalf("new folder: dir %s status %s", m.browse.dir, m.status)
	}
	m.Update(key("s"))
	if m.state != stName || m.naming.dir != filepath.Join(dir, "lab 2") {
		t.Fatalf("S: state %v dir %s", m.state, m.naming.dir)
	}
}

// placesModel has a source disk, a data disk with three partitions and an empty disk.
func placesModel(t *testing.T) (*Model, string) {
	m := testModel()
	mnt := t.TempDir()
	src := disk.Disk{Name: "nvme0n1", Path: "/dev/nvme0n1", Type: "disk", Tran: "nvme", Model: "Samsung 980", Size: 500e9,
		Parts: []disk.Part{{Path: "/dev/nvme0n1p1", FSType: "ext4", Size: 500e9}}}
	data := disk.Disk{Name: "sdb", Path: "/dev/sdb", Type: "disk", Tran: "usb", Model: "Kingston", Size: 512e9, PTType: "gpt",
		Parts: []disk.Part{
			{Path: "/dev/sdb1", FSType: "ext4", Size: 500e9, Mountpoints: []string{mnt}},
			{Path: "/dev/sdb2", FSType: "ntfs", Size: 10e9},
			{Path: "/dev/sdb3", FSType: "swap", Size: 2e9},
		}}
	blank := disk.Disk{Name: "sdc", Path: "/dev/sdc", Type: "disk", Tran: "usb", Size: 64e9}
	m.disks = []disk.Disk{src, data, blank}
	m.content = map[string]disk.Content{src.Path: {Checked: true, PTType: "gpt"}, data.Path: {Checked: true, PTType: "gpt"}, blank.Path: {Checked: true}}
	m.src, m.state = &m.disks[0], stDest
	return m, mnt
}

func TestBrowserPlaces(t *testing.T) {
	m, mnt := placesModel(t)
	m.openBrowser(browseBackup)
	b := &m.browse
	cur := func() place { return b.places[b.pcur] }
	if b.step != stepPlaces || cur().dev != "/dev/sdb1" {
		t.Fatalf("step %v cursor on %+v", b.step, cur())
	}
	v := checkSize(t, m, "places")
	for _, s := range []string{"this is the disk being saved", "mounted on " + mnt, "will be mounted on /mnt/ddeck/sdb2", "swap", "an ext4 partition will be created", "OTHER"} {
		if !strings.Contains(v, s) {
			t.Errorf("places lack %q", s)
		}
	}
	for _, p := range b.places {
		if p.dev == "/dev/nvme0n1p1" {
			t.Error("partitions of the source disk are listed")
		}
	}
	m.Update(key("down"))
	if cur().dev != "/dev/sdb2" {
		t.Fatalf("down: %+v", cur())
	}
	m.Update(key("down")) // skips the swap and the disk header
	if cur().kind != pkBlank || cur().dev != "/dev/sdc" {
		t.Fatalf("down: %+v", cur())
	}
	m.Update(key("up"))
	m.Update(key("up"))
	m.Update(key("enter"))
	if b.step != stepFolders || b.dir != mnt {
		t.Fatalf("enter on a mounted partition: step %v dir %s", b.step, b.dir)
	}
	if v := checkSize(t, m, "folders"); !strings.Contains(v, "sdb1 · Kingston") {
		t.Error("folder header lacks its partition")
	}
	m.Update(key("esc"))
	if b.step != stepPlaces || cur().dev != "/dev/sdb1" {
		t.Fatalf("esc: step %v cursor %+v", b.step, cur())
	}
	m.Update(key("esc"))
	if m.state != stDest {
		t.Fatal("Esc on the disks closes the browser")
	}

	m.openBrowser(browseRestore)
	for _, p := range m.browse.places {
		if p.kind == pkBlank {
			t.Fatal("restore offers to partition a disk")
		}
	}
	if v := checkSize(t, m, "restore places"); !strings.Contains(v, "mounted read-only on /mnt/ddeck/sdb2") {
		t.Error("restore must mount read-only")
	}
}

func TestImageNames(t *testing.T) {
	src := disk.Disk{Name: "sda", Path: "/dev/sda", Model: "WDC WD5000AAKS-65V0A0"}
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	names := imageNames(src, "/mnt/ddeck/sdb1", now, func(string) []string { return []string{"/dev/sdb"} })
	if len(names) != 2 || names[0] != "dd-WDC_WD5000AAKS-65V0A0-20261129.img" || names[1] != "dd-sda-sdb.img" {
		t.Fatalf("%v", names)
	}
	if n := imageNames(src, "/tmp", now, func(string) []string { return nil }); len(n) != 1 {
		t.Fatalf("without destination disk: %v", n)
	}
}

func TestBackupFlow(t *testing.T) {
	dir := t.TempDir()
	m := testModel()
	src := m.disks[0]
	m.src, m.state = &src, stDest
	m.disksOf = func(string) []string { return []string{"/dev/sdb"} }
	m.openNaming(dir)

	m.Update(key("down"))
	m.Update(key("enter")) // dd-nvme0n1-sdb.img
	if m.state != stCompress {
		t.Fatalf("state %v, want the compression question", m.state)
	}
	checkSize(t, m, "compress")
	m.Update(key("o")) // yes
	if m.state != stConfirm || m.confirm.plan.Mode != dd.Backup || !m.confirm.plan.Compressed {
		t.Fatalf("state %v plan %+v status %s", m.state, m.confirm.plan, m.status)
	}
	if want := filepath.Join(dir, "dd-nvme0n1-sdb.img.zst"); m.dst.Path != want {
		t.Fatalf("image %s, want %s", m.dst.Path, want)
	}
	if m.confirm.blocked || m.confirm.needOui {
		t.Fatalf("blocked %v needOui %v: %+v", m.confirm.blocked, m.confirm.needOui, m.confirm.checks)
	}
	checkSize(t, m, "backup confirm")

	// Custom name, image on the disk being saved: refused.
	m.disksOf = func(string) []string { return []string{src.Path} }
	m.src, m.dst = &src, nil
	m.openNaming(dir)
	m.naming.cur = len(m.naming.options)
	m.Update(key("enter"))
	for _, r := range "my backup" {
		m.Update(key(string(r)))
	}
	if !m.typing() {
		t.Fatal("custom name field must take the keyboard (l is a letter there)")
	}
	m.Update(key("enter"))
	m.Update(key("n")) // no compression
	if filepath.Base(m.dst.Path) != "my backup.img" || !m.confirm.blocked {
		t.Fatalf("image %s blocked %v", m.dst.Path, m.confirm.blocked)
	}
}

func TestRestoreTooSmallRefused(t *testing.T) {
	m := testModel()
	img := disk.NewImage("/data/dd-big.img", 600e9) // the test destination holds 512 GB
	dst := m.disks[1]
	m.src, m.dst, m.state = &img, &dst, stDest
	m.openConfirm()
	if m.state != stDest || !strings.Contains(m.status, "too small") {
		t.Fatalf("state %v status %s", m.state, m.status)
	}
	if entries := m.destEntries(); entries[len(entries)-1].image {
		t.Error("restore: no image entry in the destination list")
	}
}

func TestUutilsDDBlocks(t *testing.T) {
	m := testModel()
	m.ddBinary = func() (string, bool) { return "dd", false }
	src, dst := m.disks[0], m.disks[1]
	m.src, m.dst, m.state = &src, &dst, stDest
	m.openConfirm()
	if m.state != stConfirm || !m.confirm.blocked {
		t.Fatal("without GNU dd the copy must be blocked")
	}
	if v := checkSize(t, m, "uutils"); !strings.Contains(v, "GNU dd not found") {
		t.Error("missing explanation")
	}
}

func TestHeaderShowsVersion(t *testing.T) {
	old := version.Version
	defer func() { version.Version = old }()
	version.Version = "v9.8.7"
	m := testModel()
	if v := checkSize(t, m, "header"); !strings.Contains(v, "ddeck v9.8.7 — disk cloning") {
		t.Error("version missing from the title")
	}
}

func TestBlankDiskGetsExt4(t *testing.T) {
	m, _ := placesModel(t)
	var prepared string
	mnt := t.TempDir()
	m.hasFormatTools = func() bool { return true }
	m.prepareDisk = func(dev string) (string, string, error) {
		prepared = dev
		return dev + "1", mnt, nil
	}
	m.openBrowser(browseBackup)
	b := &m.browse
	for i, p := range b.places {
		if p.kind == pkBlank {
			b.pcur = i
		}
	}
	m.Update(key("enter"))
	if b.format != "/dev/sdc" {
		t.Fatal("Enter must ask before partitioning")
	}
	if v := checkSize(t, m, "format confirm"); !strings.Contains(v, "an ext4 partition will be created over the whole disk (64.0 GB)") {
		t.Error("warning missing")
	}
	m.Update(key("esc"))
	if b.format != "" || m.state != stBrowse || prepared != "" {
		t.Fatal("Esc must cancel without partitioning")
	}
	m.Update(key("enter"))
	_, cmd := m.Update(key("y"))
	if cmd == nil || b.formatting != "/dev/sdc" || !m.busy("/dev/sdc") {
		t.Fatal("y must start partitioning")
	}
	m.Update(cmd())
	if prepared != "/dev/sdc" || b.formatting != "" || b.step != stepFolders || b.dir != mnt || m.mounts[mnt] != "/dev/sdc1" {
		t.Fatalf("prepared %q step %v dir %s mounts %v status %s", prepared, b.step, b.dir, m.mounts, m.status)
	}
}
