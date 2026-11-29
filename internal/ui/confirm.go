package ui

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"ddeck/internal/dd"
	"ddeck/internal/disk"
)

type level int

const (
	lvInfo  level = iota // plain warning
	lvWarn               // risky: requires typing YES/OUI
	lvBlock              // prevents the copy
)

type check struct {
	ok    bool
	label string
	lv    level
}

type confirmState struct {
	plan    dd.Plan
	checks  []check
	srcC    disk.Content
	dstC    disk.Content
	info    dd.InfoSummary // restore: the image's info file
	hasInfo bool
	blocked bool
	needOui bool
	verify  bool
	input   string
	msg     string
}

// pairProblem reports a source/destination pair that must never be copied.
// The destination list already filters these out; this is only a safety net,
// so these checks are not shown in the dialog.
func pairProblem(src, dst *disk.Disk) string {
	switch {
	case src.Path == dst.Path:
		return tr("Source and destination are the same disk.", "La source et la destination sont le même disque.")
	case dst.Size < src.Size:
		return tr("The destination is too small (", "La destination est trop petite (") +
			humanBytes(dst.Size) + " < " + humanBytes(src.Size) + ")."
	case dst.IsSystem():
		return tr("The destination is the system disk.", "La destination est le disque système.")
	}
	return ""
}

// refuseDest shows why the destination cannot be used and goes back to its list.
func (m *Model) refuseDest(msg string) {
	m.status = sRed.Render(msg)
	m.dst, m.state = nil, stDest
}

// openConfirm re-reads the real state of both ends, then prepares the dialog.
func (m *Model) openConfirm() {
	toDisk := !m.dst.IsImage()
	if toDisk {
		if msg := pairProblem(m.src, m.dst); msg != "" {
			m.refuseDest(msg)
			return
		}
	}
	if disks, err := m.listDisks(); err == nil {
		m.disks = disks
	}
	src, dst := m.src, m.dst
	if !src.IsImage() {
		src = m.findDisk(src.Path)
	}
	if toDisk {
		dst = m.findDisk(dst.Path)
	}
	if src == nil || dst == nil {
		m.status = sRed.Render(tr("Disk not found, rescan (r).", "Disque introuvable, rafraîchissez (r)."))
		m.src, m.dst, m.state = nil, nil, stSource
		return
	}
	// Sizes are re-read: check again in case a disk changed since the scan.
	if toDisk {
		if msg := pairProblem(src, dst); msg != "" {
			m.src = src
			m.refuseDest(msg)
			return
		}
	}
	m.src, m.dst = src, dst

	cs := confirmState{plan: dd.Optimize(*src, *dst)}
	if !src.IsImage() {
		cs.srcC = disk.Inspect(*src)
		m.content[src.Path] = cs.srcC
	} else {
		cs.info, cs.hasInfo = dd.ReadInfoSummary(src.Path)
	}
	if toDisk {
		cs.dstC = disk.Inspect(*dst)
		m.content[dst.Path] = cs.dstC
	}
	cs.checks = m.buildChecks(&cs)
	for _, c := range cs.checks {
		if !c.ok && c.lv == lvBlock {
			cs.blocked = true
		}
		if !c.ok && c.lv == lvWarn {
			cs.needOui = true
		}
	}
	m.confirm = cs
	m.state = stConfirm
}

// buildChecks lists the safety checks in the current language.
func (m *Model) buildChecks(cs *confirmState) []check {
	src := m.src
	checks := []check{{m.isRoot, tr("Root privileges (sudo)", "Droits root (sudo)"), lvBlock}}
	if name, gnu := m.ddBinary(); !gnu {
		checks = append(checks, check{false, tr("GNU dd not found ("+name+" is another dd, e.g. uutils): install gnu-coreutils (gnudd) or coreutils-from-gnu",
			"GNU dd introuvable ("+name+" est un autre dd, par ex. uutils) : installez gnu-coreutils (gnudd) ou coreutils-from-gnu"), lvBlock})
	}

	srcMount := check{!src.Mounted(), tr("The source is not mounted", "La source n'est pas montée"), lvInfo}
	if src.Mounted() {
		srcMount.label = tr("The source is mounted: the copy may be inconsistent if it is modified",
			"La source est montée : la copie peut être incohérente si elle est modifiée")
	}

	switch cs.plan.Mode {
	case dd.Backup:
		checks = append(checks, m.backupChecks(cs)...)
		return append(checks, srcMount)
	case dd.Restore:
		checks = append(checks, m.destChecks(cs)...)
		return append(checks, m.restoreChecks(cs)...)
	}

	sc := cs.srcC
	srcLabel := tr("The source contains data (", "La source contient des données (") + sc.Summary() + ")"
	if !sc.HasData() {
		srcLabel = tr("The source looks empty (", "La source semble vide (") + sc.Summary() + ")"
	}
	checks = append(checks, m.destChecks(cs)...)
	checks = append(checks, check{sc.HasData(), srcLabel, lvWarn})
	return append(checks, srcMount)
}

// destChecks are the checks of a destination disk (disk copy and restore).
func (m *Model) destChecks(cs *confirmState) []check {
	dst, dc := m.dst, cs.dstC
	mountLabel := tr("The destination is not mounted", "La destination n'est pas montée")
	if dst.Mounted() {
		mountLabel = tr("The destination is mounted (", "La destination est montée (") +
			strings.Join(dst.AllMountpoints(), ", ") + tr("): unmount it", ") : démontez-la")
	}
	dstLabel := tr("The destination is empty", "La destination est vide")
	switch {
	case dc.HasData():
		dstLabel = tr("The destination contains data (", "La destination contient des données (") + dc.Summary() + ")"
	case !dc.Checked:
		dstLabel = tr("Destination content unreadable: cannot verify that it is empty",
			"Contenu de la destination illisible : impossible de vérifier qu'elle est vide")
	}
	return []check{
		{!dst.Mounted(), mountLabel, lvBlock},
		{dc.Empty(), dstLabel, lvWarn},
	}
}

func (m *Model) restoreChecks(cs *confirmState) []check {
	var out []check
	if cs.plan.Compressed && !m.hasZstd() {
		out = append(out, check{false, tr("zstd is not installed", "zstd n'est pas installé"), lvBlock})
	}
	switch {
	case !cs.hasInfo:
		out = append(out, check{false, tr("No info file next to the image", "Pas de fichier d'info à côté de l'image"), lvInfo})
	case cs.info.Incomplete:
		out = append(out, check{false, tr("The info file says this image is INCOMPLETE",
			"Le fichier d'info indique que cette image est INCOMPLÈTE"), lvWarn})
	default:
		out = append(out, check{true, tr("The info file says the image is complete",
			"Le fichier d'info indique que l'image est complète"), lvInfo})
	}
	return out
}

func (m *Model) backupChecks(cs *confirmState) []check {
	src, img := m.src, m.dst
	dir := dirOf(img.Path)
	var out []check

	onSource := false
	for _, d := range m.disksOf(dir) {
		if d == src.Path {
			onSource = true
		}
	}
	out = append(out, check{!onSource, tr("The image is not written on the disk being saved",
		"L'image n'est pas écrite sur le disque sauvegardé"), lvBlock})
	if onSource {
		out[len(out)-1].label = tr("The folder is on the disk being saved: choose another disk",
			"Le dossier est sur le disque sauvegardé : choisissez un autre disque")
	}

	if free, err := m.freeSpace(dir); err == nil {
		enough := free >= src.Size
		label := tr("Free space: ", "Espace libre : ") + humanBytes(free) + " / " + humanBytes(src.Size)
		lv := lvBlock
		if cs.plan.Compressed {
			lv = lvInfo
			if !enough {
				label += tr(" (may be enough once compressed)", " (peut suffire une fois compressée)")
			}
		}
		out = append(out, check{enough, label, lv})
	}

	exists := false
	if _, err := os.Stat(img.Path); err == nil {
		exists = true
	}
	label := tr("The file does not exist yet", "Le fichier n'existe pas encore")
	if exists {
		label = tr("The file already exists: it will be overwritten", "Le fichier existe déjà : il sera écrasé")
	}
	out = append(out, check{!exists, label, lvWarn})

	if !cs.srcC.HasData() {
		out = append(out, check{false, tr("The source looks empty (", "La source semble vide (") + cs.srcC.Summary() + ")", lvInfo})
	}
	return out
}

func dirOf(path string) string {
	if i := strings.LastIndexByte(path, '/'); i > 0 {
		return path[:i]
	}
	return "/"
}

// confirmWord is the word to type to force a risky copy.
func confirmWord() string { return tr("YES", "OUI") }

func (m *Model) handleConfirmKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	c := &m.confirm
	back := func() (tea.Model, tea.Cmd) {
		if m.dst.IsImage() { // backup: back to the name of the image
			m.state = stName
			return m, nil
		}
		m.dst, m.state = nil, stDest
		return m, nil
	}
	switch k.String() {
	case "esc":
		return back()
	case "v", "V": // neither YES nor OUI contains a v
		if !c.blocked {
			c.verify = !c.verify
		}
		return m, nil
	}
	if c.blocked {
		return m, nil
	}
	if !c.needOui {
		switch k.String() {
		case "o", "O", "y", "Y":
			return m, m.launch()
		case "n", "N":
			return back()
		}
		return m, nil
	}
	switch k.Type {
	case tea.KeyEnter:
		if w := strings.ToUpper(strings.TrimSpace(c.input)); w == "YES" || w == "OUI" {
			return m, m.launch()
		}
		c.msg = tr("Type exactly "+confirmWord()+" to go ahead.", "Tapez exactement "+confirmWord()+" pour continuer.")
	case tea.KeyBackspace:
		if len(c.input) > 0 {
			c.input = c.input[:len(c.input)-1]
		}
	case tea.KeyRunes:
		if len(c.input) < 8 {
			c.input += string(k.Runes)
		}
	}
	return m, nil
}

func (m *Model) diskLine(role string, d *disk.Disk, c disk.Content) string {
	if d.IsImage() {
		return sBold.Render(role) + "  " + sCursor.Render(d.Path) + "  " + sCyan.Render(d.Kind().String()) +
			"  " + sDim.Render("["+endDetail(*d)+"]")
	}
	return sBold.Render(role) + "  " + sCursor.Render(d.Path) + "  " + sCyan.Render(d.Kind().String()) +
		"  " + d.Label() + "  " + humanBytes(d.Size) + "  " + sDim.Render("["+c.Summary()+"]")
}

func (m *Model) renderConfirm(w, h int) string {
	c := m.confirm
	title := tr("③ CONFIRM COPY", "③ CONFIRMATION DE LA COPIE")
	switch c.plan.Mode {
	case dd.Backup:
		title = tr("③ CONFIRM BACKUP TO AN IMAGE", "③ CONFIRMATION DE LA SAUVEGARDE EN IMAGE")
	case dd.Restore:
		title = tr("③ CONFIRM RESTORE FROM AN IMAGE", "③ CONFIRMATION DE LA RESTAURATION D'IMAGE")
	}
	lines := []string{
		sTitle.Render(title),
		"",
		m.diskLine("SOURCE     ", m.src, c.srcC),
	}
	if c.hasInfo { // what the image's info file says about the original disk
		for _, l := range c.info.Lines {
			lines = append(lines, "             "+sDim.Render(l))
		}
	}
	lines = append(lines, m.diskLine("DESTINATION", m.dst, c.dstC), "", sBold.Render(tr("Checks", "Vérifications")))
	for _, ch := range c.checks {
		switch {
		case ch.ok:
			lines = append(lines, "  "+sGreen.Render("✔")+" "+ch.label)
		case ch.lv == lvInfo:
			lines = append(lines, "  "+sYellow.Render("⚠ "+ch.label))
		case ch.lv == lvWarn:
			lines = append(lines, "  "+sOrange.Render("✖ "+ch.label))
		default:
			lines = append(lines, "  "+sRed.Render("✖ "+ch.label))
		}
	}
	verify := sDim.Render(tr("no", "non"))
	if c.verify {
		verify = sGreen.Render(tr("yes (the copy will take about twice as long)", "oui (la copie prendra environ deux fois plus de temps)"))
	}
	lines = append(lines, "",
		sBold.Render(tr("Tuning: ", "Optimisation : "))+c.plan.Desc,
		sDim.Render(c.plan.Command()),
		sKey.Render("[v]")+tr(" Verify after the copy: ", " Vérifier après la copie : ")+verify,
		"",
	)

	erase := tr("All data on "+m.dst.Path+" will be erased.", "Toutes les données de "+m.dst.Path+" seront effacées.")
	eraseHard := tr("All data on "+m.dst.Path+" will be PERMANENTLY erased.", "Toutes les données de "+m.dst.Path+" seront DÉFINITIVEMENT effacées.")
	risk := tr("⚠ RISK OF SWAPPING SOURCE / DESTINATION!", "⚠ RISQUE D'INVERSION SOURCE / DESTINATION !")
	start := tr(" start the copy    ", " lancer la copie    ")
	if c.plan.Mode == dd.Backup {
		erase = tr("The image will be written to ", "L'image sera écrite dans ") + m.dst.Path
		eraseHard = tr("The existing file "+m.dst.Path+" will be overwritten.", "Le fichier existant "+m.dst.Path+" sera écrasé.")
		risk = tr("⚠ THE FILE ALREADY EXISTS!", "⚠ LE FICHIER EXISTE DÉJÀ !")
		start = tr(" start the backup    ", " lancer la sauvegarde    ")
	} else if c.plan.Mode == dd.Restore {
		risk = tr("⚠ CHECK BEFORE RESTORING!", "⚠ VÉRIFIEZ AVANT DE RESTAURER !")
		start = tr(" start the restore    ", " lancer la restauration    ")
	}

	border := cAccent
	switch {
	case c.blocked:
		border = cRed
		lines = append(lines, sRed.Render(tr("Copy not possible: fix the items in red. [Esc] back", "Copie impossible : corrigez les points en rouge. [Échap] retour")))
	case c.needOui:
		border = cOrange
		lines = append(lines,
			sOrange.Bold(true).Render(risk),
			sRed.Render(eraseHard),
			tr("Type ", "Tapez ")+sBold.Render(confirmWord())+tr(" then Enter to go ahead: ", " puis Entrée pour continuer : ")+sCursor.Render(c.input+"█"),
		)
		if c.msg != "" {
			lines = append(lines, sRed.Render(c.msg))
		}
	default:
		lines = append(lines,
			sRed.Render(erase),
			sKey.Render(tr("[Y]", "[O]"))+start+sKey.Render("[N]")+tr(" back", " retour"),
		)
	}
	return modal(lines, w, h, border)
}

func (m *Model) renderQuit(w, h int) string {
	lines := []string{
		sOrange.Bold(true).Render(tr("Copies are running (", "Des copies sont en cours (") + itoa(m.running()) + ")."),
		"",
		tr("Quitting now will interrupt them: the destination disks will be incomplete.",
			"Quitter maintenant les interrompra : les disques de destination seront incomplets."),
		"",
		sKey.Render(tr("[Y]", "[O]")) + tr(" quit and cancel    ", " quitter et annuler    ") + sKey.Render("[N]") + tr(" stay", " rester"),
	}
	return modalPadded(lines, w, h, cOrange)
}
