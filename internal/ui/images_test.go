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

func TestBrowser(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.Mkdir(filepath.Join(dir, ".hidden"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.img"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.img.zst"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)

	m := testModel()
	m.openBrowser(browseRestore)
	m.loadDir(dir)
	names := map[string]bkind{}
	for _, e := range m.browse.entries {
		names[e.name] = e.kind
	}
	if names["sub"] != bkDir || names["a.img"] != bkFile || names["b.img.zst"] != bkFile {
		t.Fatalf("entries %v", names)
	}
	if _, ok := names["notes.txt"]; ok {
		t.Error("non-image file listed")
	}
	if _, ok := names[".hidden"]; ok {
		t.Error("hidden folder listed")
	}
	checkSize(t, m, "browser")

	for i, e := range m.browse.entries {
		if e.name == "sub" {
			m.browse.cur = i
		}
	}
	m.Update(key("enter"))
	if m.browse.dir != filepath.Join(dir, "sub") {
		t.Fatalf("enter: dir %s", m.browse.dir)
	}
	m.Update(key("left"))
	if m.browse.dir != dir {
		t.Fatalf("left: dir %s", m.browse.dir)
	}

	m.openBrowser(browseBackup)
	m.loadDir(dir)
	if m.browse.entries[0].kind != bkSaveHere {
		t.Fatal("backup browser must start with [ Save here ]")
	}
	for _, e := range m.browse.entries {
		if e.kind == bkFile {
			t.Fatal("backup browser lists only folders")
		}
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
	m := testModel()
	src := m.disks[0]
	m.src, m.state = &src, stDest
	m.content["/dev/sdc"] = disk.Content{Checked: true} // sdc: no partition, only zeros
	var prepared string
	m.hasFormatTools = func() bool { return true }
	m.prepareDisk = func(dev string) (string, string, error) {
		prepared = dev
		return dev + "1", t.TempDir(), nil
	}
	m.openBrowser(browseBackup)
	at := -1
	for i, e := range m.browse.entries {
		if e.kind == bkBlank && e.path == src.Path {
			t.Fatal("the source disk is offered")
		}
		if e.kind == bkBlank && e.path == "/dev/sdc" {
			at = i
		}
	}
	if at == -1 {
		t.Fatal("empty disk not offered")
	}
	if v := checkSize(t, m, "blank entry"); !strings.Contains(v, "Enter to create an ext4 partition") {
		t.Error("hint missing")
	}
	m.browse.cur = at
	m.Update(key("enter"))
	if m.browse.format != "/dev/sdc" {
		t.Fatal("Enter must ask before partitioning")
	}
	if v := checkSize(t, m, "format confirm"); !strings.Contains(v, "an ext4 partition will be created") {
		t.Error("warning missing")
	}
	m.Update(key("esc"))
	if m.browse.format != "" || m.state != stBrowse || prepared != "" {
		t.Fatal("Esc must cancel without partitioning")
	}
	m.Update(key("enter"))
	_, cmd := m.Update(key("y"))
	if cmd == nil || m.browse.formatting != "/dev/sdc" || !m.busy("/dev/sdc") {
		t.Fatal("y must start partitioning")
	}
	m.Update(cmd())
	if prepared != "/dev/sdc" || m.browse.formatting != "" || m.mounts[m.browse.dir] != "/dev/sdc1" {
		t.Fatalf("prepared %q dir %s mounts %v status %s", prepared, m.browse.dir, m.mounts, m.status)
	}

	// Never the source disk, never in the restore browser.
	m.content[src.Path] = disk.Content{Checked: true}
	m.disks[0].Parts, m.disks[0].PTType = nil, ""
	m.openBrowser(browseRestore)
	for _, e := range m.browse.entries {
		if e.kind == bkBlank {
			t.Fatal("restore browser offers to partition a disk")
		}
	}
}
