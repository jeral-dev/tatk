package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/config"
)

func TestTransportButtonsStaySeparatedWhenWindowIsNotMaximized(t *testing.T) {
	m := newTestModel(Deps{Player: &fakePlayer{}, Renderer: &fakeRenderer{}, Config: config.Default()})
	for _, size := range [][2]int{{100, 24}, {120, 30}, {120, 40}, {136, 40}, {160, 40}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View().Content
		lines := strings.Split(view, "\n")
		l := computeLayout(size[0], size[1], m.focus)
		if l.transportH != 6 {
			t.Fatalf("size %v: transporte de %d filas, quiero 6", size, l.transportH)
		}
		allPlain := ansi.Strip(view)
		for _, forbidden := range []string{"Espacio:play/pausa", "ctrl+c:salir"} {
			if strings.Contains(allPlain, forbidden) {
				t.Fatalf("size %v: el reproductor no debe mostrar la guía de botones (%q)", size, forbidden)
			}
		}
		playRow := -1
		for i := l.transportY; i < len(lines); i++ {
			plain := ansi.Strip(lines[i])
			if strings.Contains(plain, "Anterior") {
				playRow = i
				break
			}
		}
		if playRow < 0 {
			t.Fatalf("size %v: no se encontró la fila de botones de reproducción", size)
		}
		if playRow != l.transportY+3 {
			t.Fatalf("size %v: fila de botones en %d, quiero %d", size, playRow, l.transportY+3)
		}
		plain := ansi.Strip(lines[playRow])
		for _, label := range []string{"Anterior", "Reproducir", "Siguiente"} {
			if !strings.Contains(plain, label) {
				t.Fatalf("size %v: falta el botón %q en %q", size, label, plain)
			}
		}
		// La fila entre los controles superiores (Cola/Aleatorio/Ajustes) y
		// los botones de reproducción debe quedar vacía para que ambos
		// grupos no parezcan pegados al estrechar la ventana.
		above := strings.TrimSpace(strings.Trim(ansi.Strip(lines[playRow-1]), "│"))
		if above != "" {
			t.Fatalf("size %v: fila superior de botones no está vacía: %q", size, above)
		}
		// Las zonas clicables siguen correspondiendo a los botones visibles.
		_ = m.View()
		for _, kind := range []hitKind{hitPrev, hitPlayPause, hitNext} {
			z := hitOf(t, m, kind, 0)
			if z.y != playRow || z.x < 0 || z.x+z.w > size[0] {
				t.Fatalf("size %v: hit kind=%d fuera de la fila de botones: %+v (fila=%d)", size, kind, z, playRow)
			}
		}
	}
}
