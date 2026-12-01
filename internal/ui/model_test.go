package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ddeck/internal/dd"
	"ddeck/internal/disk"
	"ddeck/internal/i18n"
)

func testModel() *Model {
	m := New(true)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	src := disk.Disk{Name: "nvme0n1", Path: "/dev/nvme0n1", Type: "disk", Tran: "nvme", Model: "Samsung 980", Size: 500e9}
	dst := disk.Disk{Name: "sdb", Path: "/dev/sdb", Type: "disk", Tran: "usb", Model: "Kingston", Size: 512e9}
	small := disk.Disk{Name: "sdc", Path: "/dev/sdc", Type: "disk", Tran: "usb", Size: 8e9}
	disks := []disk.Disk{src, dst, small}
	m.Update(scanMsg{disks: disks, content: map[string]disk.Content{
		src.Path: {Checked: true, PTType: "gpt", FSTypes: []string{"ext4"}},
		dst.Path: {Checked: true},
	}})
	// No system access in tests.
	m.listDisks = func() ([]disk.Disk, error) { return disks, nil }
	m.notify = func(string) {}
	m.ddBinary = func() (string, bool) { return "dd", true }
	m.hasZstd = func() bool { return true }
	m.disksOf = func(string) []string { return nil }
	m.freeSpace = func(string) (int64, error) { return 1e15, nil }
	m.hold, m.release = func() bool { return true }, func() {}
	return m
}

func checkSize(t *testing.T, m *Model, name string) string {
	v := m.View()
	if h := lipgloss.Height(v); h > m.height {
		t.Errorf("%s : hauteur %d > %d", name, h, m.height)
	}
	if w := lipgloss.Width(v); w > m.width {
		t.Errorf("%s : largeur %d > %d", name, w, m.width)
	}
	return v
}

func TestFlow(t *testing.T) {
	m := testModel()
	v := checkSize(t, m, "source")
	if !strings.Contains(v, "/dev/nvme0n1") || !strings.Contains(v, "gpt: ext4") {
		t.Fatal("liste source incomplète")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.state != stDest || m.src.Path != "/dev/nvme0n1" {
		t.Fatal("source non sélectionnée")
	}
	v = checkSize(t, m, "dest")
	if !strings.Contains(v, "too small") {
		t.Error("sdc devrait être trop petit")
	}
	for _, e := range m.destEntries() {
		if e.d.Path == "/dev/nvme0n1" {
			t.Error("la source ne doit pas être proposée en destination")
		}
	}
	// simulate the confirm screen without touching real devices
	m.dst = &m.destEntries()[0].d
	m.confirm = confirmState{plan: dd.Optimize(*m.src, *m.dst), needOui: true,
		checks: []check{{false, "La destination contient des données", lvWarn}}}
	m.state = stConfirm
	v = checkSize(t, m, "confirm")
	if !strings.Contains(v, "YES") {
		t.Error("OUI attendu")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("non")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.state != stConfirm || m.confirm.msg == "" {
		t.Error("une saisie autre que OUI ne doit pas lancer la copie")
	}

	// jobs panel with several copies
	for i := 0; i < 5; i++ {
		j := dd.NewJob(i+1, *m.src, *m.dst, m.confirm.plan)
		j.Apply(dd.ProgressMsg{ID: j.ID, Bytes: int64(i) * 50e9, Elapsed: float64(i + 1)})
		m.jobs = append(m.jobs, j)
	}
	m.state = stSource
	v = checkSize(t, m, "jobs")
	if !strings.Contains(v, "ETA") || !strings.Contains(v, "#5") {
		t.Error("panneau des copies incomplet")
	}
}

func TestLanguageToggle(t *testing.T) {
	defer i18n.Set(i18n.EN)
	m := testModel()
	if v := checkSize(t, m, "en"); !strings.Contains(v, "disk cloning") {
		t.Fatal("English expected by default")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if i18n.Current() != i18n.FR {
		t.Fatal("l should switch to French")
	}
	if v := checkSize(t, m, "fr"); !strings.Contains(v, "clonage de disques") {
		t.Error("French interface expected")
	}

	// while typing OUI/YES, l is a letter, F2 still toggles
	m.state = stConfirm
	m.confirm = confirmState{needOui: true}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if i18n.Current() != i18n.FR || m.confirm.input != "l" {
		t.Error("l must be typed into the confirmation field")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyF2})
	if i18n.Current() != i18n.EN {
		t.Error("F2 should switch back to English")
	}
}

func TestSameDiskRefused(t *testing.T) {
	m := testModel()
	src := m.disks[0]
	m.src, m.dst, m.state = &src, &src, stDest
	m.openConfirm()
	if m.state != stDest || m.dst != nil {
		t.Fatal("the same disk as source and destination must be refused")
	}
}

func TestTooSmallRefused(t *testing.T) {
	m := testModel()
	src, small := m.disks[0], m.disks[2] // 500 GB → 8 GB
	m.src, m.dst, m.state = &src, &small, stDest
	m.openConfirm()
	if m.state != stDest || m.dst != nil || !strings.Contains(m.status, "too small") {
		t.Fatal("a destination smaller than the source must be refused")
	}
}

func TestSystemDiskRefused(t *testing.T) {
	m := testModel()
	src := m.disks[1]
	sys := disk.Disk{Name: "sda", Path: "/dev/sda", Type: "disk", Size: 1e12, Mountpoints: []string{"/"}}
	m.src, m.dst, m.state = &src, &sys, stDest
	m.openConfirm()
	if m.state != stDest || m.dst != nil || !strings.Contains(m.status, "system disk") {
		t.Fatal("the system disk must be refused as destination")
	}
}

func TestRescanStatusEnds(t *testing.T) {
	m := testModel()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if !strings.Contains(m.status, "Detecting") {
		t.Fatalf("status %q", m.status)
	}
	m.Update(scanMsg{disks: m.disks, content: m.content})
	if strings.Contains(m.status, "Detecting") || !strings.Contains(m.status, "3 disks detected") {
		t.Fatalf("status after the scan: %q", m.status)
	}
	m.status = "Copy #1 canceled."
	m.Update(scanMsg{disks: m.disks, content: m.content}) // automatic rescan: status kept
	if m.status != "Copy #1 canceled." {
		t.Fatalf("automatic rescan changed the status: %q", m.status)
	}
}

func TestPoweroffWhenDone(t *testing.T) {
	m := testModel()
	key := func(s string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }

	// a running copy: the header says the computer stays on
	j := dd.NewJob(1, m.disks[0], m.disks[1], dd.Optimize(m.disks[0], m.disks[1]))
	j.Status = dd.Running
	m.jobs = append(m.jobs, j)
	if v := checkSize(t, m, "running"); !strings.Contains(v, "stays on when done") {
		t.Error("the header should say the computer stays on")
	}
	if strings.Contains(m.View(), "sleep blocked") {
		t.Error("sleep blocked should be gone")
	}

	key("p")
	if !m.poweroff {
		t.Fatal("p should arm the power off")
	}
	if v := checkSize(t, m, "armed"); !strings.Contains(v, "powers off when done") {
		t.Error("the header should say the computer powers off")
	}
	// ticks do nothing while the copy runs
	if _, cmd := m.Update(tickMsg(time.Now().Add(time.Hour))); m.powerNow || cmd == nil {
		t.Error("no power off while a copy runs")
	}

	// the copy ends: countdown
	m.Update(dd.DoneMsg{ID: 1})
	if m.poweroffAt.IsZero() {
		t.Fatal("the end of the last copy should start the countdown")
	}
	if v := checkSize(t, m, "countdown"); !strings.Contains(v, "powering off in") {
		t.Error("the header should show the countdown")
	}
	if m.Update(tickMsg(time.Now())); m.powerNow {
		t.Error("no power off before the end of the countdown")
	}

	// p cancels the countdown
	key("p")
	if m.poweroff || !m.poweroffAt.IsZero() {
		t.Error("p should cancel the countdown")
	}
	if m.Update(tickMsg(time.Now().Add(time.Hour))); m.powerNow {
		t.Error("cancelled: no power off")
	}

	// armed again, a verification started during the countdown postpones it
	key("p")
	m.endJob(j)
	j.Status = dd.Running
	m.Update(tickMsg(time.Now().Add(time.Hour)))
	if m.powerNow || !m.poweroffAt.IsZero() {
		t.Error("a running job should stop the countdown")
	}
	j.Status = dd.Done
	m.endJob(j)
	_, cmd := m.Update(tickMsg(time.Now().Add(2 * poweroffDelay)))
	if !m.PowerOffRequested() || cmd == nil {
		t.Error("the end of the countdown should quit and request the power off")
	}
}

func TestPoweroffNeedsRoot(t *testing.T) {
	m := testModel()
	m.isRoot = false
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")})
	if m.poweroff || !strings.Contains(m.status, "root") {
		t.Error("without root, p must refuse")
	}
}
