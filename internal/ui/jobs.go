package ui

import (
	"fmt"

	"ddeck/internal/dd"
)

const jobLines = 4 // 3 info lines + 1 blank line

func (m *Model) renderJobs(w, h int) string {
	active := m.state == stJobs
	ts := sTitleOff
	if active {
		ts = sTitle
	}
	title := "COPIES"
	if n := m.running(); n > 0 {
		title += fmt.Sprintf(tr("  (%d running)", "  (%d en cours)"), n)
	}
	lines := []string{ts.Render(title), ""}
	iw, ih := w-4, h-2-len(lines)

	if len(m.jobs) == 0 {
		lines = append(lines, sDim.Render(tr("No copies yet. Pick a source, then a destination, to start dd.", "Aucune copie. Choisissez une source puis une destination pour lancer dd.")))
		return panel(lines, w, h, active)
	}

	per := (ih + 1) / jobLines // the last blank line may be cut off
	if per < 1 {
		per = 1
	}
	// Without focus, follow the most recent copy; with focus, the selected one.
	focus := len(m.jobs) - 1
	if active {
		focus = m.jobCur
	}
	start := 0
	if focus >= per {
		start = focus - per + 1
	}
	if start > 0 {
		lines[1] = sDim.Render(fmt.Sprintf(tr("  ▲ %d more copy(ies) above", "  ▲ %d copie(s) au-dessus"), start))
	}
	end := start + per
	if end > len(m.jobs) {
		end = len(m.jobs)
	}
	for i := start; i < end; i++ {
		lines = append(lines, m.renderJob(m.jobs[i], active && i == m.jobCur, iw)...)
	}
	if end < len(m.jobs) {
		lines = append(lines, sDim.Render(fmt.Sprintf(tr("  ▼ %d more copy(ies) below", "  ▼ %d copie(s) en dessous"), len(m.jobs)-end)))
	}
	return panel(lines, w, h, active)
}

func (m *Model) renderJob(j *dd.Job, selected bool, w int) []string {
	gutter := "  "
	if selected {
		gutter = sCursor.Render("▌ ")
	}

	status := jobStatus(j)

	idStyle := sBold
	if selected {
		idStyle = sCursor
	}
	head := idStyle.Render(fmt.Sprintf("#%d", j.ID)) + "  " +
		sBold.Render(endName(j.Src)) + sDim.Render(" ("+endDetail(j.Src)+")") +
		"  →  " +
		sBold.Render(endName(j.Dst)) + sDim.Render(" ("+endDetail(j.Dst)+")")
	line1 := gutter + spread(head, status, w-2)

	bar := m.bar
	bar.Width = w - 6
	if bar.Width < 10 {
		bar.Width = 10
	}
	line2 := gutter + "  " + bar.ViewAs(j.Percent())

	var line3 string
	switch {
	case j.Status == dd.Failed:
		line3 = sRed.Render(j.Err)
	case j.VerifyState == dd.VerifyFailed && !j.Running():
		line3 = sOrange.Render(tr("Verification: ", "Vérification : ") + j.VerifyErr)
	default:
		eta := "—"
		switch {
		case j.Status == dd.Done:
			eta = "00:00"
		case j.ETA() > 0:
			eta = fmtDur(j.ETA())
		}
		speed := j.Speed
		if j.Status != dd.Running && j.Elapsed() > 0 {
			speed = float64(j.Bytes) / j.Elapsed().Seconds() // final average speed
		}
		line3 = fmt.Sprintf("%s / %s    %s    %s %s    %s %s    %s",
			sBold.Render(humanBytes(j.Bytes)), humanBytes(j.Total),
			sBold.Render(humanSpeed(speed)),
			sDim.Render("ETA"), sBold.Render(eta),
			sDim.Render(tr("elapsed", "écoulé")), fmtDur(j.Elapsed()),
			sDim.Render(j.Plan.Desc))
		if j.Verify && j.Running() && j.Phase == dd.PhaseCopy {
			line3 += "    " + sCyan.Render(tr("+verify", "+vérif"))
		}
		if j.ReadErrors > 0 {
			line3 += "    " + sOrange.Render(fmt.Sprintf(tr("%d read errors: blocks filled with zeros", "%d erreurs de lecture : blocs remplis de zéros"), j.ReadErrors))
		}
	}
	line3 = gutter + "  " + line3
	return []string{line1, line2, line3, ""}
}

// jobStatus is the colored state shown at the right of a job.
func jobStatus(j *dd.Job) string {
	switch j.Status {
	case dd.Running:
		switch {
		case j.Verifying():
			return sCyan.Render(tr("● Verifying…", "● Vérification…"))
		case j.Syncing():
			return sCyan.Render(tr("● Syncing…", "● Synchronisation…"))
		}
		return sCyan.Render(tr("● Running", "● En cours"))
	case dd.Failed:
		return sRed.Render(tr("✖ Error", "✖ Erreur"))
	case dd.Canceled:
		return sYellow.Render(tr("■ Canceled", "■ Annulée"))
	}
	switch j.VerifyState {
	case dd.VerifyOK:
		return sGreen.Render(tr("✔ Verified", "✔ Vérifiée"))
	case dd.VerifyMismatch:
		s := tr("✖ Differs at ", "✖ Différence à ") + humanBytes(j.VerifyAt)
		if j.ReadErrors > 0 {
			s += tr(" (read errors)", " (erreurs de lecture)")
		}
		return sRed.Render(s)
	case dd.VerifyFailed:
		return sOrange.Render(tr("⚠ Done, not verified", "⚠ Terminée, non vérifiée"))
	case dd.VerifyCanceled:
		return sYellow.Render(tr("✔ Done, verification canceled", "✔ Terminée, vérif. annulée"))
	}
	if j.ReadErrors > 0 {
		return sOrange.Render(fmt.Sprintf(tr("⚠ Done, %d read errors", "⚠ Terminée, %d erreurs de lecture"), j.ReadErrors))
	}
	return sGreen.Render(tr("✔ Done", "✔ Terminée"))
}
