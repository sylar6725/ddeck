package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ddeck/internal/disk"
)

type browseMode int

const (
	browseBackup  browseMode = iota // pick a folder to write the image
	browseRestore                   // pick an image file
)

type bkind int

const (
	bkSaveHere bkind = iota
	bkMount          // shortcut to a mounted filesystem
	bkVolume         // unmounted partition ddeck can mount
	bkBlank          // empty disk ddeck can partition (ext4) to hold the image
	bkParent
	bkDir
	bkFile
)

type bentry struct {
	kind bkind
	name string
	path string // folder, file or device
	size int64
	note string
	ours bool // mounted by ddeck
}

type browseState struct {
	mode    browseMode
	dir     string
	entries []bentry
	cur     int
	err     string
	free    int64
	hasFree bool

	format     string // empty disk waiting for the user's go-ahead to partition it
	formatting string // empty disk being partitioned
}

// formatDoneMsg ends the partitioning of an empty disk.
type formatDoneMsg struct {
	dev, part, dir string
	err            error
}

// openBrowser shows the file browser, starting in the current directory.
func (m *Model) openBrowser(mode browseMode) {
	dir, err := os.Getwd()
	if err != nil {
		dir = "/"
	}
	m.browse = browseState{mode: mode}
	m.prev = m.state
	m.state = stBrowse
	m.loadDir(dir)
}

// loadDir lists dir; on error the browser stays where it was and shows why.
func (m *Model) loadDir(dir string) {
	b := &m.browse
	items, err := os.ReadDir(dir)
	if err != nil {
		b.err = err.Error()
		if b.dir != "" {
			return
		}
	}
	b.dir, b.err, b.cur = dir, "", 0
	b.free, err = disk.FreeSpace(dir)
	b.hasFree = err == nil

	var out []bentry
	if b.mode == browseBackup {
		out = append(out, bentry{kind: bkSaveHere})
	}
	out = append(out, m.mountShortcuts()...)
	out = append(out, m.volumeEntries()...)
	out = append(out, m.blankEntries()...)
	if dir != "/" {
		out = append(out, bentry{kind: bkParent, name: "..", path: filepath.Dir(dir)})
	}
	var dirs, files []bentry
	for _, it := range items {
		name := it.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		info, err := os.Stat(full) // follows symlinks
		if err != nil {
			continue
		}
		switch {
		case info.IsDir():
			dirs = append(dirs, bentry{kind: bkDir, name: name, path: full})
		case b.mode == browseRestore && info.Mode().IsRegular() && disk.IsImageFile(name):
			files = append(files, bentry{kind: bkFile, name: name, path: full, size: info.Size()})
		}
	}
	byName := func(s []bentry) {
		sort.Slice(s, func(i, j int) bool { return strings.ToLower(s[i].name) < strings.ToLower(s[j].name) })
	}
	byName(dirs)
	byName(files)
	b.entries = append(append(out, dirs...), files...)
}

// mountShortcuts lists mounted filesystems of the detected disks.
func (m *Model) mountShortcuts() []bentry {
	var out []bentry
	seen := map[string]bool{}
	add := func(mp, note string, ours bool) {
		if mp == "" || mp == "[SWAP]" || seen[mp] {
			return
		}
		seen[mp] = true
		out = append(out, bentry{kind: bkMount, name: mp, path: mp, note: note, ours: ours})
	}
	for dir, dev := range m.mounts {
		add(dir, filepath.Base(dev), true)
	}
	for _, d := range m.disks {
		if m.browse.mode == browseBackup && m.src != nil && d.Path == m.src.Path {
			continue // never write the image on the disk being saved
		}
		for _, mp := range d.AllMountpoints() {
			add(mp, d.Name+" · "+d.Label(), false)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// volumeEntries lists partitions that can be mounted from the browser.
func (m *Model) volumeEntries() []bentry {
	skip := func(d disk.Disk) bool {
		return m.busy(d.Path) || (m.browse.mode == browseBackup && m.src != nil && d.Path == m.src.Path)
	}
	var out []bentry
	for _, v := range disk.MountableVolumes(m.disks, skip) {
		out = append(out, bentry{kind: bkVolume, name: v.Path, path: v.Path, size: v.Size,
			note: v.FSType + "  " + humanBytes(v.Size) + "  " + v.Label})
	}
	return out
}

// blankEntries lists empty disks that can receive an ext4 partition for the image.
func (m *Model) blankEntries() []bentry {
	if m.browse.mode != browseBackup {
		return nil
	}
	var out []bentry
	for _, d := range m.disks {
		if (m.src != nil && d.Path == m.src.Path) || m.busy(d.Path) || d.IsSystem() || !disk.Blank(d, m.content[d.Path]) {
			continue
		}
		out = append(out, bentry{kind: bkBlank, name: d.Path, path: d.Path, size: d.Size,
			note: d.Kind().String() + "  " + humanBytes(d.Size) + "  " + d.Label()})
	}
	return out
}

func (m *Model) handleBrowseKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	b := &m.browse
	key := k.String()
	if b.formatting != "" {
		return m, nil // wait for the partition
	}
	if b.format != "" {
		switch key {
		case "y", "Y", "o", "O", "enter":
			return m, m.formatBlank(b.format)
		case "n", "N", "esc":
			b.format = ""
		}
		return m, nil
	}
	var cur *bentry
	if b.cur < len(b.entries) {
		cur = &b.entries[b.cur]
	}
	switch key {
	case "up", "k":
		if b.cur > 0 {
			b.cur--
		}
	case "down", "j":
		if b.cur < len(b.entries)-1 {
			b.cur++
		}
	case "home":
		b.cur = 0
	case "end":
		b.cur = len(b.entries) - 1
	case "pgup":
		b.cur = max(0, b.cur-10)
	case "pgdown":
		b.cur = min(len(b.entries)-1, b.cur+10)
	case "esc":
		m.state = m.prev
	case "left", "backspace", "h":
		if b.dir != "/" {
			m.loadDir(filepath.Dir(b.dir))
		}
	case "m":
		if cur != nil && cur.kind == bkVolume {
			return m, m.mountVolume(cur.path)
		}
	case "u":
		if cur != nil && cur.kind == bkMount && cur.ours {
			return m, m.unmount(cur.path)
		}
	case "enter", "right": // not "l": it switches the language
		if cur == nil {
			break
		}
		switch cur.kind {
		case bkSaveHere:
			m.openNaming(b.dir)
		case bkMount, bkParent, bkDir:
			m.loadDir(cur.path)
		case bkVolume:
			return m, m.mountVolume(cur.path)
		case bkBlank:
			if !m.hasFormatTools() {
				m.status = sRed.Render(tr("sfdisk and mkfs.ext4 are needed to partition ", "sfdisk et mkfs.ext4 sont nécessaires pour partitionner ") + cur.path)
				break
			}
			b.format = cur.path
		case bkFile:
			m.pickImage(cur.path)
		}
	}
	return m, nil
}

// mountVolume mounts a partition under /mnt/ddeck and opens it.
func (m *Model) mountVolume(dev string) tea.Cmd {
	dir, err := disk.Mount(dev, m.browse.mode == browseRestore)
	if err != nil {
		m.status = sRed.Render(tr("Cannot mount ", "Impossible de monter ") + dev + " : " + err.Error())
		return nil
	}
	m.mounts[dir] = dev
	delete(m.parked, dir)
	m.status = sGreen.Render(dev + tr(" mounted on ", " monté sur ") + dir)
	m.loadDir(dir)
	return m.rescan()
}

// formatBlank partitions an empty disk (GPT, one ext4 partition), mounts it,
// then opens it in the browser (formatDoneMsg).
func (m *Model) formatBlank(dev string) tea.Cmd {
	m.browse.format, m.browse.formatting = "", dev
	m.status = sCyan.Render(tr("Creating an ext4 partition on ", "Création d'une partition ext4 sur ") + dev + "…")
	prepare := m.prepareDisk
	return func() tea.Msg {
		part, dir, err := prepare(dev)
		return formatDoneMsg{dev: dev, part: part, dir: dir, err: err}
	}
}

// prepareDisk partitions, formats and mounts an empty disk.
func prepareDisk(dev string) (part, dir string, err error) {
	if part, err = disk.Format(dev); err != nil {
		return "", "", err
	}
	dir, err = disk.Mount(part, false)
	return part, dir, err
}

func (m *Model) formatDone(msg formatDoneMsg) tea.Cmd {
	m.browse.formatting = ""
	if msg.err != nil {
		m.status = sRed.Render(tr("Cannot prepare ", "Impossible de préparer ") + msg.dev + " : " + msg.err.Error())
		return m.rescan()
	}
	m.mounts[msg.dir] = msg.part
	delete(m.parked, msg.dir)
	m.status = sGreen.Render(tr("ext4 partition created: ", "Partition ext4 créée : ") + msg.part + tr(", mounted on ", ", montée sur ") + msg.dir)
	if m.state == stBrowse {
		m.loadDir(msg.dir)
	}
	return m.rescan()
}

// unmount unmounts a folder ddeck mounted, unless a running copy uses it.
func (m *Model) unmount(dir string) tea.Cmd {
	for _, j := range m.jobs {
		if j.Running() && (usesDir(j.Src.Path, dir) || usesDir(j.Dst.Path, dir)) {
			m.status = sRed.Render(tr("A running copy uses ", "Une copie en cours utilise ") + dir)
			return nil
		}
	}
	if err := disk.Unmount(dir); err != nil {
		m.status = sRed.Render(tr("Cannot unmount ", "Impossible de démonter ") + dir + " : " + err.Error())
		return nil
	}
	delete(m.mounts, dir)
	m.status = sGreen.Render(dir + tr(" unmounted", " démonté"))
	if m.state == stBrowse && usesDir(m.browse.dir, dir) {
		m.loadDir(filepath.Dir(dir))
	} else if m.state == stBrowse {
		m.loadDir(m.browse.dir)
	}
	return m.rescan()
}

// usesDir is true when path is dir or inside it.
func usesDir(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// pickImage selects an image file as the source of a restore.
func (m *Model) pickImage(path string) {
	if disk.IsCompressedImage(path) && !m.hasZstd() {
		m.status = sRed.Render(tr("zstd is needed to read ", "zstd est nécessaire pour lire ") + filepath.Base(path))
		return
	}
	size, err := disk.ImageSize(path)
	if err != nil || size <= 0 {
		msg := tr("empty image", "image vide")
		if err != nil {
			msg = err.Error()
		}
		m.status = sRed.Render(filepath.Base(path) + " : " + msg)
		return
	}
	img := disk.NewImage(path, size)
	m.src, m.dst = &img, nil
	m.dstCur, m.state, m.status = 0, stDest, ""
}

func (m *Model) renderBrowse(w, h int) string {
	b := m.browse
	title := tr("📄 SAVE TO AN IMAGE — choose a folder", "📄 SAUVEGARDER DANS UNE IMAGE — choisir un dossier")
	if b.mode == browseRestore {
		title = tr("📄 RESTORE AN IMAGE — choose a file", "📄 RESTAURER UNE IMAGE — choisir un fichier")
	}
	head := sBold.Render(b.dir)
	if b.hasFree {
		head += sDim.Render("   " + tr("free: ", "libre : ") + humanBytes(b.free))
	}
	lines := []string{sTitle.Render(title), "", head}
	if b.err != "" {
		lines = append(lines, sRed.Render(b.err))
	}
	if d := m.findDisk(b.format); b.format != "" && d != nil {
		lines = append(lines, "",
			sOrange.Render(tr("⚠ ", "⚠ ")+b.format+tr(" is empty: an ext4 partition will be created over the whole disk (",
				" est vide : une partition ext4 va être créée sur tout le disque (")+humanBytes(d.Size)+
				tr(") to store the image.", ") pour enregistrer l'image.")),
			sKey.Render(tr("[Y]", "[O]"))+tr(" create the partition    ", " créer la partition    ")+sKey.Render(tr("[Esc]", "[Échap]"))+tr(" cancel", " annuler"))
	}
	if b.formatting != "" {
		lines = append(lines, "", sCyan.Render(tr("⏳ Creating the ext4 partition on ", "⏳ Création de la partition ext4 sur ")+b.formatting+"…"))
	}
	lines = append(lines, "")

	ih := h - 2 - len(lines)
	if ih < 1 {
		ih = 1
	}
	start := 0
	if b.cur >= ih {
		start = b.cur - ih + 1
	}
	end := min(len(b.entries), start+ih)
	for i := start; i < end; i++ {
		lines = append(lines, m.renderBentry(b.entries[i], i == b.cur))
	}
	return modal(lines, w, h, cAccent)
}

func (m *Model) renderBentry(e bentry, selected bool) string {
	marker, style := "  ", lipgloss.NewStyle()
	if selected {
		marker, style = sCursor.Render("▸ "), sCursor
	}
	switch e.kind {
	case bkSaveHere:
		return marker + sGreen.Bold(selected).Render(tr("[ Save here ]", "[ Enregistrer ici ]"))
	case bkMount:
		tag := ""
		if e.ours {
			tag = "  " + sOrange.Render(tr("[mounted by ddeck]", "[monté par ddeck]"))
		}
		return marker + sCyan.Render("⇢ ") + style.Render(e.name) + "  " + sDim.Render(e.note) + tag
	case bkVolume:
		return marker + "💽 " + style.Render(e.name) + "  " + sDim.Render(e.note) + "  " +
			sYellow.Render(tr("[not mounted: Enter to mount]", "[non monté : Entrée pour monter]"))
	case bkBlank:
		return marker + "💽 " + style.Render(e.name) + "  " + sDim.Render(e.note) + "  " +
			sYellow.Render(tr("[empty: Enter to create an ext4 partition]", "[vide : Entrée pour créer une partition ext4]"))
	case bkParent:
		return marker + style.Render("..")
	case bkDir:
		return marker + style.Render(e.name+"/")
	default:
		return marker + "📄 " + style.Render(e.name) + "  " + sDim.Render(humanBytes(e.size))
	}
}

// modal draws a centered double-bordered box.
func modal(lines []string, w, h int, border lipgloss.Color) string {
	bw := w - 4
	if bw > 110 {
		bw = 110
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.DoubleBorder()).
		BorderForeground(border).
		Padding(0, 2).
		Width(bw - 2).
		Render(fit(lines, bw-6, h-2))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

// modalPadded is a smaller box sized to its content (quit dialog).
func modalPadded(lines []string, w, h int, border lipgloss.Color) string {
	box := lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(border).Padding(1, 3).
		Render(fit(lines, w-10, h-4))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}
