package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
)

func TestRepeatOneKeyButtonIndicatorAndPersistence(t *testing.T) {
	cfg := config.Default()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	player := &fakePlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		ConfigPath: cfgPath,
		LibraryDir: t.TempDir(),
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})

	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l debe devolver un comando para alternar el bucle")
	} else {
		runCmd(t, cmd)
	}
	if !m.RepeatOne() || !m.snap.RepeatOne || !m.cfg.RepeatOne {
		t.Fatalf("l no activó el bucle: repeat=%v snap=%v cfg=%v", m.RepeatOne(), m.snap.RepeatOne, m.cfg.RepeatOne)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Bucle: ON") {
		t.Fatalf("el transporte no muestra Bucle: ON:\n%s", plain)
	}

	// Guardar Ajustes conserva el modo de repetición.
	if saveCmd := m.saveSettings(); saveCmd != nil {
		runCmd(t, saveCmd)
	}
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatalf("recargar config: %v", err)
	}
	if !saved.RepeatOne {
		t.Fatalf("config.json no persistió repeat_one: %+v", saved)
	}

	// Clic en el botón Bucle lo desactiva.
	_ = m.View()
	btn := hitOf(t, m, hitRepeatButton, 0)
	if cmd := clickHit(t, m, btn); cmd == nil {
		t.Fatal("clic en Bucle debe devolver comando")
	} else {
		runCmd(t, cmd)
	}
	if m.RepeatOne() || m.cfg.RepeatOne {
		t.Fatalf("el botón Bucle no desactivó la repetición: repeat=%v cfg=%v", m.RepeatOne(), m.cfg.RepeatOne)
	}
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Bucle: OFF") {
		t.Fatalf("el transporte no muestra Bucle: OFF:\n%s", plain)
	}

	// El atajo también está disponible con los paneles Cola y remoto abiertos.
	updateModel(t, m, keyRune('q'))
	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l en Cola debe alternar el bucle")
	} else {
		runCmd(t, cmd)
	}
	if !m.RepeatOne() {
		t.Fatal("l en Cola no activó el bucle")
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l global debe alternar el bucle")
	} else {
		runCmd(t, cmd)
	}
	if m.RepeatOne() {
		t.Fatal("l global no desactivó el bucle")
	}

	// La cola muestra el indicador de bucle activo.
	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l debe activar de nuevo el bucle")
	} else {
		runCmd(t, cmd)
	}
	updateModel(t, m, keyRune('q'))
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Bucle ON") {
		t.Fatalf("el panel Cola no indica Bucle ON:\n%s", plain)
	}
}

func TestRepeatOneAppliedFromConfigOnInit(t *testing.T) {
	cfg := config.Default()
	cfg.RepeatOne = true
	player := &fakePlayer{}
	if cmd := initAudioCmd(player, cfg); cmd == nil {
		t.Fatal("initAudioCmd debe inicializar el audio")
	} else {
		runCmd(t, cmd)
	}
	if !player.Snapshot().RepeatOne {
		t.Fatal("RepeatOne guardado en config no se aplicó al reproductor")
	}
}

func TestRepeatOneRemotePanelsToggleKey(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	player := &fakePlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		Remote: &fakeRemote{
			extractor: config.DefaultYTMusicExtractor,
			results:   fakeRemoteResults(),
			artPath:   filepath.Join(t.TempDir(), "r1.jpg"),
		},
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "banda")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if len(m.remoteResults) == 0 {
		t.Fatal("sin resultados remotos")
	}
	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l en búsqueda remota debe alternar el bucle")
	} else {
		runCmd(t, cmd)
	}
	if !player.Snapshot().RepeatOne || player.Snapshot().State != audio.StateStopped {
		t.Fatalf("l remoto alteró estado inesperado: %+v", player.Snapshot())
	}
	updateModel(t, m, keyRune('v'))
	if cmd := updateModel(t, m, keyRune('l')); cmd == nil {
		t.Fatal("l en Favoritos debe alternar el bucle")
	} else {
		runCmd(t, cmd)
	}
	if player.Snapshot().RepeatOne {
		t.Fatal("l en Favoritos no desactivó el bucle")
	}
}
