package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
)

func TestInitialMenuRendersLogoCreditsAndStartsWithClick(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	m := NewModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	if !m.menuOpen {
		t.Fatal("el menú inicial debe estar abierto al crear el modelo")
	}
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	v := m.View()
	if v.BackgroundColor == nil {
		t.Fatal("el menú debe usar el fondo oscuro del menú")
	}
	plain := ansi.Strip(v.Content)
	for _, want := range []string{"████", "REPRODUCTOR DE MÚSICA RETRO", "Iniciar", "Jeral Liriano", "Takt v" + appVersion, "MP3 / OGG / FLAC"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("menú sin %q:\n%s", want, plain)
		}
	}
	lines := strings.Split(v.Content, "\n")
	if len(lines) != 30 {
		t.Fatalf("filas del menú = %d, quiero 30", len(lines))
	}
	for i, ln := range lines {
		if w := ansi.StringWidth(ln); w != 120 {
			t.Fatalf("línea %d del menú ancho=%d, quiero 120", i, w)
		}
	}

	start := hitOf(t, m, hitStartButton, 0)
	clickHit(t, m, start)
	if m.menuOpen {
		t.Fatal("clic en Iniciar debe cerrar el menú")
	}
	mainView := m.View()
	if mainView.BackgroundColor != nil {
		t.Fatal("la vista principal no debe conservar el fondo del menú")
	}
	if !strings.Contains(ansi.Strip(mainView.Content), "Albums") {
		t.Fatalf("tras Iniciar debe verse la UI principal:\n%s", ansi.Strip(mainView.Content))
	}
}

func TestInitialMenuStartsWithKeyboardAndQuitsWithCtrlC(t *testing.T) {
	m := NewModel(Deps{Player: &fakePlayer{}, Renderer: &fakeRenderer{}, Config: config.Default()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 100, Height: 24})

	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.menuOpen {
		t.Fatal("Enter debe iniciar desde el menú")
	}

	m2 := NewModel(Deps{Player: &fakePlayer{}, Renderer: &fakeRenderer{}, Config: config.Default()})
	updateModel(t, m2, tea.WindowSizeMsg{Width: 100, Height: 24})
	updateModel(t, m2, keySpecial(tea.KeySpace))
	if m2.menuOpen {
		t.Fatal("Espacio debe iniciar desde el menú")
	}

	m3 := NewModel(Deps{Player: &fakePlayer{}, Renderer: &fakeRenderer{}, Config: config.Default()})
	updateModel(t, m3, tea.WindowSizeMsg{Width: 100, Height: 24})
	quit := updateModel(t, m3, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if quit == nil {
		t.Fatal("Ctrl+C en el menú debe devolver tea.Quit")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("Ctrl+C en el menú devolvió %T", quit())
	}
}

func TestMenuSmallTerminalsKeepExactBounds(t *testing.T) {
	m := NewModel(Deps{Player: &fakePlayer{}, Renderer: &fakeRenderer{}, Config: config.Default()})
	for _, sz := range [][2]int{{1, 1}, {10, 3}, {30, 8}, {40, 12}, {80, 20}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		content := m.View().Content
		if content == "" {
			t.Fatalf("size %v: menú vacío", sz)
		}
		lines := strings.Split(content, "\n")
		if len(lines) > sz[1] {
			t.Errorf("size %v: %d líneas superan altura", sz, len(lines))
		}
		for i, ln := range lines {
			if w := ansi.StringWidth(ln); w > sz[0] {
				t.Errorf("size %v línea %d: ancho %d > %d", sz, i, w, sz[0])
			}
		}
	}
}

func TestMainViewUsesThinBorders(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	player.snap = audio.Snapshot{HasTrack: true, Track: tracks[0], State: audio.StatePlaying, Duration: tracks[0].Duration}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	plain := ansi.Strip(m.View().Content)
	for _, thin := range []string{"╭", "╮", "╰", "╯", "│", "─"} {
		if !strings.Contains(plain, thin) {
			t.Fatalf("la UI principal debería usar borde fino %q", thin)
		}
	}
	if strings.ContainsAny(plain, "╔╗╚╝║═") {
		t.Fatal("la UI principal no debe usar bordes dobles")
	}
}
