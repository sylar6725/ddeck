package ui

import (
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ddeck/internal/dd"
	"ddeck/internal/disk"
)

// The image browser has two steps: first a disk or partition (places), then a
// folder in it (and, for a restore, an image file).

type browseMode int

const (
	browseBackup  browseMode = iota // pick a folder to write the image
	browseRestore                   // pick an image file
)

type browseStep int

const (
	stepPlaces browseStep = iota
	stepFolders
)

// pkind is the kind of a row of the places step.
type pkind int

const (
	pkDisk  pkind = iota // disk header, not selectable
	pkPart               // partition (or whole disk) holding a filesystem
	pkBlank              // empty disk ddeck can partition (ext4)
	pkNote               // greyed line under a disk (source disk, nothing usable)
	pkGroup              // "OTHER" header
	pkDir                // a folder of the system (home, /)
)

type place struct {
	kind   pkind
	dev    string // device of a partition or blank disk
	path   string // folder of a pkDir row
	text   string // pkDisk / pkGroup / pkNote / pkDir label
	fstype string
	size   int64
	mount  string // mount point when mounted
	free   int64
	ours   bool   // mounted by ddeck
	reason string // non-empty: shown greyed, not selectable
}

func (p place) selectable() bool {
	return p.reason == "" && (p.kind == pkPart || p.kind == pkBlank || p.kind == pkDir)
}

// key identifies a row across rescans.
func (p place) key() string { return p.dev + "|" + p.path }

type bkind int

const (
	bkSaveHere bkind = iota
	bkParent
	bkDir
	bkFile
)

type bentry struct {
	kind bkind
	name string
	path string
	size int64
}

type browseState struct {
	mode browseMode
	step browseStep

	places []place
	pcur   int

	dir     string
	entries []bentry
	cur     int
	err     string
	free    int64
	hasFree bool

	editing bool   // typing the name of a new folder
	newDir  string // that name

	format     string // empty disk waiting for the user's go-ahead to partition it
	formatting string // empty disk being partitioned
}

// formatDoneMsg ends the partitioning of an empty disk.
type formatDoneMsg struct {
	dev, part, dir string
	err            error
}

// openBrowser shows the places step.
func (m *Model) openBrowser(mode browseMode) {
	m.browse = browseState{mode: mode}
	m.prev = m.state
	m.state = stBrowse
	m.loadPlaces()
	for i, p := range m.browse.places { // start on a partition ddeck mounted, if any
		if p.ours && p.selectable() {
			m.browse.pcur = i
			return
		}
	}
	m.browse.pcur = m.nextPlace(-1, 1)
}

// ---- step 1: places ----

// loadPlaces lists the disks, their partitions and a few folders, keeping the cursor row.
func (m *Model) loadPlaces() {
	b := &m.browse
	keep := ""
	if b.pcur < len(b.places) {
		keep = b.places[b.pcur].key()
	}
	b.places = m.placeEntries()
	b.pcur = 0
	for i, p := range b.places {
		if keep != "" && p.key() == keep {
			b.pcur = i
			return
		}
	}
	b.pcur = m.nextPlace(-1, 1)
}

// nextPlace returns the next selectable row from i in direction dir (i if none).
func (m *Model) nextPlace(i, dir int) int {
	for j := i + dir; j >= 0 && j < len(m.browse.places); j += dir {
		if m.browse.places[j].selectable() {
			return j
		}
	}
	if i < 0 {
		return 0
	}
	return i
}

func (m *Model) placeEntries() []place {
	backup := m.browse.mode == browseBackup
	var out []place
	for _, d := range m.disks {
		if d.IsImage() {
			continue
		}
		head := place{kind: pkDisk, dev: d.Path,
			text: d.Path + "  " + d.Kind().String() + "  " + humanBytes(d.Size) + "  " + d.Label()}
		if backup && m.src != nil && d.Path == m.src.Path {
			out = append(out, head, place{kind: pkNote, dev: d.Path,
				reason: tr("this is the disk being saved", "c'est le disque sauvegardé")})
			continue
		}
		out = append(out, head)
		busy := m.busy(d.Path)
		parts := d.Parts
		if len(parts) == 0 && d.FSType != "" { // filesystem on the whole disk
			parts = []disk.Part{{Path: d.Path, FSType: d.FSType, Size: d.Size, Mountpoints: d.Mountpoints}}
		}
		if len(parts) == 0 {
			switch {
			case backup && !busy && !d.IsSystem() && disk.Blank(d, m.content[d.Path]):
				out = append(out, place{kind: pkBlank, dev: d.Path, size: d.Size})
			case busy:
				out = append(out, place{kind: pkNote, dev: d.Path, reason: tr("copy running", "copie en cours")})
			default:
				out = append(out, place{kind: pkNote, dev: d.Path, reason: tr("no filesystem", "aucun système de fichiers")})
			}
			continue
		}
		for _, p := range parts {
			out = append(out, m.partPlace(p, busy))
		}
	}
	out = append(out, place{kind: pkGroup, text: tr("OTHER", "AUTRES")})
	if home := realHome(); home != "" {
		out = append(out, place{kind: pkDir, path: home, text: "🏠 " + home})
	}
	out = append(out, place{kind: pkDir, path: "/", text: "📁 /  " + tr("(root)", "(racine)")})
	return out
}

// partPlace describes one partition: mounted, mountable, or not usable.
func (m *Model) partPlace(p disk.Part, busy bool) place {
	pl := place{kind: pkPart, dev: p.Path, fstype: p.FSType, size: p.Size}
	for dir, dev := range m.mounts {
		if dev == p.Path {
			pl.mount, pl.ours = dir, true
		}
	}
	if pl.mount == "" {
		for _, mp := range p.Mountpoints {
			if mp != "" && mp != "[SWAP]" && (pl.mount == "" || len(mp) < len(pl.mount)) {
				pl.mount = mp
			}
		}
	}
	if pl.mount != "" {
		if free, err := m.freeSpace(pl.mount); err == nil {
			pl.free = free
		}
		return pl
	}
	switch ok, why := disk.Mountable(p.FSType); {
	case !ok:
		pl.reason = tr("not usable: ", "non utilisable : ") + why
	case len(p.Mountpoints) > 0: // swap in use…
		pl.reason = tr("in use", "utilisée")
	case busy:
		pl.reason = tr("copy running", "copie en cours")
	}
	return pl
}

// realHome is the home folder of the user who ran sudo, or of the current user.
func realHome() string {
	if u := os.Getenv("SUDO_USER"); u != "" {
		if usr, err := user.Lookup(u); err == nil && usr.HomeDir != "" {
			return usr.HomeDir
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}

// openPlace acts on the selected place: open its folder, mount it, or offer the ext4 partition.
func (m *Model) openPlace(p place) tea.Cmd {
	switch p.kind {
	case pkDir:
		m.openFolder(p.path)
	case pkPart:
		if p.mount != "" {
			m.openFolder(p.mount)
			return nil
		}
		return m.mountVolume(p.dev)
	case pkBlank:
		if !m.hasFormatTools() {
			m.status = sRed.Render(tr("sfdisk and mkfs.ext4 are needed to partition ", "sfdisk et mkfs.ext4 sont nécessaires pour partitionner ") + p.dev)
			return nil
		}
		m.browse.format = p.dev
	}
	return nil
}

func (m *Model) handlePlacesKey(key string) tea.Cmd {
	b := &m.browse
	if b.format != "" {
		switch key {
		case "y", "Y", "o", "O", "enter":
			return m.formatBlank(b.format)
		case "n", "N", "esc":
			b.format = ""
		}
		return nil
	}
	var cur *place
	if b.pcur < len(b.places) && b.places[b.pcur].selectable() {
		cur = &b.places[b.pcur]
	}
	switch key {
	case "up", "k":
		b.pcur = m.nextPlace(b.pcur, -1)
	case "down", "j":
		b.pcur = m.nextPlace(b.pcur, 1)
	case "home":
		b.pcur = m.nextPlace(-1, 1)
	case "end":
		b.pcur = m.nextPlace(len(b.places), -1)
	case "esc":
		m.state = m.prev
	case "u":
		if cur != nil && cur.ours {
			return m.unmount(cur.mount)
		}
	case "enter", "right", "m": // not "l": it switches the language
		if cur != nil {
			return m.openPlace(*cur)
		}
	}
	return nil
}

// ---- step 2: folders ----

// openFolder shows the folders step in dir.
func (m *Model) openFolder(dir string) {
	m.browse.step = stepFolders
	m.browse.dir = ""
	m.loadDir(dir)
}

// hiddenDirs are system folders of / that never hold images.
var hiddenDirs = map[string]bool{"proc": true, "sys": true, "dev": true, "run": true, "boot": true, "snap": true}

// hidden is true for names the folders step does not show.
func hidden(dir, name string) bool {
	return strings.HasPrefix(name, ".") || name == "lost+found" ||
		strings.HasPrefix(name, "systemd-private-") || (dir == "/" && hiddenDirs[name])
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
	if err != nil {
		b.err = err.Error()
	}
	b.free, err = m.freeSpace(dir)
	b.hasFree = err == nil

	var out []bentry
	if b.mode == browseBackup {
		out = append(out, bentry{kind: bkSaveHere})
	}
	if dir != "/" {
		out = append(out, bentry{kind: bkParent, name: "..", path: filepath.Dir(dir)})
	}
	var dirs, files []bentry
	for _, it := range items {
		name := it.Name()
		if hidden(dir, name) {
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

func (m *Model) handleFoldersKey(k tea.KeyMsg) tea.Cmd {
	b := &m.browse
	if b.editing {
		m.handleNewDirKey(k)
		return nil
	}
	var cur *bentry
	if b.cur < len(b.entries) {
		cur = &b.entries[b.cur]
	}
	switch k.String() {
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
		b.cur = max(0, len(b.entries)-1)
	case "pgup":
		b.cur = max(0, b.cur-10)
	case "pgdown":
		b.cur = max(0, min(len(b.entries)-1, b.cur+10))
	case "esc":
		b.step = stepPlaces
		m.loadPlaces()
	case "left", "backspace", "h":
		if b.dir != "/" {
			m.loadDir(filepath.Dir(b.dir))
		}
	case "s", "S":
		if b.mode == browseBackup {
			m.openNaming(b.dir)
		}
	case "n", "N":
		if b.mode == browseBackup {
			b.editing, b.newDir = true, ""
		}
	case "enter", "right": // not "l": it switches the language
		if cur == nil {
			break
		}
		switch cur.kind {
		case bkSaveHere:
			m.openNaming(b.dir)
		case bkParent, bkDir:
			m.loadDir(cur.path)
		case bkFile:
			m.pickImage(cur.path)
		}
	}
	return nil
}

// handleNewDirKey edits the name of a new folder, then creates it and enters it.
func (m *Model) handleNewDirKey(k tea.KeyMsg) {
	b := &m.browse
	switch k.Type {
	case tea.KeyEsc:
		b.editing = false
	case tea.KeyEnter:
		name := strings.TrimSpace(b.newDir)
		if name == "" || name == "." || name == ".." {
			return
		}
		path := filepath.Join(b.dir, name)
		if err := os.Mkdir(path, 0o755); err != nil {
			m.status = sRed.Render(tr("Cannot create the folder: ", "Impossible de créer le dossier : ") + err.Error())
			return
		}
		b.editing = false
		m.status = sGreen.Render(tr("Folder created: ", "Dossier créé : ") + path)
		m.loadDir(path)
	case tea.KeyBackspace:
		if r := []rune(b.newDir); len(r) > 0 {
			b.newDir = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		for _, r := range k.Runes {
			if r != '/' && unicode.IsPrint(r) && len([]rune(b.newDir)) < 80 {
				b.newDir += string(r)
			}
		}
	}
}

func (m *Model) handleBrowseKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.browse.formatting != "" {
		return m, nil // wait for the partition
	}
	if m.browse.step == stepPlaces {
		return m, m.handlePlacesKey(k.String())
	}
	return m, m.handleFoldersKey(k)
}

// refreshBrowse reloads the current step after a rescan or a language switch.
func (m *Model) refreshBrowse() {
	b := &m.browse
	if b.step == stepPlaces {
		m.loadPlaces()
		return
	}
	cur := b.cur
	m.loadDir(b.dir)
	b.cur = min(cur, max(0, len(b.entries)-1))
}

// ---- mounting ----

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
	m.openFolder(dir)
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
		m.openFolder(msg.dir)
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
	if m.state == stBrowse {
		if m.browse.step == stepFolders && usesDir(m.browse.dir, dir) {
			m.browse.step = stepPlaces
		}
		m.refreshBrowse()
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

// ---- rendering ----

func (m *Model) browseTitle() string {
	if m.browse.mode == browseRestore {
		return tr("📄 RESTORE AN IMAGE", "📄 RESTAURER UNE IMAGE")
	}
	what := ""
	if m.src != nil {
		what = " " + m.src.Path + " (" + m.src.Label() + ", " + humanBytes(m.src.Size) + ")"
	}
	return tr("📄 SAVE", "📄 SAUVEGARDER") + what + tr(" TO AN IMAGE", " DANS UNE IMAGE")
}

func (m *Model) renderBrowse(w, h int) string {
	if m.browse.step == stepPlaces {
		return m.renderPlaces(w, h)
	}
	return m.renderFolders(w, h)
}

func (m *Model) renderPlaces(w, h int) string {
	b := m.browse
	step := tr("1 · Where should the image go? Choose a disk or a partition.",
		"1 · Où enregistrer l'image ? Choisissez un disque ou une partition.")
	if b.mode == browseRestore {
		step = tr("1 · Where is the image? Choose a disk or a partition.",
			"1 · Où se trouve l'image ? Choisissez un disque ou une partition.")
	}
	lines := []string{sTitle.Render(m.browseTitle()), sBold.Render(step), ""}
	var tail []string
	if d := m.findDisk(b.format); b.format != "" && d != nil {
		tail = append(tail, "",
			sOrange.Render(tr("⚠ ", "⚠ ")+b.format+tr(" is empty: an ext4 partition will be created over the whole disk (",
				" est vide : une partition ext4 va être créée sur tout le disque (")+humanBytes(d.Size)+
				tr(") to store the image.", ") pour enregistrer l'image.")),
			sKey.Render(tr("[Y]", "[O]"))+tr(" create the partition    ", " créer la partition    ")+sKey.Render(tr("[Esc]", "[Échap]"))+tr(" cancel", " annuler"))
	}
	if b.formatting != "" {
		tail = append(tail, "", sCyan.Render(tr("⏳ Creating the ext4 partition on ", "⏳ Création de la partition ext4 sur ")+b.formatting+"…"))
	}
	lines = append(lines, window(len(b.places), b.pcur, h-2-len(lines)-len(tail), func(i int) string {
		return m.renderPlace(b.places[i], i == b.pcur)
	})...)
	return modal(append(lines, tail...), w, h, cAccent)
}

func (m *Model) renderPlace(p place, selected bool) string {
	marker, style := "    ", lipgloss.NewStyle()
	if selected {
		marker, style = "  "+sCursor.Render("▸ "), sCursor
	}
	switch p.kind {
	case pkDisk:
		return sBold.Render("💾 " + p.text)
	case pkGroup:
		return sBold.Render(p.text)
	case pkNote:
		return "    " + sDim.Render("✖ "+p.reason)
	case pkDir:
		return marker + style.Render(p.text)
	case pkBlank:
		return marker + "○ " + style.Render(tr("empty", "vide")) + "  " +
			sYellow.Render(tr("→ an ext4 partition will be created over the whole disk", "→ une partition ext4 sera créée sur tout le disque"))
	}
	fs := p.fstype
	if fs == "" {
		fs = "—"
	}
	name := "💽 " + filepath.Base(p.dev) + "  " + fs + "  " + humanBytes(p.size)
	switch {
	case p.reason != "":
		return "    " + sDim.Render(name+"  ✖ "+p.reason)
	case p.mount != "":
		s := marker + style.Render(name) + "  " + sGreen.Render(tr("mounted on ", "monté sur ")+p.mount) +
			sDim.Render(" · "+tr("free ", "libre ")+humanBytes(p.free))
		if p.ours {
			s += "  " + sOrange.Render(tr("[mounted by ddeck]", "[monté par ddeck]"))
		}
		return s
	}
	how := tr("not mounted → will be mounted on ", "non monté → sera monté dans ")
	if m.browse.mode == browseRestore {
		how = tr("not mounted → will be mounted read-only on ", "non monté → sera monté en lecture seule dans ")
	}
	return marker + style.Render(name) + "  " + sYellow.Render(how+disk.MountDir(p.dev))
}

// dirOwner names the partition holding dir, from the mount points.
func (m *Model) dirOwner(dir string) string {
	best, owner := "", ""
	for _, d := range m.disks {
		parts := d.Parts
		if len(parts) == 0 {
			parts = []disk.Part{{Path: d.Path, Mountpoints: d.Mountpoints}}
		}
		for _, p := range parts {
			for _, mp := range p.Mountpoints {
				if mp != "[SWAP]" && usesDir(dir, mp) && len(mp) > len(best) {
					best, owner = mp, filepath.Base(p.Path)+" · "+d.Label()
				}
			}
		}
	}
	return owner
}

func (m *Model) renderFolders(w, h int) string {
	b := m.browse
	step := tr("2 · Choose a folder, then [ Save here ] (or S).", "2 · Choisissez un dossier, puis [ Enregistrer ici ] (ou S).")
	if b.mode == browseRestore {
		step = tr("2 · Choose the image file (.img or .img.zst).", "2 · Choisissez le fichier image (.img ou .img.zst).")
	}
	head := sBold.Render(b.dir)
	if b.hasFree {
		head += sDim.Render("   " + tr("free: ", "libre : ") + humanBytes(b.free))
	}
	if o := m.dirOwner(b.dir); o != "" {
		head += sDim.Render("   (" + o + ")")
	}
	lines := []string{sTitle.Render(m.browseTitle()), sBold.Render(step), "", head}
	if b.err != "" {
		lines = append(lines, sRed.Render(b.err))
	}
	if b.editing {
		lines = append(lines, tr("New folder: ", "Nouveau dossier : ")+sCursor.Render(b.newDir+"█")+
			sDim.Render(tr("   Enter create · Esc cancel", "   Entrée créer · Échap annuler")))
	}
	lines = append(lines, "")

	var tail []string
	if b.mode == browseRestore && b.cur < len(b.entries) && b.entries[b.cur].kind == bkFile {
		tail = m.renderPreview(b.entries[b.cur])
	}
	if len(b.entries) == 0 || (len(b.entries) == 1 && b.entries[0].kind == bkParent) {
		if b.mode == browseRestore {
			tail = append([]string{sDim.Render(tr("    no image here", "    aucune image ici"))}, tail...)
		}
	}
	lines = append(lines, window(len(b.entries), b.cur, h-2-len(lines)-len(tail), func(i int) string {
		return m.renderBentry(b.entries[i], i == b.cur)
	})...)
	return modal(append(lines, tail...), w, h, cAccent)
}

// renderPreview describes the selected image from its info file.
func (m *Model) renderPreview(e bentry) []string {
	kind := tr("raw image", "image brute")
	if disk.IsCompressedImage(e.path) {
		kind = tr("zstd compressed image", "image compressée zstd")
	}
	out := []string{"", sTitleOff.Render("─── " + e.name + " · " + kind + " · " + humanBytes(e.size) + " ───")}
	sum, ok := dd.ReadInfoSummary(e.path)
	if !ok {
		return append(out, sDim.Render(tr("No info file (", "Pas de fichier d'info (")+filepath.Base(dd.InfoPath(e.path))+")"))
	}
	if sum.Incomplete {
		out = append(out, sRed.Render(tr("⚠ INCOMPLETE image: the backup did not finish", "⚠ Image INCOMPLÈTE : la sauvegarde ne s'est pas terminée")))
	}
	for i, l := range sum.Lines {
		if i >= 4 {
			break
		}
		out = append(out, sDim.Render(l))
	}
	return out
}

func (m *Model) renderBentry(e bentry, selected bool) string {
	marker, style := "  ", lipgloss.NewStyle()
	if selected {
		marker, style = sCursor.Render("▸ "), sCursor
	}
	switch e.kind {
	case bkSaveHere:
		return marker + sGreen.Bold(selected).Render(tr("[ Save here ]", "[ Enregistrer ici ]"))
	case bkParent:
		return marker + style.Render("..")
	case bkDir:
		return marker + style.Render(e.name+"/")
	default:
		return marker + "📄 " + style.Render(e.name) + "  " + sDim.Render(humanBytes(e.size))
	}
}

// window renders the rows around cur that fit in height lines.
func window(n, cur, height int, row func(int) string) []string {
	if height < 1 {
		height = 1
	}
	start := 0
	if cur >= height {
		start = cur - height + 1
	}
	end := min(n, start+height)
	var out []string
	for i := start; i < end; i++ {
		out = append(out, row(i))
	}
	return out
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
