package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
)

func formatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatTrackDuration(d time.Duration) string {
	if d <= 0 {
		return "--:--"
	}
	total := int64(d / time.Second)
	if total >= 3600 {
		return formatClock(d)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

func stateBadgeText(state audio.State) string {
	switch state {
	case audio.StatePlaying:
		return " PLAY "
	case audio.StatePaused:
		return " PAUSA "
	default:
		return " STOP "
	}
}

func stateBadgeStyle(state audio.State) lipgloss.Style {
	switch state {
	case audio.StatePlaying:
		return styleStatePlaying
	case audio.StatePaused:
		return styleStatePaused
	default:
		return styleStateStopped
	}
}

func controlButtons(snap audio.Snapshot) string {
	s, _ := controlButtonsWithSpans(snap)
	return s
}

func controlButtonsWithSpans(snap audio.Snapshot) (string, []controlSpan) {
	prevLabel, playLabel, nextLabel := "[<<]", "[>]", "[>>]"
	if snap.State == audio.StatePlaying {
		playLabel = "[||]"
	}
	prevW := ansi.StringWidth(prevLabel)
	playW := ansi.StringWidth(playLabel)
	nextW := ansi.StringWidth(nextLabel)
	playX := prevW + 1
	nextX := playX + playW + 1
	playStyle := styleTransportPlay
	if snap.State == audio.StatePlaying {
		playStyle = styleTransportPlayLive
	}
	s := styleButton.Render(prevLabel) + " " + playStyle.Render(playLabel) + " " + styleButton.Render(nextLabel)
	spans := []controlSpan{
		{kind: hitPrev, start: 0, width: prevW},
		{kind: hitPlayPause, start: playX, width: playW},
		{kind: hitNext, start: nextX, width: nextW},
	}
	return s, spans
}

func (m *Model) renderTransport(l layout) []string {
	w, t := l.width, l.transportH
	if w <= 0 || t <= 0 {
		return nil
	}
	border := styleTransportBorder
	avail := maxInt(0, w-4)
	content := make([]string, 0, maxInt(0, t-2))
	const originX = 2
	switch {
	case t >= 6:
		// Una fila en blanco separa los botones de reproducción de los
		// controles de la fila superior: al estrechar la ventana ambos
		// grupos se solapan en horizontal y sin este aire parecían pegados.
		content = append(content,
			m.nowPlayingRow(avail, originX, l.transportY+1),
			"",
			m.transportButtonsRow(avail, originX, l.transportY+3),
			m.progressRow(avail, m.snap, originX, l.transportY+4),
		)
	case t >= 4:
		content = append(content,
			m.controlsRow(avail, true, originX, l.transportY+1),
			m.progressRow(avail, m.snap, originX, l.transportY+2),
		)
	case t == 3:
		content = append(content, m.compactRow(avail, m.snap, originX, l.transportY+1))
	}

	title := "TAKT"
	if !l.header.empty() {
		title = "REPRODUCTOR"
	}
	lines := make([]string, 0, t)
	lines = append(lines, fitWidth(boxTopLine(w, title, border, styleBrand), w))
	innerRows := maxInt(0, t-2)
	for i := 0; i < innerRows; i++ {
		row := ""
		if i < len(content) {
			row = content[i]
		}
		row = fitWidth(row, avail)
		line := border.Render("│") + " " + row + " " + border.Render("│")
		lines = append(lines, fitWidth(line, w))
	}
	if t >= 2 {
		lines = append(lines, fitWidth(boxBottomLine(w, border), w))
	}
	for len(lines) < t {
		lines = append(lines, strings.Repeat(" ", w))
	}
	if len(lines) > t {
		lines = lines[:t]
	}
	return lines
}

func paddedButtonLabel(text string, width int) string {
	if width < len(text)+4 {
		width = len(text) + 4
	}
	pad := width - len(text)
	left := pad / 2
	right := pad - left
	return strings.Repeat(" ", left) + text + strings.Repeat(" ", right)
}

// transportButtonsWithSpans devuelve los botones grandes y centrados de la
// fila de transporte principal, con sus zonas clicables.
func transportButtonsWithSpans(snap audio.Snapshot) (string, []controlSpan) {
	const btnW = 14
	playText := "Reproducir"
	if snap.State == audio.StatePlaying {
		playText = "Pausa"
	}
	prevLabel := paddedButtonLabel("Anterior", btnW)
	playLabel := paddedButtonLabel(playText, btnW)
	nextLabel := paddedButtonLabel("Siguiente", btnW)
	prevW := ansi.StringWidth(prevLabel)
	playW := ansi.StringWidth(playLabel)
	nextW := ansi.StringWidth(nextLabel)
	const gap = 2
	playX := prevW + gap
	nextX := playX + playW + gap
	playStyle := styleTransportPlay
	if snap.State == audio.StatePlaying {
		playStyle = styleTransportPlayLive
	}
	s := styleButton.Render(prevLabel) + strings.Repeat(" ", gap) +
		playStyle.Render(playLabel) + strings.Repeat(" ", gap) +
		styleButton.Render(nextLabel)
	spans := []controlSpan{
		{kind: hitPrev, start: 0, width: prevW},
		{kind: hitPlayPause, start: playX, width: playW},
		{kind: hitNext, start: nextX, width: nextW},
	}
	return s, spans
}

// nowPlayingRow muestra el estado y la pista actual a la izquierda y los
// botones de cola/aleatorio a la derecha.
func (m *Model) nowPlayingRow(avail int, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	snap := m.snap
	queueLabel := paddedButtonLabel("Cola", 10)
	queueStyled := styleButton.Render(queueLabel)
	if m.queueOpen {
		queueStyled = styleButtonActive.Render(queueLabel)
	}
	shuffleState := "OFF"
	shuffleStyle := styleButton
	if snap.Shuffle {
		shuffleState = "ON"
		shuffleStyle = styleShuffleOn
	}
	shuffleLabel := paddedButtonLabel("Aleatorio: "+shuffleState, 18)
	shuffleStyled := shuffleStyle.Render(shuffleLabel)
	repeatState := "OFF"
	repeatStyle := styleButton
	if snap.RepeatOne {
		repeatState = "ON"
		repeatStyle = styleShuffleOn
	}
	repeatLabel := paddedButtonLabel("Bucle: "+repeatState, 13)
	repeatStyled := repeatStyle.Render(repeatLabel)
	settingsLabel := paddedButtonLabel("Ajustes", 10)
	settingsStyled := styleButton.Render(settingsLabel)
	if m.settingsOpen {
		settingsStyled = styleButtonActive.Render(settingsLabel)
	}
	favLabel := paddedButtonLabel("★", 5)
	downLabel := paddedButtonLabel("↓", 5)
	reloadLabel := paddedButtonLabel("↻", 5)
	favStyled := styleButton.Render(favLabel)
	downStyled := styleButton.Render(downLabel)
	reloadStyled := styleButton.Render(reloadLabel)
	if m.downloading {
		downStyled = styleButtonActive.Render(downLabel)
	}
	if m.reloading {
		reloadStyled = styleButtonActive.Render(reloadLabel)
	}
	queueW := ansi.StringWidth(queueLabel)
	shuffleW := ansi.StringWidth(shuffleLabel)
	repeatW := ansi.StringWidth(repeatLabel)
	favW := ansi.StringWidth(favLabel)
	downW := ansi.StringWidth(downLabel)
	reloadW := ansi.StringWidth(reloadLabel)
	settingsW := ansi.StringWidth(settingsLabel)
	const gap = 2
	const actionGap = 1
	right := queueStyled + strings.Repeat(" ", gap) + shuffleStyled +
		strings.Repeat(" ", gap) + repeatStyled + strings.Repeat(" ", gap) +
		favStyled + strings.Repeat(" ", actionGap) +
		downStyled + strings.Repeat(" ", actionGap) + reloadStyled +
		strings.Repeat(" ", gap) + settingsStyled
	rightW := queueW + gap + shuffleW + gap + repeatW + gap + favW + actionGap + downW + actionGap + reloadW + gap + settingsW

	stateStyled := stateBadgeStyle(snap.State).Render(stateBadgeText(snap.State))
	stateW := ansi.StringWidth(stateStyled)
	titlePlain := "Sin pista"
	var titleStyle lipgloss.Style = styleDim
	switch {
	case m.status != "":
		titlePlain = m.status
		titleStyle = styleInfo
		if m.statusErr {
			titlePlain = "! " + titlePlain
			titleStyle = styleError
		}
	case snap.HasTrack:
		titlePlain = trackTitle(snap.Track)
		titleStyle = styleNowTitle
	}
	left := stateStyled
	leftAvail := avail - rightW - 1
	if leftAvail > stateW+1 {
		left += " " + titleStyle.Render(clipText(titlePlain, leftAvail-stateW-1))
	}

	if rightW <= avail {
		rightStart := avail - rightW
		x := rightStart
		m.addHit(hitQueueButton, ox+x, oy, queueW, 1, 0)
		x += queueW + gap
		m.addHit(hitShuffleButton, ox+x, oy, shuffleW, 1, 0)
		x += shuffleW + gap
		m.addHit(hitRepeatButton, ox+x, oy, repeatW, 1, 0)
		x += repeatW + gap
		m.addHit(hitFavoriteButton, ox+x, oy, favW, 1, 0)
		x += favW + actionGap
		m.addHit(hitDownloadButton, ox+x, oy, downW, 1, 0)
		x += downW + actionGap
		m.addHit(hitReloadButton, ox+x, oy, reloadW, 1, 0)
		x += reloadW + gap
		m.addHit(hitSettingsButton, ox+x, oy, settingsW, 1, 0)
		gapW := avail - ansi.StringWidth(left) - rightW
		if gapW < 1 {
			gapW = 1
		}
		return fitWidth(left+strings.Repeat(" ", gapW)+right, avail)
	}
	return fitWidth(left+" "+right, avail)
}

func (m *Model) transportButtonsRow(avail int, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	row, spans := transportButtonsWithSpans(m.snap)
	total := ansi.StringWidth(row)
	if total > avail {
		row, spans = controlButtonsWithSpans(m.snap)
		total = ansi.StringWidth(row)
	}
	start := maxInt(0, (avail-total)/2)
	m.registerControlSpans(spans, ox+start, oy, avail-start)
	return fitWidth(strings.Repeat(" ", start)+row, avail)
}

func (m *Model) controlsRow(avail int, inlineStatus bool, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	snap := m.snap
	controls, spans := controlButtonsWithSpans(snap)
	m.registerControlSpans(spans, ox, oy, avail)
	stateStyled := stateBadgeStyle(snap.State).Render(stateBadgeText(snap.State))
	stateW := ansi.StringWidth(stateStyled)

	queueLabel := "[ Cola ]"
	queueStyled := styleButton.Render(queueLabel)
	if m.queueOpen {
		queueStyled = styleButtonActive.Render(queueLabel)
	}
	shuffleState := "OFF"
	shuffleStyle := styleButton
	if snap.Shuffle {
		shuffleState = "ON"
		shuffleStyle = styleShuffleOn
	}
	shuffleLabel := "[ Aleatorio: " + shuffleState + " ]"
	shuffleStyled := shuffleStyle.Render(shuffleLabel)
	settingsLabel := "[ Ajustes ]"
	settingsStyled := styleButton.Render(settingsLabel)
	if m.settingsOpen {
		settingsStyled = styleButtonActive.Render(settingsLabel)
	}
	queueW := ansi.StringWidth(queueLabel)
	shuffleW := ansi.StringWidth(shuffleLabel)
	settingsW := ansi.StringWidth(settingsLabel)
	right := queueStyled + " " + shuffleStyled + " " + settingsStyled
	rightW := queueW + 1 + shuffleW + 1 + settingsW

	flexPlain := "Sin pista"
	var flexStyle lipgloss.Style = styleDim
	if snap.HasTrack {
		flexPlain = trackTitle(snap.Track)
		flexStyle = styleNowTitle
	}
	if inlineStatus && m.status != "" {
		flexPlain = m.status
		flexStyle = styleInfo
		if m.statusErr {
			flexPlain = "! " + flexPlain
			flexStyle = styleError
		}
	}

	controlsW := ansi.StringWidth(controls)
	rem := avail - rightW - 1
	if rem <= controlsW+1 {
		rowStart := controlsW + 1
		if rowStart+queueW <= avail {
			m.addHit(hitQueueButton, ox+rowStart, oy, queueW, 1, 0)
		}
		if rowStart+queueW+1+shuffleW <= avail {
			m.addHit(hitShuffleButton, ox+rowStart+queueW+1, oy, shuffleW, 1, 0)
		}
		if rowStart+queueW+1+shuffleW+1+settingsW <= avail {
			m.addHit(hitSettingsButton, ox+rowStart+queueW+1+shuffleW+1, oy, settingsW, 1, 0)
		}
		return fitWidth(controls+" "+right, avail)
	}
	rightStart := avail - rightW
	m.addHit(hitQueueButton, ox+rightStart, oy, queueW, 1, 0)
	m.addHit(hitShuffleButton, ox+rightStart+queueW+1, oy, shuffleW, 1, 0)
	m.addHit(hitSettingsButton, ox+rightStart+queueW+1+shuffleW+1, oy, settingsW, 1, 0)

	left := controls
	textAvail := rem - controlsW - 1
	if textAvail >= stateW+1+8 {
		left += " " + stateStyled
		textAvail -= stateW + 1
	}
	if textAvail > 0 {
		left += " " + flexStyle.Render(clipText(flexPlain, textAvail))
	}
	gap := avail - ansi.StringWidth(left) - rightW
	if gap < 1 {
		gap = 1
	}
	return fitWidth(left+strings.Repeat(" ", gap)+right, avail)
}

func progressInfo(snap audio.Snapshot) (ratio float64, pct, timeStr string) {
	pos, dur := snap.Position, snap.Duration
	if pos < 0 {
		pos = 0
	}
	if dur < 0 {
		dur = 0
	}
	if dur > 0 {
		ratio = float64(pos) / float64(dur)
	}
	if math.IsNaN(ratio) || ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	pct = fmt.Sprintf("%3d%%", int(math.Round(ratio*100)))
	timeStr = formatClock(pos) + "/" + formatClock(dur)
	return ratio, pct, timeStr
}

func (m *Model) progressRow(avail int, snap audio.Snapshot, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	ratio, pct, timeStr := progressInfo(snap)
	volStr := fmt.Sprintf("Vol %d%%", int(math.Round(m.volume*100)))
	rmsLabel := "RMS "
	rmsLabelW := ansi.StringWidth(rmsLabel)
	pctW := ansi.StringWidth(pct)
	timeW := ansi.StringWidth(timeStr)

	fixed := rmsLabelW + 2 + 1 + pctW + 2 + timeW
	flex := avail - fixed
	if flex < 12 {
		return m.progressCompact(avail, ratio, pct, timeStr, ox, oy)
	}

	barsN := len(snap.Bars)
	if barsN <= 0 {
		barsN = audio.DefaultBars
	}
	if barsN > 24 {
		barsN = 24
	}
	rmsN := barsN
	progW := 20

	shrink := func(target *int, minV, amount int) int {
		if amount <= 0 {
			return 0
		}
		cut := minInt(amount, maxInt(0, *target-minV))
		*target -= cut
		return amount - cut
	}
	over := rmsN + progW - flex
	if over > 0 {
		over = shrink(&progW, 8, over)
		over = shrink(&rmsN, 6, over)
		over = shrink(&progW, 3, over)
		over = shrink(&rmsN, 3, over)
	}

	volExtra := 2 + ansi.StringWidth(volStr)
	includeVol := flex-(rmsN+progW) >= volExtra
	spare := flex - rmsN - progW
	if includeVol {
		spare -= volExtra
	}
	if spare > 0 && progW < 32 {
		add := minInt(spare, 32-progW)
		progW += add
	}

	var b strings.Builder
	b.WriteString(styleDim.Render(rmsLabel))
	b.WriteString(renderRMSBars(snap.Bars, rmsN))
	b.WriteString("  ")
	b.WriteString(renderProgressBar(ratio, progW, snap.State))
	b.WriteString(" ")
	b.WriteString(stylePercent.Render(pct))
	b.WriteString("  ")
	b.WriteString(styleDim.Render(timeStr))
	if includeVol {
		b.WriteString("  ")
		b.WriteString(styleDim.Render(volStr))
	}
	m.addHit(hitProgress, ox+rmsLabelW+rmsN+2, oy, progW, 1, 0)
	return fitWidth(b.String(), avail)
}

func (m *Model) progressCompact(avail int, ratio float64, pct, timeStr string, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	pctStyled := stylePercent.Render(pct)
	maxBar := avail - 1 - ansi.StringWidth(pct)
	if maxBar < 1 {
		return fitWidth(pctStyled, avail)
	}
	barW := minInt(12, maxBar)
	m.addHit(hitProgress, ox, oy, barW, 1, 0)
	var b strings.Builder
	b.WriteString(renderProgressBar(ratio, barW, m.snap.State))
	b.WriteString(" ")
	b.WriteString(pctStyled)
	timePart := "  " + styleDim.Render(timeStr)
	if ansi.StringWidth(b.String())+ansi.StringWidth(timePart) <= avail {
		b.WriteString(timePart)
	}
	return fitWidth(b.String(), avail)
}

func (m *Model) compactRow(avail int, snap audio.Snapshot, ox, oy int) string {
	if avail <= 0 {
		return ""
	}
	controls, spans := controlButtonsWithSpans(snap)
	m.registerControlSpans(spans, ox, oy, avail)
	controlsW := ansi.StringWidth(controls)
	ratio, pct, _ := progressInfo(snap)
	pctW := ansi.StringWidth(pct)

	progW := 10
	rightW := progW + 1 + pctW
	if controlsW+1+rightW+1+4 > avail {
		progW = maxInt(3, avail-controlsW-pctW-4)
		rightW = progW + 1 + pctW
	}
	right := renderProgressBar(ratio, progW, snap.State) + " " + stylePercent.Render(pct)
	if rightW <= avail && progW > 0 {
		m.addHit(hitProgress, ox+avail-rightW, oy, progW, 1, 0)
	}

	flexPlain := "Sin pista"
	var flexStyle lipgloss.Style = styleDim
	if snap.HasTrack {
		flexPlain = trackTitle(snap.Track)
		flexStyle = styleNowTitle
	}
	if m.status != "" {
		flexPlain = m.status
		flexStyle = styleInfo
		if m.statusErr {
			flexPlain = "! " + flexPlain
			flexStyle = styleError
		}
	}

	room := avail - controlsW - rightW - 2
	if room < 1 {
		return fitWidth(controls+" "+right, avail)
	}
	left := controls + " " + flexStyle.Render(clipText(flexPlain, room))
	gap := avail - ansi.StringWidth(left) - rightW
	if gap < 1 {
		gap = 1
	}
	return fitWidth(left+strings.Repeat(" ", gap)+right, avail)
}

func renderProgressBar(ratio float64, width int, state audio.State) string {
	if width <= 0 {
		return ""
	}
	if math.IsNaN(ratio) || ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	filled = clampInt(filled, 0, width)
	fillStyle := styleProgressPlaying
	switch state {
	case audio.StatePaused:
		fillStyle = styleProgressPaused
	case audio.StateStopped:
		fillStyle = styleProgressStopped
	}
	var b strings.Builder
	if filled > 0 {
		b.WriteString(fillStyle.Render(strings.Repeat("█", filled)))
	}
	if width-filled > 0 {
		b.WriteString(styleProgressEmpty.Render(strings.Repeat("░", width-filled)))
	}
	return b.String()
}

var rmsGlyphs = []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func renderRMSBars(bars []float64, count int) string {
	if count <= 0 {
		return ""
	}
	if count > 40 {
		count = 40
	}
	var b strings.Builder
	n := len(bars)
	for i := 0; i < count; i++ {
		v := 0.0
		if n > 0 {
			start := i * n / count
			end := (i + 1) * n / count
			if end <= start {
				end = start + 1
			}
			if end > n {
				end = n
			}
			for j := start; j < end; j++ {
				if bars[j] > v {
					v = bars[j]
				}
			}
		}
		level := math.Sqrt(v) * 2.0
		level = clamp01(level)
		idx := int(math.Round(level * 8))
		if v > 0 && idx == 0 {
			idx = 1
		}
		idx = clampInt(idx, 0, len(rmsGlyphs)-1)
		if idx == 0 {
			b.WriteByte(' ')
			continue
		}
		st := styleBarLow
		switch {
		case level >= 0.72:
			st = styleBarHigh
		case level >= 0.4:
			st = styleBarMid
		}
		b.WriteString(st.Render(string(rmsGlyphs[idx])))
	}
	return b.String()
}
