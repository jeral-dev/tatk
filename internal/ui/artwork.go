package ui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/library"
)

// artworkTrack elige la pista cuya portada se muestra: la que suena si hay
// una, y si no la pista seleccionada en la lista (o la primera del álbum).
func (m *Model) artworkTrack() (library.Track, bool) {
	if m.snap.HasTrack {
		return m.snap.Track, true
	}
	if songs := m.visibleSongs(); len(songs) > 0 {
		idx := clampInt(m.songCursor, 0, len(songs)-1)
		return songs[idx], true
	}
	if m.selectedAlbum != "" {
		if songs := m.albumTracks[m.selectedAlbum]; len(songs) > 0 {
			return songs[0], true
		}
	}
	return library.Track{}, false
}

// ensureArtwork solo llama al renderer cuando cambia la pista/fuente de
// portada o el tamaño del recuadro interior; en el resto de frames reutiliza
// las líneas ya enmarcadas.
func (m *Model) ensureArtwork() {
	l := computeLayout(m.width, m.height, m.focus)
	if l.art.empty() {
		m.artKey = ""
		m.artLines = nil
		return
	}
	cols, rows := l.art.w-2, l.art.h-2
	if cols <= 0 || rows <= 0 {
		m.artKey = ""
		m.artLines = nil
		return
	}
	track, has := m.artworkTrack()
	key := strconv.Itoa(cols) + "x" + strconv.Itoa(rows) + "|" + m.artworkSourceKey(has, track)
	if key == m.artKey && len(m.artLines) == l.art.h {
		return
	}

	inner := m.renderArtwork(track, has, cols, rows)
	if len(inner) == 0 {
		inner = artPlaceholder(cols, rows)
	}
	m.artKey = key
	m.artLines = wrapArtFrame(inner, cols, rows)
}

// wrapArtFrame enmarca la portada en una caja doble del tamaño exacto del
// rectángulo reservado por el layout, de modo que la imagen nunca sobresale.
func wrapArtFrame(inner []string, cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	outerW := cols + 2
	lines := make([]string, 0, rows+2)
	lines = append(lines, fitWidth(boxTopLine(outerW, "PORTADA", styleArtFrame, styleArtTitle), outerW))
	for i := 0; i < rows; i++ {
		content := ""
		if i < len(inner) {
			content = inner[i]
		}
		lines = append(lines, fitWidth(
			styleArtFrame.Render("│")+fitWidth(content, cols)+styleArtFrame.Render("│"),
			outerW,
		))
	}
	lines = append(lines, fitWidth(boxBottomLine(outerW, styleArtFrame), outerW))
	return lines
}

func (m *Model) remoteArtworkPath(t library.Track) string {
	if len(m.remoteArt) == 0 || t.ID == "" {
		return ""
	}
	return m.remoteArt[t.ID]
}

func (m *Model) artworkSourceKey(has bool, t library.Track) string {
	if !has {
		return "none"
	}
	if len(t.Artwork.Data) > 0 {
		return "bytes|" + t.ID + "|" + strconv.Itoa(len(t.Artwork.Data))
	}
	if t.Artwork.Path != "" {
		return "file|" + t.Artwork.Path
	}
	if p := m.remoteArtworkPath(t); p != "" {
		return "remote|" + p
	}
	return "none|" + t.ID
}

func (m *Model) renderArtwork(t library.Track, has bool, cols, rows int) []string {
	if !has || m.renderer == nil {
		return artPlaceholder(cols, rows)
	}
	if len(t.Artwork.Data) > 0 {
		if lines, err := m.renderer.RenderBytes(t.ID, t.Artwork.Data, cols, rows); err == nil && len(lines) > 0 {
			return lines
		}
	}
	candidates := make([]string, 0, 3)
	if t.Artwork.Path != "" {
		candidates = append(candidates, t.Artwork.Path)
	}
	if p := m.remoteArtworkPath(t); p != "" && p != t.Artwork.Path {
		candidates = append(candidates, p)
	}
	if t.Path != "" {
		if p := library.CoverPath(t.Path); p != "" && p != t.Artwork.Path {
			candidates = append(candidates, p)
		}
	}
	for _, p := range candidates {
		if lines, err := m.renderer.RenderFile(p, cols, rows); err == nil && len(lines) > 0 {
			return lines
		}
	}
	return artPlaceholder(cols, rows)
}

// artPlaceholder devuelve el contenido interior (sin marco) que se muestra
// cuando una pista no tiene portada.
func artPlaceholder(cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Repeat(" ", cols)
	}
	if cols < 3 || rows < 1 {
		return lines
	}
	label := "SIN PORTADA"
	if ansi.StringWidth(label) > cols {
		label = "ART"
	}
	putCenter := func(row int, styled, plain string) {
		if row < 0 || row >= rows {
			return
		}
		pw := ansi.StringWidth(plain)
		if pw > cols {
			return
		}
		pad := (cols - pw) / 2
		lines[row] = strings.Repeat(" ", pad) + styled +
			strings.Repeat(" ", maxInt(0, cols-pad-pw))
	}
	if rows >= 5 {
		top := (rows - 3) / 2
		putCenter(top, styleArtIcon.Render("♪"), "♪")
		putCenter(top+2, styleArtLabel.Render(label), label)
	} else {
		putCenter(rows/2, styleArtLabel.Render(label), label)
	}
	return lines
}
