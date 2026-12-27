package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// renderHeader dibuja una cabecera limpia de dos filas: marca y formato en la
// primera, resumen de la biblioteca en la segunda. Solo se usa en el layout
// ancho con altura suficiente.
func (m *Model) renderHeader(l layout) []string {
	if l.header.empty() {
		return nil
	}
	w, rows := l.header.w, l.header.h
	if w <= 0 || rows <= 0 {
		return nil
	}
	lines := make([]string, rows)

	brand := styleBrand.Render("TAKT")
	subtitle := styleHeaderTitle.Render("Reproductor retro")
	left := " " + brand + styleHeaderSub.Render("  ·  ") + subtitle
	leftW := ansi.StringWidth(left)
	line0 := left
	if rows > 0 {
		badge := styleHeaderBadge.Render("MP3 · OGG · FLAC")
		badgeW := ansi.StringWidth(badge)
		if leftW+1+badgeW <= w {
			line0 = left + strings.Repeat(" ", w-leftW-badgeW-1) + badge + " "
		}
		lines[0] = fitWidth(line0, w)
	}
	if rows > 1 {
		st := styleHeaderSub
		if m.scanErr != nil {
			st = styleError
		}
		lines[1] = fitWidth(" "+st.Render(clipText(m.headerSummary(), maxInt(0, w-2))), w)
	}
	return lines
}

func (m *Model) headerSummary() string {
	switch {
	case m.loading && len(m.tracks) == 0:
		return "escaneando biblioteca…"
	case m.reloading:
		return "recargando biblioteca…"
	case m.scanErr != nil:
		return "! " + m.scanErr.Error()
	default:
		albums := "álbumes"
		if len(m.albumNames) == 1 {
			albums = "álbum"
		}
		tracks := "pistas"
		if len(m.tracks) == 1 {
			tracks = "pista"
		}
		summary := fmt.Sprintf("%d %s · %d %s", len(m.albumNames), albums, len(m.tracks), tracks)
		if m.libraryDir != "" {
			summary += " · " + m.libraryDir
		}
		return summary
	}
}
