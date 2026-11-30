// Package ui implements ddeck's Bubble Tea interface.
package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ddeck/internal/dd"
	"ddeck/internal/disk"
	"ddeck/internal/i18n"
	"ddeck/internal/power"
	"ddeck/internal/version"
)

// tr returns en or fr depending on the active language.
func tr(en, fr string) string { return i18n.S(en, fr) }

type state int

const (
	stSource state = iota
	stDest
	stConfirm
	stJobs
	stQuit
	stBrowse   // file browser (image backup or restore)
	stName     // name of the image
	stCompress // compress the image?
)

type scanMsg struct {
	disks   []disk.Disk
	content map[string]disk.Content
	err     error
}

type tickMsg time.Time

// Model is the application's root model.
type Model struct {
	isRoot bool
	send   func(tea.Msg)

	width, height int

	disks    []disk.Disk
	content  map[string]disk.Content
	scanning bool
	scanErr  error
	asked    bool // the user pressed r: report the end of the scan in the status line

	state, prev    state
	srcCur, dstCur int
	src, dst       *disk.Disk // either can be an image file (disk.Disk.IsImage)

	confirm confirmState
	browse  browseState
	naming  nameState
	mounts  map[string]string // folders mounted by ddeck → device
	parked  map[string]string // folders ddeck unmounted after a copy, remounted to verify it

	jobs   []*dd.Job
	jobCur int
	nextID int

	// Power off once every copy is done: p arms it, the end of the last copy
	// starts a countdown, and main powers off after ddeck has quit.
	poweroff   bool
	poweroffAt time.Time // countdown end, zero when no countdown runs
	powerNow   bool      // the countdown ended: power off after quitting

	bar    progress.Model
	status string

	// System access, replaced in tests.
	notify    func(body string)
	ddBinary  func() (string, bool)
	listDisks func() ([]disk.Disk, error)
	hasZstd   func() bool
	disksOf   func(dir string) []string
	freeSpace func(dir string) (int64, error)
	hold      func() bool
	release   func()

	hasFormatTools func() bool
	prepareDisk    func(dev string) (part, dir string, err error)
}

// New creates the model.
func New(isRoot bool) *Model {
	return &Model{
		isRoot:    isRoot,
		content:   map[string]disk.Content{},
		mounts:    map[string]string{},
		parked:    map[string]string{},
		scanning:  true,
		nextID:    1,
		bar:       progress.New(progress.WithDefaultGradient()),
		notify:    notifyEnd,
		ddBinary:  dd.Binary,
		listDisks: disk.List,
		hasZstd:   disk.HasZstd,
		disksOf:   disk.DisksOf,
		freeSpace: disk.FreeSpace,
		hold:      power.Hold,
		release:   power.Release,

		hasFormatTools: disk.HasFormatTools,
		prepareDisk:    prepareDisk,
	}
}

// poweroffDelay leaves time to cancel before the machine powers off.
const poweroffDelay = 60 * time.Second

// PowerOffRequested tells main to power the machine off after Shutdown.
func (m *Model) PowerOffRequested() bool { return m.powerNow }

// togglePoweroff arms or disarms "power off when every copy is done".
func (m *Model) togglePoweroff() {
	if !m.poweroff && !m.isRoot {
		m.status = sRed.Render(tr("Powering off needs root (sudo).", "Éteindre l'ordinateur nécessite root (sudo)."))
		return
	}
	m.poweroff, m.poweroffAt = !m.poweroff, time.Time{}
	switch {
	case !m.poweroff:
		m.status = sGreen.Render(tr("The computer will stay on.", "L'ordinateur restera allumé."))
	case m.running() == 0:
		m.status = sOrange.Render(tr("The computer will power off when the next copies are done.",
			"L'ordinateur s'éteindra quand les prochaines copies seront terminées."))
	default:
		m.status = sOrange.Render(tr("The computer will power off when every copy is done.",
			"L'ordinateur s'éteindra quand toutes les copies seront terminées."))
	}
}

// poweroffTick runs the countdown started when the last copy ended.
func (m *Model) poweroffTick(now time.Time) tea.Cmd {
	if !m.poweroff || m.poweroffAt.IsZero() {
		return nil
	}
	if m.running() > 0 { // a verification started meanwhile: wait for it
		m.poweroffAt = time.Time{}
		return nil
	}
	if now.Before(m.poweroffAt) {
		return nil
	}
	m.powerNow = true
	return tea.Quit
}

// SetSender wires the message send function (tea.Program.Send).
func (m *Model) SetSender(send func(tea.Msg)) { m.send = send }

func (m *Model) sendFn() func(any) {
	return func(msg any) {
		if m.send != nil {
			m.send(msg)
		}
	}
}

// Shutdown interrupts running copies, waits for them, lets the machine sleep
// again and unmounts what ddeck mounted.
func (m *Model) Shutdown() {
	for _, j := range m.jobs {
		j.Cancel()
	}
	for _, j := range m.jobs {
		j.Wait(15 * time.Second)
	}
	m.release()
	for dir := range m.mounts {
		disk.Unmount(dir)
	}
}

func scanCmd() tea.Msg {
	disks, err := disk.List()
	content := map[string]disk.Content{}
	for _, d := range disks {
		content[d.Path] = disk.Inspect(d)
	}
	return scanMsg{disks: disks, content: content, err: err}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *Model) Init() tea.Cmd { return tea.Batch(scanCmd, tick()) }

func (m *Model) rescan() tea.Cmd {
	m.scanning = true
	return scanCmd
}

func (m *Model) job(id int) *dd.Job {
	for _, j := range m.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (m *Model) running() int {
	n := 0
	for _, j := range m.jobs {
		if j.Running() {
			n++
		}
	}
	return n
}

// updatePower blocks sleep while something runs.
func (m *Model) updatePower() {
	if m.running() > 0 {
		m.hold()
	} else {
		m.release()
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case scanMsg:
		m.scanning = false
		m.scanErr = msg.err
		if m.asked {
			m.asked = false
			if msg.err != nil {
				m.status = sRed.Render(tr("Detection failed: ", "Échec de la détection : ") + msg.err.Error())
			} else {
				m.status = sGreen.Render(fmt.Sprintf(tr("%d disks detected.", "%d disques détectés."), len(msg.disks)))
			}
		}
		m.disks = msg.disks
		m.content = msg.content
		if m.src != nil && !m.src.IsImage() {
			if d := m.findDisk(m.src.Path); d != nil {
				m.src = d
			} else if m.state == stSource || m.state == stDest {
				m.src, m.state = nil, stSource
				m.status = tr("The source disk disappeared.", "Le disque source a disparu.")
			}
		}
		if m.state == stBrowse {
			m.refreshBrowse()
		}
		m.clampCursors()

	case tickMsg:
		if cmd := m.poweroffTick(time.Time(msg)); cmd != nil {
			return m, cmd
		}
		return m, tick()

	case dd.ProgressMsg:
		if j := m.job(msg.ID); j != nil {
			j.Apply(msg)
		}

	case dd.DoneMsg:
		if j := m.job(msg.ID); j != nil {
			j.Finish(msg)
			if j.Status == dd.Done && j.Verify {
				j.StartVerify(m.sendFn())
				m.status = sCyan.Render(tr("Copy #", "Copie #") + itoa(j.ID) + tr(" done, verifying…", " terminée, vérification…"))
				return m, m.rescan()
			}
			m.endJob(j)
		}
		return m, m.rescan()

	case dd.VerifyDoneMsg:
		if j := m.job(msg.ID); j != nil {
			j.FinishVerify(msg)
			m.endJob(j)
		}
		return m, m.rescan()

	case formatDoneMsg:
		return m, m.formatDone(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// endJob reports the end of a job, then frees what it held.
func (m *Model) endJob(j *dd.Job) {
	name := tr("Copy #", "Copie #") + itoa(j.ID)
	var text string
	style := sGreen
	switch {
	case j.Status == dd.Failed:
		text, style = name+tr(" failed.", " en erreur."), sRed
	case j.Status == dd.Canceled:
		text, style = name+tr(" canceled.", " annulée."), sYellow
	case j.VerifyState == dd.VerifyOK:
		text = name + tr(" done and verified.", " terminée et vérifiée.")
	case j.VerifyState == dd.VerifyMismatch:
		text, style = name+tr(" done, but the verification found a difference.", " terminée, mais la vérification a trouvé une différence."), sRed
	case j.VerifyState == dd.VerifyFailed:
		text, style = name+tr(" done, the verification failed.", " terminée, la vérification a échoué."), sOrange
	case j.ReadErrors > 0:
		text, style = name+fmt.Sprintf(tr(" done with %d read errors.", " terminée avec %d erreurs de lecture."), j.ReadErrors), sOrange
	default:
		text = name + tr(" done.", " terminée.")
	}
	m.status = style.Render(text)
	m.notify(text + "  " + j.Src.Path + " → " + j.Dst.Path)
	m.autoUnmount(j)
	m.updatePower()
	if m.poweroff && m.running() == 0 {
		m.poweroffAt = time.Now().Add(poweroffDelay)
		m.status = sOrange.Render(tr("Every copy is done.", "Toutes les copies sont terminées."))
		m.notify(tr("Every copy is done: the computer powers off in 1 minute.",
			"Toutes les copies sont terminées : l'ordinateur s'éteint dans 1 minute."))
	}
}

// autoUnmount unmounts the folders ddeck mounted for j once no running job uses them.
func (m *Model) autoUnmount(j *dd.Job) {
	for dir := range m.mounts {
		if !usesDir(j.Src.Path, dir) && !usesDir(j.Dst.Path, dir) {
			continue
		}
		inUse := false
		for _, o := range m.jobs {
			if o.Running() && (usesDir(o.Src.Path, dir) || usesDir(o.Dst.Path, dir)) {
				inUse = true
			}
		}
		if !inUse && disk.Unmount(dir) == nil {
			m.parked[dir] = m.mounts[dir]
			delete(m.mounts, dir)
		}
	}
}

func (m *Model) findDisk(path string) *disk.Disk {
	for i := range m.disks {
		if m.disks[i].Path == path {
			d := m.disks[i]
			return &d
		}
	}
	return nil
}

func (m *Model) clampCursors() {
	clamp := func(c, n int) int {
		if c >= n {
			c = n - 1
		}
		if c < 0 {
			c = 0
		}
		return c
	}
	m.srcCur = clamp(m.srcCur, len(m.sourceEntries()))
	m.dstCur = clamp(m.dstCur, len(m.destEntries()))
	m.jobCur = clamp(m.jobCur, len(m.jobs))
}

func (m *Model) askQuit() (tea.Model, tea.Cmd) {
	if m.running() == 0 {
		return m, tea.Quit
	}
	if m.state != stQuit {
		m.prev = m.state
	}
	m.state = stQuit
	return m, nil
}

func (m *Model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()

	// l switches the language, except while typing (F2 works everywhere).
	if key == "f2" || ((key == "l" || key == "L") && !m.typing()) {
		m.toggleLang()
		return m, nil
	}

	if m.state == stQuit {
		switch key {
		case "o", "O", "y", "Y", "ctrl+c":
			for _, j := range m.jobs {
				j.Cancel()
			}
			return m, tea.Quit
		case "n", "N", "esc":
			m.state = m.prev
		}
		return m, nil
	}
	if key == "ctrl+c" {
		return m.askQuit()
	}
	switch m.state {
	case stConfirm:
		return m.handleConfirmKey(k)
	case stBrowse:
		return m.handleBrowseKey(k)
	case stName:
		return m.handleNameKey(k)
	case stCompress:
		return m.handleCompressKey(k)
	}

	switch key {
	case "q":
		return m.askQuit()
	case "r":
		m.status, m.asked = tr("Detecting disks…", "Détection des disques…"), true
		return m, m.rescan()
	case "p", "P":
		m.togglePoweroff()
		return m, nil
	case "tab":
		if m.state == stJobs {
			m.state = m.prev
		} else if len(m.jobs) > 0 {
			m.prev, m.state = m.state, stJobs
		}
		return m, nil
	}

	up := key == "up" || key == "k"
	down := key == "down" || key == "j"

	switch m.state {
	case stSource:
		entries := m.sourceEntries()
		switch {
		case up && m.srcCur > 0:
			m.srcCur--
		case down && m.srcCur < len(entries)-1:
			m.srcCur++
		case key == "enter" && m.srcCur < len(entries):
			e := entries[m.srcCur]
			if e.image {
				m.openBrowser(browseRestore)
				break
			}
			if e.reason != "" {
				m.status = sRed.Render(e.d.Path + " : " + e.reason)
				break
			}
			d := e.d
			m.src, m.dstCur, m.state, m.status = &d, 0, stDest, ""
		}

	case stDest:
		entries := m.destEntries()
		switch {
		case up && m.dstCur > 0:
			m.dstCur--
		case down && m.dstCur < len(entries)-1:
			m.dstCur++
		case key == "esc" || key == "backspace":
			m.src, m.state, m.status = nil, stSource, ""
		case key == "enter" && m.dstCur < len(entries):
			e := entries[m.dstCur]
			if e.image {
				m.openBrowser(browseBackup)
				break
			}
			if e.reason != "" {
				m.status = sRed.Render(e.d.Path + " : " + e.reason)
				break
			}
			d := e.d
			m.dst = &d
			m.openConfirm()
		}

	case stJobs:
		var j *dd.Job
		if m.jobCur < len(m.jobs) {
			j = m.jobs[m.jobCur]
		}
		switch {
		case up && m.jobCur > 0:
			m.jobCur--
		case down && m.jobCur < len(m.jobs)-1:
			m.jobCur++
		case key == "esc":
			m.state = m.prev
		case key == "x" && j != nil && j.Running():
			j.Cancel()
			m.status = sYellow.Render(tr("Canceling copy #", "Annulation de la copie #") + itoa(j.ID) + "…")
		case key == "v" && j != nil:
			m.toggleVerify(j)
		case key == "d" && j != nil && !j.Running():
			m.jobs = append(m.jobs[:m.jobCur], m.jobs[m.jobCur+1:]...)
			m.clampCursors()
			if len(m.jobs) == 0 {
				m.state = m.prev
			}
		}
	}
	return m, nil
}

// toggleVerify: on a running copy, switches the verification after it;
// on a finished copy, verifies it now.
func (m *Model) toggleVerify(j *dd.Job) {
	id := tr("copy #", "copie #") + itoa(j.ID)
	switch {
	case j.Running() && j.Phase == dd.PhaseCopy:
		j.Verify = !j.Verify
		if j.Verify {
			m.status = sCyan.Render(tr("Verification after ", "Vérification après la ") + id + tr(": on", " : activée"))
		} else {
			m.status = sDim.Render(tr("Verification after ", "Vérification après la ") + id + tr(": off", " : désactivée"))
		}
	case j.CanVerify():
		// The image may sit on a partition ddeck unmounted after the copy: remount it.
		for dir, dev := range m.parked {
			if usesDir(j.Src.Path, dir) || usesDir(j.Dst.Path, dir) {
				if _, err := disk.Mount(dev, true); err != nil {
					m.status = sRed.Render(tr("Cannot mount ", "Impossible de monter ") + dev + " : " + err.Error())
					return
				}
				m.mounts[dir] = dev
				delete(m.parked, dir)
			}
		}
		j.Verify = true
		j.StartVerify(m.sendFn())
		m.updatePower()
		m.status = sCyan.Render(tr("Verifying ", "Vérification de la ") + id + "…")
	}
}

// typing is true while a text field takes the keyboard.
func (m *Model) typing() bool {
	return (m.state == stConfirm && m.confirm.needOui && !m.confirm.blocked) ||
		(m.state == stName && m.naming.editing) ||
		(m.state == stBrowse && m.browse.editing)
}

// toggleLang switches between English and French and refreshes translated state.
func (m *Model) toggleLang() {
	l := i18n.Toggle()
	if m.state == stConfirm && m.src != nil && m.dst != nil {
		m.confirm.checks = m.buildChecks(&m.confirm)
		m.confirm.msg = ""
	}
	if m.state == stBrowse {
		m.refreshBrowse()
	}
	m.status = sCyan.Render(tr("Language: ", "Langue : ") + l.Name())
}

// launch starts the confirmed copy and returns to source selection.
func (m *Model) launch() tea.Cmd {
	j := dd.NewJob(m.nextID, *m.src, *m.dst, m.confirm.plan)
	j.Verify = m.confirm.verify
	m.nextID++
	if err := j.Start(m.sendFn()); err != nil {
		j.Fail(err)
		m.status = sRed.Render(tr("Could not start dd: ", "Impossible de lancer dd : ") + err.Error())
	} else {
		m.status = sGreen.Render(tr("Copy #", "Copie #") + itoa(j.ID) + tr(" started: ", " lancée : ") +
			endName(j.Src) + " → " + endName(j.Dst))
	}
	m.jobs = append(m.jobs, j)
	m.jobCur = len(m.jobs) - 1
	m.src, m.dst = nil, nil
	m.srcCur, m.dstCur = 0, 0
	m.state = stSource
	m.updatePower()
	return m.rescan()
}

func (m *Model) View() string {
	if m.width == 0 {
		return tr("Loading…", "Chargement…")
	}
	w := m.width
	avail := m.height - 2
	topH := avail * 45 / 100
	if len(m.jobs) == 0 {
		topH = avail * 65 / 100
	}
	switch m.state {
	case stConfirm, stQuit, stBrowse, stName, stCompress:
		topH = avail * 65 / 100
	}
	if topH < 10 {
		topH = 10
	}
	jobsH := avail - topH
	if jobsH < 5 {
		jobsH = 5
	}

	var top string
	switch m.state {
	case stConfirm:
		top = m.renderConfirm(w, topH)
	case stQuit:
		top = m.renderQuit(w, topH)
	case stBrowse:
		top = m.renderBrowse(w, topH)
	case stName:
		top = m.renderName(w, topH)
	case stCompress:
		top = m.renderCompress(w, topH)
	default:
		lw := w / 2
		active := m.state
		if active == stJobs {
			active = m.prev
		}
		left := m.renderList("① SOURCE", m.sourceEntries(), m.srcCur, active == stSource && m.state != stJobs, false, lw, topH)
		right := m.renderList("② DESTINATION", m.destEntries(), m.dstCur, active == stDest && m.state != stJobs, true, w-lw, topH)
		top = lipgloss.JoinHorizontal(lipgloss.Top, left, right)
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		m.renderHeader(w),
		top,
		m.renderJobs(w, jobsH),
		m.renderHelp(w),
	)
}

func (m *Model) renderHeader(w int) string {
	left := sHeader.Render("ddeck " + version.Version + tr(" — disk cloning", " — clonage de disques"))
	if m.status != "" {
		left += "  " + strings.ReplaceAll(m.status, "\n", " ") // the header is one line
	}
	right := sGreen.Render("root ✔")
	if !m.isRoot {
		right = sRed.Render(tr("⚠ not root: read-only, run with sudo", "⚠ pas root : lecture seule, lancez avec sudo"))
	}
	if m.scanning {
		right = sDim.Render(tr("scanning… ", "analyse… ")) + right
	}
	if s := m.poweroffInfo(); s != "" {
		right = s + sDim.Render(" · ") + right
	}
	right = sKey.Render("["+i18n.Current().Code()+"]") + " " + right
	return fit([]string{spread(left, right+" ", w)}, w, 1)
}

// poweroffInfo tells in the header what happens when the copies are done.
func (m *Model) poweroffInfo() string {
	switch {
	case m.poweroff && !m.poweroffAt.IsZero():
		left := time.Until(m.poweroffAt).Round(time.Second)
		if left < 0 {
			left = 0
		}
		return sRed.Render(fmt.Sprintf(tr("⏻ powering off in %d s (p: cancel)", "⏻ extinction dans %d s (p : annuler)"), int(left.Seconds())))
	case m.poweroff:
		return sOrange.Render(tr("⏻ powers off when done", "⏻ s'éteindra à la fin"))
	case m.running() > 0:
		return sDim.Render(tr("⏻ stays on when done", "⏻ restera allumé à la fin"))
	}
	return ""
}

func (m *Model) renderHelp(w int) string {
	lang := tr("Français", "English")
	esc, back := tr("Esc", "Échap"), tr("back", "retour")
	pw := tr("power off when done", "éteindre à la fin")
	if m.poweroff {
		pw = tr("stay on", "rester allumé")
	}
	var s string
	switch m.state {
	case stSource:
		s = help("↑/↓", tr("move", "naviguer"), tr("Enter", "Entrée"), tr("pick source", "choisir la source"),
			"Tab", tr("copies", "copies"), "r", tr("rescan", "rafraîchir"), "p", pw, "l", lang, "q", tr("quit", "quitter"))
	case stDest:
		s = help("↑/↓", tr("move", "naviguer"), tr("Enter", "Entrée"), tr("pick destination", "choisir la destination"),
			esc, back, "Tab", tr("copies", "copies"), "r", tr("rescan", "rafraîchir"), "p", pw, "l", lang, "q", tr("quit", "quitter"))
	case stConfirm:
		switch {
		case m.confirm.blocked:
			s = help(esc, back, "l", lang)
		case m.confirm.needOui:
			s = help(confirmWord()+tr(" + Enter", " + Entrée"), tr("go ahead", "continuer"),
				"v", tr("verify after", "vérifier après"), esc, back, "F2", lang)
		default:
			s = help(tr("Y", "O"), tr("start", "lancer"), "v", tr("verify after", "vérifier après"),
				tr("N/Esc", "N/Échap"), back, "l", lang)
		}
	case stBrowse:
		switch {
		case m.browse.formatting != "":
			s = help("l", lang)
		case m.browse.format != "":
			s = help(tr("Y", "O"), tr("create the ext4 partition", "créer la partition ext4"), tr("N/Esc", "N/Échap"), tr("cancel", "annuler"), "l", lang)
		case m.browse.step == stepPlaces:
			s = help("↑/↓", tr("move", "naviguer"), tr("Enter", "Entrée"), tr("open / mount", "ouvrir / monter"),
				"u", tr("unmount", "démonter"), esc, back, "l", lang)
		case m.browse.editing:
			s = help(tr("Enter", "Entrée"), tr("create the folder", "créer le dossier"), esc, tr("cancel", "annuler"), "F2", lang)
		case m.browse.mode == browseBackup:
			s = help(tr("Enter/→", "Entrée/→"), tr("open", "ouvrir"), "←", tr("parent", "parent"),
				"S", tr("save here", "enregistrer ici"), "N", tr("new folder", "nouveau dossier"), esc, tr("disks", "disques"), "l", lang)
		default:
			s = help(tr("Enter/→", "Entrée/→"), tr("open / choose", "ouvrir / choisir"), "←", tr("parent", "parent"),
				esc, tr("disks", "disques"), "l", lang)
		}
	case stName:
		if m.naming.editing {
			s = help(tr("Enter", "Entrée"), tr("use this name", "utiliser ce nom"), esc, back, "F2", lang)
		} else {
			s = help("↑/↓", tr("move", "naviguer"), tr("Enter", "Entrée"), tr("choose", "choisir"), esc, back, "l", lang)
		}
	case stCompress:
		s = help(tr("Y", "O"), tr("compress", "compresser"), "N", tr("do not compress", "ne pas compresser"), esc, back, "l", lang)
	case stJobs:
		s = help("↑/↓", tr("select", "sélectionner"), "x", tr("cancel", "annuler"),
			"v", tr("verify", "vérifier"), "d", tr("remove from list", "retirer de la liste"),
			tr("Tab/Esc", "Tab/Échap"), back, "p", pw, "l", lang, "q", tr("quit", "quitter"))
	case stQuit:
		s = help(tr("Y", "O"), tr("quit and cancel", "quitter et annuler"), "N", tr("stay", "rester"), "l", lang)
	}
	return fit([]string{s}, w, 1)
}

func itoa(n int) string { return strconv.Itoa(n) }
