package dd

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"ddeck/internal/disk"
	"ddeck/internal/i18n"
	"ddeck/internal/version"
)

// ImageInfo describes a backup, written next to the image as a text file.
type ImageInfo struct {
	Src        disk.Disk
	Plan       Plan
	Started    time.Time
	Ended      time.Time
	SHA256     string // of the disk data (before compression)
	ReadErrors int
	Complete   bool
	Err        string
}

// InfoPath is the info file of an image: the image name plus ".txt".
func InfoPath(image string) string { return image + ".txt" }

// Markers written in the status line; ReadInfoSummary looks for them.
const (
	statusComplete   = "COMPLETE"
	statusIncomplete = "INCOMPLETE"
)

// WriteImageInfo writes the info file, in the active language.
func WriteImageInfo(path string, in ImageInfo) error {
	t := i18n.S
	src := in.Src
	status := statusComplete + t("", " (complète)")
	if !in.Complete {
		status = statusIncomplete + t(" — do not restore this image", " (incomplète) — ne pas restaurer cette image")
	}
	compression := t("none", "aucune")
	if in.Plan.Compressed {
		compression = "zstd"
	}
	var b strings.Builder
	line := func(k, v string) {
		if k != "" {
			k += ":"
		}
		fmt.Fprintf(&b, "%-22s %s\n", k, v)
	}

	b.WriteString(t("ddeck disk image\n", "Image disque ddeck\n"))
	b.WriteString(strings.Repeat("=", 60) + "\n")
	line(t("Status", "État"), status)
	line(t("Date", "Date"), in.Started.Format("2006-01-02 15:04:05"))
	line(t("Model", "Modèle"), orDash(src.Model))
	line(t("Size", "Taille"), fmt.Sprintf("%d %s (%s)", src.Size, t("bytes", "octets"), humanSize(src.Size)))
	line(t("Image file", "Fichier image"), in.Plan.Image)
	b.WriteString("\n")
	line(t("Source disk", "Disque source"), src.Path)
	line(t("Serial number", "Numéro de série"), orDash(src.Serial))
	line(t("Type", "Type"), src.Kind().String())
	line(t("Sectors (log/phys)", "Secteurs (log/phys)"), fmt.Sprintf("%d / %d", src.LogSec, src.PhySec))
	line(t("Partition table", "Table de partitions"), orDash(src.PTType))
	line(t("Duration", "Durée"), in.Ended.Sub(in.Started).Round(time.Second).String())
	line(t("Compression", "Compression"), compression)
	line(t("Read errors", "Erreurs de lecture"), fmt.Sprintf("%d", in.ReadErrors))
	if in.ReadErrors > 0 {
		line("", t("unreadable blocks were filled with zeros", "les blocs illisibles ont été remplis de zéros"))
	}
	line("SHA-256", orDash(in.SHA256))
	if in.Plan.Compressed {
		line("", t("(of the uncompressed disk data)", "(des données du disque, avant compression)"))
	}
	line(t("Command", "Commande"), in.Plan.Command())
	line("ddeck", version.Version)
	if in.Err != "" {
		line(t("Error", "Erreur"), in.Err)
	}

	b.WriteString("\n" + t("Partitions (lsblk)", "Partitions (lsblk)") + "\n")
	b.WriteString(strings.Repeat("-", 60) + "\n")
	b.WriteString(lsblkText(src.Path))
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func lsblkText(dev string) string {
	cols := "NAME,SIZE,TYPE,FSTYPE,LABEL,UUID,PARTTYPENAME,MOUNTPOINT"
	out, err := exec.Command("lsblk", "-o", cols, dev).Output()
	if err != nil { // older lsblk: no PARTTYPENAME
		out, err = exec.Command("lsblk", "-o", "NAME,SIZE,TYPE,FSTYPE,LABEL,UUID,MOUNTPOINT", dev).Output()
	}
	if err != nil {
		return "—\n"
	}
	return string(out)
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func humanSize(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

// InfoSummary is what the restore dialog shows from an info file.
type InfoSummary struct {
	Lines      []string // status, date, model, size (as written)
	Incomplete bool
}

// ReadInfoSummary reads the first lines of an image's info file, if any.
func ReadInfoSummary(image string) (InfoSummary, bool) {
	f, err := os.Open(InfoPath(image))
	if err != nil {
		return InfoSummary{}, false
	}
	defer f.Close()
	var s InfoSummary
	sc := bufio.NewScanner(f)
	for i := 0; sc.Scan() && i < 7; i++ {
		l := strings.TrimSpace(sc.Text())
		if i < 2 || l == "" { // title and underline
			continue
		}
		s.Lines = append(s.Lines, l)
		if strings.Contains(l, statusIncomplete) {
			s.Incomplete = true
		}
	}
	return s, true
}
