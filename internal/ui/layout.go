package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
)

const (
	minimalWidth       = 48
	minimalHeight      = 12
	sideBySideMinWidth = 76
	headerHeight       = 2
	minAlbumsWidth     = 22
	maxAlbumsWidth     = 32
	minSongsWidth      = 30
	minSongsShare      = 28
	panelGap           = 1
)

type layoutMode uint8

const (
	layoutFull layoutMode = iota
	layoutMinimal
)

type rect struct {
	x, y, w, h int
}

func (r rect) empty() bool { return r.w <= 0 || r.h <= 0 }

type layout struct {
	mode          layoutMode
	width, height int
	header        rect
	transportY    int
	transportH    int
	albums        rect
	songs         rect
	art           rect
	single        bool
}

func computeLayout(w, h int, focus panelFocus) layout {
	l := layout{width: w, height: h}
	if w <= 0 || h <= 0 {
		return l
	}
	if w < minimalWidth || h < minimalHeight {
		l.mode = layoutMinimal
		return l
	}

	tH := 3
	switch {
	case h >= 24 && w >= 90:
		tH = 6
	case h >= 18 && w >= 64:
		tH = 4
	}
	if tH > h-4 {
		tH = 3
	}
	if tH > h {
		tH = h
	}
	l.transportH = tH
	l.transportY = h - tH

	top := 0
	if w >= sideBySideMinWidth && h >= 22 && h-tH-headerHeight >= 12 {
		l.header = rect{x: 0, y: 0, w: w, h: headerHeight}
		top = headerHeight
	}
	mainH := l.transportY - top
	if mainH <= 0 {
		l.mode = layoutMinimal
		return l
	}

	// Terminal estrecha: un solo panel (el enfocado) a pantalla completa.
	if w < sideBySideMinWidth {
		l.single = true
		r := rect{x: 0, y: top, w: w, h: mainH}
		if focus == focusAlbums {
			l.albums = r
		} else {
			l.songs = r
		}
		return l
	}

	albumsTarget := clampInt(w*27/100, minAlbumsWidth, maxAlbumsWidth)
	songsFloor := maxInt(minSongsWidth, w*minSongsShare/100)
	if albumsTarget > w-songsFloor {
		albumsTarget = maxInt(0, w-songsFloor)
	}

	// PORTADA al extremo izquierdo, dentro de un marco y sin pisar el
	// transporte; a su derecha quedan Albums y Songs con toda la altura y
	// separación uniforme. El interior mantiene proporción 2:1 (half-blocks)
	// y busca ocupar toda la altura disponible para dar más resolución a las
	// imágenes; si el ancho aprieta, reduce filas y columnas de Albums antes
	// de recortar Songs por debajo de su mínimo (28 % del ancho).
	if mainH >= 12 && w >= sideBySideMinWidth {
		maxRows := mainH - 2
		for innerRows := maxRows; innerRows >= 6; innerRows-- {
			innerCols := innerRows * 2
			boxW := innerCols + 2
			boxH := innerRows + 2
			if boxH > mainH {
				continue
			}
			albumsW := minInt(albumsTarget, w-boxW-2*panelGap-songsFloor)
			if albumsW < minAlbumsWidth {
				continue
			}
			songsX := boxW + panelGap + albumsW + panelGap
			songsW := w - songsX
			if songsW < songsFloor {
				continue
			}
			artTop := top + (mainH-boxH)/2
			l.art = rect{x: 0, y: artTop, w: boxW, h: boxH}
			l.albums = rect{x: boxW + panelGap, y: top, w: albumsW, h: mainH}
			l.songs = rect{x: songsX, y: top, w: songsW, h: mainH}
			return l
		}
	}
	l.albums = rect{x: 0, y: top, w: albumsTarget, h: mainH}
	l.songs = rect{x: albumsTarget + panelGap, y: top, w: w - albumsTarget - panelGap, h: mainH}
	return l
}

func (m *Model) View() tea.View {
	if m.menuOpen {
		v := tea.NewView(m.renderMenu())
		v.AltScreen = true
		v.WindowTitle = "Takt"
		v.MouseMode = tea.MouseModeCellMotion
		v.BackgroundColor = colorMenuBg
		return v
	}
	m.ensureArtwork()
	v := tea.NewView(m.renderScreen())
	v.AltScreen = true
	v.WindowTitle = "Takt"
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = nil
	return v
}

func (m *Model) renderScreen() string {
	m.resetHits()
	if m.menuOpen {
		return m.renderMenu()
	}
	l := computeLayout(m.width, m.height, m.focus)
	if l.mode == layoutMinimal {
		return m.renderMinimal(l)
	}
	if l.width <= 0 || l.height <= 0 {
		return ""
	}
	blank := strings.Repeat(" ", l.width)
	screen := make([]string, l.height)
	for i := range screen {
		screen[i] = blank
	}

	if !l.header.empty() {
		if hl := m.renderHeader(l); len(hl) > 0 {
			placeBlock(screen, l.header.x, l.header.y, l.header.w, l.width, hl)
		}
		m.registerPanelHit(hitReloadHeader, l.header)
	}

	if m.settingsOpen {
		settingsRect := rect{x: 0, y: 0, w: l.width, h: l.transportY}
		m.registerPanelHit(hitSettingsPanel, settingsRect)
		lines := m.renderSettingsPanelExtended(l.width, l.transportY)
		placeBlock(screen, 0, 0, l.width, l.width, lines)
	} else if m.queueOpen {
		queueRect := rect{x: 0, y: 0, w: l.width, h: l.transportY}
		m.registerPanelHit(hitQueuePanel, queueRect)
		lines := m.renderQueuePanel(l.width, l.transportY)
		placeBlock(screen, 0, 0, l.width, l.width, lines)
		m.registerRowHits(hitQueueRow, queueRect, false, m.queueCursor, len(m.snap.Queue), 0)
	} else if m.remoteOpen {
		remoteRect := rect{x: 0, y: 0, w: l.width, h: l.transportY}
		m.registerPanelHit(hitRemotePanel, remoteRect)
		lines := m.renderRemotePanel(l.width, l.transportY)
		placeBlock(screen, 0, 0, l.width, l.width, lines)
		if m.remoteFavView {
			if panelListRows(remoteRect.h, true) > 0 && remoteRect.h >= 4 {
				m.addHit(hitFavoritesPlay, remoteRect.x, remoteRect.y+1, remoteRect.w, 1, 0)
			}
			m.registerRowHits(hitRemoteRow, remoteRect, true, m.remoteFavCursor, len(m.favorites), m.remoteTopRows(remoteRect.w, remoteRect.h))
		} else {
			m.registerSearchHit(hitRemoteSearch, remoteRect)
			m.registerRowHits(hitRemoteRow, remoteRect, true, m.remoteCursor, len(m.remoteResults), m.remoteTopRows(remoteRect.w, remoteRect.h))
		}
	} else {
		if !l.albums.empty() {
			m.registerPanelHit(hitAlbumsPanel, l.albums)
			lines := m.renderAlbumsPanel(l.albums.w, l.albums.h)
			placeBlock(screen, l.albums.x, l.albums.y, l.albums.w, l.width, lines)
			m.registerRowHits(hitAlbumRow, l.albums, true, m.albumCursor, len(m.filteredAlbums()), 0)
			m.registerSearchHit(hitAlbumSearch, l.albums)
		}
		if !l.songs.empty() {
			m.registerPanelHit(hitSongsPanel, l.songs)
			lines := m.renderSongsPanel(l.songs.w, l.songs.h)
			placeBlock(screen, l.songs.x, l.songs.y, l.songs.w, l.width, lines)
			m.registerRowHits(hitSongRow, l.songs, true, m.songCursor, len(m.visibleSongs()), 0)
			m.registerSearchHit(hitSongSearch, l.songs)
		}
	}

	if tl := m.renderTransport(l); len(tl) > 0 {
		placeBlock(screen, 0, l.transportY, l.width, l.width, tl)
	}
	if !m.queueOpen && !m.settingsOpen && !m.remoteOpen && !l.art.empty() && len(m.artLines) > 0 {
		placeBlock(screen, l.art.x, l.art.y, l.art.w, l.width, m.artLines)
	}
	return strings.Join(screen, "\n")
}

func placeBlock(screen []string, x, y, w, totalW int, lines []string) {
	if totalW <= 0 || w <= 0 || x >= totalW {
		return
	}
	if x < 0 {
		x = 0
	}
	if x+w > totalW {
		w = totalW - x
	}
	if w <= 0 {
		return
	}
	for i, line := range lines {
		ry := y + i
		if ry < 0 || ry >= len(screen) {
			continue
		}
		base := screen[ry]
		left := ansi.Cut(base, 0, x)
		right := ansi.Cut(base, x+w, totalW)
		screen[ry] = left + fitWidth(line, w) + right
	}
}

// --- Cajas y paneles genéricos ---

func panelStyles(focused bool) (lipgloss.Style, lipgloss.Style) {
	if focused {
		return styleBorderFocused, styleTitleFocused
	}
	return styleBorderBlurred, styleTitleBlurred
}

func boxTopLine(width int, title string, border, titleStyle lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if width == 1 {
		return border.Render("╭")
	}
	if title == "" || width < 6 {
		return border.Render("╭" + strings.Repeat("─", width-2) + "╮")
	}
	plain := clipText(title, width-5)
	tw := ansi.StringWidth(plain)
	fill := width - 5 - tw
	if fill < 0 {
		fill = 0
	}
	return border.Render("╭─ ") + titleStyle.Render(plain) + border.Render(" "+strings.Repeat("─", fill)+"╮")
}

func boxMidLine(width int, content string, border lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if width == 1 {
		return border.Render("│")
	}
	return border.Render("│") + fitWidth(content, width-2) + border.Render("│")
}

func boxBottomLine(width int, border lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if width == 1 {
		return border.Render("╰")
	}
	return border.Render("╰" + strings.Repeat("─", width-2) + "╯")
}

// panelListRows calcula las filas de lista útiles dentro de un panel.
func panelListRows(height int, hasSearch bool) int {
	inner := height - 2
	if inner < 0 {
		return 0
	}
	if hasSearch && inner >= 2 {
		inner--
	}
	return inner
}

type searchBox struct {
	query       string
	active      bool
	placeholder string
	// button, si no está vacío, dibuja una fila-botón pulsable en lugar de la
	// caja de búsqueda (p. ej. Play Favoritos).
	button string
}

type rowKind struct {
	text     string
	selected bool
	accent   bool
	errRow   bool
}

func renderListPanel(width, height int, title string, focused bool, search *searchBox, rows []rowKind, emptyText string) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	border, titleStyle := panelStyles(focused)
	lines := make([]string, 0, height)
	lines = append(lines, fitWidth(boxTopLine(width, title, border, titleStyle), width))
	if height == 1 {
		return lines
	}
	innerH := height - 2
	if innerH < 0 {
		innerH = 0
	}
	listH := innerH
	if search != nil && innerH >= 2 {
		searchContent := renderSearchRow(width, focused, search)
		lines = append(lines, fitWidth(boxMidLine(width, searchContent, border), width))
		listH--
	}
	contentW := maxInt(0, width-2)
	for i := 0; i < listH; i++ {
		var content string
		switch {
		case i < len(rows):
			content = renderRowContent(contentW, rows[i], focused)
		case i == 0 && len(rows) == 0:
			content = styleDim.Render(fitWidth(" "+emptyText, contentW))
		default:
			content = strings.Repeat(" ", contentW)
		}
		lines = append(lines, fitWidth(boxMidLine(width, content, border), width))
	}
	if height >= 2 {
		lines = append(lines, fitWidth(boxBottomLine(width, border), width))
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func renderSearchRow(width int, focused bool, search *searchBox) string {
	innerW := width - 2
	if innerW <= 0 {
		return ""
	}
	if search.button != "" {
		label := paddedButtonLabel(search.button, innerW)
		return fitWidth(styleButtonActive.Render(label), innerW)
	}
	promptStyle := styleSearchPromptBlurred
	if focused {
		promptStyle = styleSearchPrompt
	}
	prefix := promptStyle.Render(" /")
	avail := innerW - 2
	if avail <= 0 {
		return prefix
	}
	var value string
	switch {
	case search.active:
		shown := clipTail(search.query+"█", avail)
		value = styleSearchActive.Render(shown)
	case search.query != "":
		shown := clipTail(search.query, avail)
		value = styleSearchValue.Render(shown)
	default:
		shown := clipText(search.placeholder, avail)
		value = styleSearchPlaceholder.Render(shown)
	}
	return fitWidth(prefix+value, innerW)
}

func renderRowContent(contentW int, row rowKind, focused bool) string {
	if contentW <= 0 {
		return ""
	}
	text := row.text
	if ansi.StringWidth(text) > contentW {
		text = clipText(text, contentW)
	}
	if d := contentW - ansi.StringWidth(text); d > 0 {
		text += strings.Repeat(" ", d)
	}
	st := styleRowNormal
	switch {
	case row.selected && focused:
		st = styleRowSelectedFocused
	case row.selected:
		st = styleRowSelectedBlurred
	case row.accent:
		st = styleRowPlaying
	case row.errRow:
		st = styleError
	}
	return st.Render(text)
}

func rowWithPrefix(prefix, label string, width int) string {
	if width <= 0 {
		return ""
	}
	pw := ansi.StringWidth(prefix)
	if pw >= width {
		return clipText(prefix+label, width)
	}
	avail := width - pw
	if ansi.StringWidth(label) > avail {
		label = clipText(label, avail)
	}
	return prefix + label
}

func rowWithSuffix(marker, label, suffix string, width int) string {
	if width <= 0 {
		return ""
	}
	markerW := ansi.StringWidth(marker)
	suffixW := 0
	if suffix != "" {
		suffixW = ansi.StringWidth(suffix) + 1
	}
	avail := width - markerW - suffixW
	if avail < 1 {
		return clipText(marker+label, width)
	}
	if ansi.StringWidth(label) > avail {
		label = clipText(label, avail)
	}
	padded := label + strings.Repeat(" ", maxInt(0, avail-ansi.StringWidth(label)))
	if suffix != "" {
		return marker + padded + " " + suffix
	}
	return marker + padded
}

func windowRange(cursor, count, height int) (start, end int) {
	if count <= 0 || height <= 0 {
		return 0, 0
	}
	cursor = clampInt(cursor, 0, count-1)
	if count <= height {
		return 0, count
	}
	start = cursor - height/2
	if start < 0 {
		start = 0
	}
	if start+height > count {
		start = count - height
	}
	return start, start + height
}
