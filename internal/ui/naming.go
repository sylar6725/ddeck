package ui

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"ddeck/internal/disk"
)

// nameState is the "name of the image" step of a backup, then the
// "compress?" question.
type nameState struct {
	dir     string
	options []string // proposed names; the custom name is the last row
	cur     int
	editing bool
	input   string
	chosen  string // full path without .zst, set before asking about compression
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// safeName keeps a model name usable in a file name.
func safeName(s string) string {
	s = strings.Trim(unsafeName.ReplaceAllString(strings.TrimSpace(s), "_"), "_.")
	if s == "" {
		return "disk"
	}
	return s
}

// imageNames proposes dd-<model>-<date>.img and dd-<source>-<destination>.img,
// where destination is the disk holding dir (when it can be found).
func imageNames(src disk.Disk, dir string, now time.Time, disksOf func(string) []string) []string {
	model := src.Model
	if model == "" {
		model = src.Name
	}
	names := []string{"dd-" + safeName(model) + "-" + now.Format("20060102") + ".img"}
	if d := disksOf(dir); len(d) > 0 {
		names = append(names, "dd-"+safeName(src.Name)+"-"+safeName(filepath.Base(d[0]))+".img")
	}
	return names
}

// openNaming shows the name choice for an image written in dir.
func (m *Model) openNaming(dir string) {
	m.naming = nameState{dir: dir, options: imageNames(*m.src, dir, time.Now(), m.disksOf)}
	m.state = stName
}

func (m *Model) handleNameKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := &m.naming
	if n.editing {
		switch k.Type {
		case tea.KeyEsc:
			n.editing = false
		case tea.KeyEnter:
			if name := strings.TrimSpace(n.input); name != "" {
				m.chooseName(name)
			}
		case tea.KeyBackspace:
			if r := []rune(n.input); len(r) > 0 {
				n.input = string(r[:len(r)-1])
			}
		case tea.KeyRunes, tea.KeySpace:
			for _, r := range k.Runes {
				if r != '/' && unicode.IsPrint(r) && len([]rune(n.input)) < 120 {
					n.input += string(r)
				}
			}
		}
		return m, nil
	}
	rows := len(n.options) + 1
	switch k.String() {
	case "up", "k":
		if n.cur > 0 {
			n.cur--
		}
	case "down", "j":
		if n.cur < rows-1 {
			n.cur++
		}
	case "esc":
		m.state = stBrowse
	case "enter":
		if n.cur < len(n.options) {
			m.chooseName(n.options[n.cur])
		} else {
			n.editing = true
		}
	}
	return m, nil
}

// chooseName fixes the image name, then asks about compression when zstd exists.
func (m *Model) chooseName(name string) {
	name = strings.TrimSuffix(name, ".zst")
	if !strings.HasSuffix(strings.ToLower(name), ".img") {
		name += ".img"
	}
	m.naming.chosen = filepath.Join(m.naming.dir, name)
	m.naming.editing = false
	if m.hasZstd() {
		m.state = stCompress
		return
	}
	m.status = sYellow.Render(tr("zstd not installed: the image will not be compressed.",
		"zstd n'est pas installé : l'image ne sera pas compressée."))
	m.useImage(m.naming.chosen)
}

func (m *Model) handleCompressKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "y", "Y", "o", "O":
		m.useImage(m.naming.chosen + ".zst")
	case "n", "N":
		m.useImage(m.naming.chosen)
	case "esc":
		m.state = stName
	}
	return m, nil
}

// useImage makes the image file the destination and opens the confirmation.
func (m *Model) useImage(path string) {
	img := disk.NewImage(path, m.src.Size)
	m.dst = &img
	m.openConfirm()
}

func (m *Model) renderName(w, h int) string {
	n := m.naming
	lines := []string{
		sTitle.Render(tr("📄 IMAGE NAME", "📄 NOM DE L'IMAGE")),
		"",
		sDim.Render(tr("Folder: ", "Dossier : ")) + n.dir,
		"",
	}
	for i, o := range n.options {
		lines = append(lines, choiceRow(i == n.cur && !n.editing, o))
	}
	custom := tr("Custom name…", "Nom personnalisé…")
	if n.editing || n.input != "" {
		custom = tr("Custom name: ", "Nom personnalisé : ") + sCursor.Render(n.input+"█")
	}
	lines = append(lines, choiceRow(n.cur == len(n.options), custom))
	if n.editing {
		lines = append(lines, "", sDim.Render(tr("Type the name, then Enter (.img is added if missing).",
			"Tapez le nom, puis Entrée (.img est ajouté s'il manque).")))
	}
	return modal(lines, w, h, cAccent)
}

func (m *Model) renderCompress(w, h int) string {
	base := filepath.Base(m.naming.chosen)
	lines := []string{
		sTitle.Render(tr("📄 COMPRESS THE IMAGE?", "📄 COMPRESSER L'IMAGE ?")),
		"",
		tr("Compressed with zstd: ", "Compressée avec zstd : ") + sBold.Render(base+".zst"),
		sDim.Render(tr("  smaller file (empty space takes almost nothing), a little more CPU",
			"  fichier plus petit (l'espace vide ne prend presque rien), un peu plus de calcul")),
		tr("Not compressed: ", "Non compressée : ") + sBold.Render(base),
		sDim.Render(tr("  same size as the disk (", "  même taille que le disque (") + humanBytes(m.src.Size) + ")"),
		"",
		sKey.Render(tr("[Y]", "[O]")) + tr(" compress    ", " compresser    ") + sKey.Render("[N]") + tr(" do not compress", " ne pas compresser"),
	}
	return modal(lines, w, h, cAccent)
}

func choiceRow(selected bool, text string) string {
	if selected {
		return sCursor.Render("▸ ") + sCursor.Render(text)
	}
	return "  " + text
}
