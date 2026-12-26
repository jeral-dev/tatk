package ui

import (
	"strconv"
	"strings"
)

func (m *Model) renderMinimal(l layout) string {
	w, h := l.width, l.height
	if w <= 0 || h <= 0 {
		return ""
	}
	blank := strings.Repeat(" ", w)
	lines := make([]string, h)
	for i := range lines {
		lines[i] = blank
	}
	put := func(row int, s string) {
		if row < 0 || row >= h {
			return
		}
		lines[row] = fitWidth(s, w)
	}
	if m.settingsOpen {
		m.renderMinimalSettings(put, w, h)
		return strings.Join(lines, "\n")
	}
	if m.queueOpen {
		m.renderMinimalQueue(put, w, h)
		return strings.Join(lines, "\n")
	}

	snap := m.snap
	title := "Sin pista"
	if snap.HasTrack {
		title = trackTitle(snap.Track)
	}
	l0 := styleBrand.Render("TAKT") + " " +
		stateBadgeStyle(snap.State).Render(stateBadgeText(snap.State)) + " " +
		styleText.Render(title)
	put(0, l0)

	if h >= 2 {
		if m.status != "" {
			text := m.status
			st := styleInfo
			if m.statusErr {
				text = "! " + text
				st = styleError
			}
			put(1, st.Render(clipText(text, w)))
		} else {
			ratio, pct, timeStr := progressInfo(snap)
			pctW := len(pct)
			barW := w - pctW - 1
			switch {
			case barW < 3:
				put(1, stylePercent.Render(pct))
			case barW-(len(timeStr)+2) >= 3:
				barW -= len(timeStr) + 2
				put(1, renderProgressBar(ratio, barW, snap.State)+" "+
					stylePercent.Render(pct)+"  "+styleDim.Render(timeStr))
			default:
				put(1, renderProgressBar(ratio, barW, snap.State)+" "+stylePercent.Render(pct))
			}
		}
	}

	if h >= 3 {
		put(2, m.minimalThirdLine())
	}
	if h >= 4 {
		put(3, styleHint.Render(clipText(
			"Tab:panel /:buscar Enter:play Espacio:play/pausa q:cola o:ajustes ratón:clic/rueda ctrl+c:salir", w)))
	}
	m.addHit(hitPlayPause, 0, 0, w, 1, 0)
	return strings.Join(lines, "\n")
}

func (m *Model) minimalThirdLine() string {
	if m.searchActive {
		name := "Albums"
		query := m.albumSearch
		if m.focus == focusSongs {
			name = "Songs"
			query = m.songSearch
		}
		return styleSearchActive.Render(clipTail("/"+name+": "+query+"█", m.width))
	}
	if m.scanErr != nil {
		return styleError.Render(clipText("! "+m.scanErr.Error(), m.width))
	}
	if m.focus == focusAlbums {
		sel := m.selectedAlbum
		if sel == "" {
			sel = "—"
		}
		return styleText.Render("Albums: ") + styleDim.Render(clipText(sel, maxInt(1, m.width-8)))
	}
	songs := m.visibleSongs()
	if len(songs) == 0 {
		return styleDim.Render("Songs: —")
	}
	t := songs[clampInt(m.songCursor, 0, len(songs)-1)]
	return styleText.Render("Songs: ") + styleDim.Render(clipText(trackTitle(t), maxInt(1, m.width-7)))
}

func (m *Model) renderMinimalQueue(put func(int, string), w, h int) {
	queue := m.snap.Queue
	header := "QUEUE"
	if len(queue) > 0 {
		pos := clampInt(m.queueCursor+1, 1, len(queue))
		header = "QUEUE " + strconv.Itoa(pos) + "/" + strconv.Itoa(len(queue))
	}
	if m.snap.Shuffle {
		header += " SHUFFLE"
	}
	put(0, styleTitleFocused.Render(header))
	if h <= 1 {
		return
	}
	if len(queue) == 0 {
		put(1, styleDim.Render("cola vacía"))
		return
	}
	start, end := windowRange(m.queueCursor, len(queue), h-1)
	row := 1
	for i := start; i < end && row < h; i++ {
		t := queue[i]
		marker := "  "
		if i == m.queueCursor {
			marker = "> "
		}
		flag := " "
		if i == m.snap.QueueIndex {
			flag = "♪"
		}
		text := marker + flag + " " + t.Title
		if t.Artist != "" {
			text += " — " + t.Artist
		}
		put(row, renderRowContent(w, rowKind{
			text:     text,
			selected: i == m.queueCursor,
			accent:   i == m.snap.QueueIndex,
		}, true))
		m.addHit(hitQueueRow, 0, row, w, 1, i)
		row++
	}
}
