package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
)

const midnightThemeJSON = `{
	"name": "Midnight",
	"author": "Jeral",
	"bg": "#0b0d12",
	"fg": "#f2f3f7",
	"accent": "#ffaa33",
	"secondary": "#66ccff",
	"border": "#445566"
}`

const sunsetThemeJSON = `{
	"name": "Sunset",
	"author": "Takt",
	"bg": "#1a0f14",
	"fg": "#ffe8d6",
	"accent": "#ff6b6b",
	"secondary": "#ffd166",
	"border": "#7a4b5a"
}`

func writeAddonFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func resetThemeAfterTest(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { applyTheme(config.BuiltinTheme()) })
}

func TestSettingsModalRendersAndDegradesOnSmallTerminals(t *testing.T) {
	resetThemeAfterTest(t)
	tracks := sampleTracks()
	player := &fakePlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	updateModel(t, m, keyRune('o'))
	if !m.settingsOpen {
		t.Fatal("o debe abrir Ajustes")
	}
	content := m.View().Content
	plain := ansi.Strip(content)
	for _, want := range []string{"Ajustes", "Tema", "default", "Volumen por defecto", "Biblioteca", "Recargar addons/", "Guardar y aplicar", "Cerrar", "Espacio:play/pausa", "Tab:panel", "ratón:clic/doble clic/rueda", "ctrl+c:salir", "Ajustes: ↑/↓ mover"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Ajustes sin %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "PORTADA") {
		t.Fatalf("Ajustes no debe dibujar la portada encima")
	}

	for _, sz := range [][2]int{{1, 1}, {20, 5}, {47, 11}, {48, 12}, {60, 16}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View().Content
		if view == "" {
			t.Fatalf("Ajustes %dx%d: contenido vacío", sz[0], sz[1])
		}
		lines := strings.Split(view, "\n")
		if len(lines) > sz[1] {
			t.Errorf("Ajustes %dx%d: %d líneas superan altura", sz[0], sz[1], len(lines))
		}
		for i, ln := range lines {
			if w := ansi.StringWidth(ln); w > sz[0] {
				t.Errorf("Ajustes %dx%d línea %d: ancho %d > %d", sz[0], sz[1], i, w, sz[0])
			}
		}
	}

	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsOpen {
		t.Fatal("Esc debe cerrar Ajustes")
	}
}

func TestSettingsThemeCycleSaveRevertAndReload(t *testing.T) {
	resetThemeAfterTest(t)
	addons := t.TempDir()
	writeAddonFile(t, addons, "midnight.json", midnightThemeJSON)
	writeAddonFile(t, addons, "roto.json", `{"name": "Roto"`)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	player := &fakePlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  addons,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if len(m.themes) != 2 {
		t.Fatalf("temas cargados = %d, quiero default+midnight", len(m.themes))
	}
	if len(m.themeWarnings) != 1 || !strings.Contains(m.themeWarnings[0], "roto.json") {
		t.Fatalf("avisos = %v", m.themeWarnings)
	}

	updateModel(t, m, keyRune('o'))
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "roto.json") {
		t.Fatalf("Ajustes debe mostrar el aviso del tema inválido:\n%s", plain)
	}

	updateModel(t, m, keySpecial(tea.KeyRight))
	if m.settingsTheme != "midnight" {
		t.Fatalf("tema tras → = %q, quiero midnight", m.settingsTheme)
	}
	if got, want := fmt.Sprint(colorAccent), fmt.Sprint(lipgloss.Color("#ffaa33")); got != want {
		t.Fatalf("colorAccent tras vista previa = %v, quiero %v", got, want)
	}

	updateModel(t, m, keyRune('j'))
	if m.settingsCursor != int(settingsVolume) {
		t.Fatalf("cursor tras j = %d, quiero volumen", m.settingsCursor)
	}
	updateModel(t, m, keySpecial(tea.KeyLeft))
	if m.settingsVolume < 0.74 || m.settingsVolume > 0.76 {
		t.Fatalf("volumen borrador = %v, quiero 0.75", m.settingsVolume)
	}
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keySpecial(tea.KeyDown))
	}
	if m.settingsCursor != int(settingsSave) {
		t.Fatalf("cursor = %d, quiero guardar", m.settingsCursor)
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))

	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if saved.Theme != "midnight" || saved.Volume < 0.74 || saved.Volume > 0.76 {
		t.Fatalf("config guardada = %+v", saved)
	}
	if m.Theme() != "midnight" || player.snap.Volume < 0.74 || player.snap.Volume > 0.76 {
		t.Fatalf("tema/aplicación = %q volumen=%v", m.Theme(), player.snap.Volume)
	}
	foundVolume := false
	for _, c := range player.calls {
		if c == "volume" {
			foundVolume = true
		}
	}
	if !foundVolume {
		t.Fatalf("guardar Ajustes debe aplicar volumen al reproductor: %v", player.calls)
	}

	// Esc tras cambiar la vista previa revierte al tema guardado.
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsOpen {
		t.Fatal("Esc debe cerrar Ajustes")
	}
	updateModel(t, m, keyRune('o'))
	updateModel(t, m, keySpecial(tea.KeyRight)) // midnight -> default (orden default, midnight)
	if m.settingsTheme != config.DefaultTheme {
		t.Fatalf("vista previa = %q, quiero default", m.settingsTheme)
	}
	if got, want := fmt.Sprint(colorAccent), fmt.Sprint(lipgloss.Color("111")); got != want {
		t.Fatalf("colorAccent en default = %v, quiero %v", got, want)
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsTheme != "midnight" {
		t.Fatalf("Esc debe revertir a midnight, quedó %q", m.settingsTheme)
	}
	if got, want := fmt.Sprint(colorAccent), fmt.Sprint(lipgloss.Color("#ffaa33")); got != want {
		t.Fatalf("colorAccent tras revertir = %v, quiero %v", got, want)
	}

	// Recarga en caliente: quitar el corrupto y añadir sunset.
	if err := os.Remove(filepath.Join(addons, "roto.json")); err != nil {
		t.Fatal(err)
	}
	writeAddonFile(t, addons, "sunset.json", sunsetThemeJSON)
	updateModel(t, m, keyRune('o'))
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsReload); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	if m.settingsCursor != int(settingsReload) {
		t.Fatalf("cursor = %d, quiero recargar", m.settingsCursor)
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if len(m.themes) != 3 {
		t.Fatalf("temas tras recargar = %d, quiero 3", len(m.themes))
	}
	if len(m.themeWarnings) != 0 {
		t.Fatalf("avisos tras recargar = %v", m.themeWarnings)
	}
	if _, ok := config.FindTheme(m.themes, "sunset"); !ok {
		t.Fatal("sunset.json debe detectarse al recargar")
	}
	if !strings.Contains(m.status, "recargado") {
		t.Fatalf("estado tras recargar = %q", m.status)
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
}

func TestSettingsInvalidSavedThemeFallsBackToDefault(t *testing.T) {
	resetThemeAfterTest(t)
	cfg := config.Default()
	cfg.Theme = "fantasma"
	m := newTestModel(Deps{
		Player:     &fakePlayer{},
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
	})
	if m.Theme() != config.DefaultTheme || m.settingsTheme != config.DefaultTheme {
		t.Fatalf("fallback de tema = %q / %q", m.Theme(), m.settingsTheme)
	}
	if len(m.themeWarnings) == 0 || !strings.Contains(strings.Join(m.themeWarnings, " "), "fantasma") {
		t.Fatalf("debe avisar del tema inexistente: %v", m.themeWarnings)
	}
	if !strings.Contains(m.status, "aviso") {
		t.Fatalf("estado de aviso = %q", m.status)
	}
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	updateModel(t, m, keyRune('o'))
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "fantasma") {
		t.Fatalf("Ajustes debe mostrar el aviso de fallback:\n%s", plain)
	}
}

func TestSettingsMouseButtonRowsAndVolumeZones(t *testing.T) {
	resetThemeAfterTest(t)
	addons := t.TempDir()
	writeAddonFile(t, addons, "midnight.json", midnightThemeJSON)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	player := &fakePlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  addons,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()

	clickHit(t, m, hitOf(t, m, hitSettingsButton, 0))
	if !m.settingsOpen {
		t.Fatal("botón Ajustes debe abrir el modal")
	}
	if len(player.calls) != 0 {
		t.Fatalf("abrir Ajustes no debe tocar el reproductor: %v", player.calls)
	}

	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsTheme)))
	if m.settingsTheme != "midnight" {
		t.Fatalf("clic en fila Tema = %q, quiero midnight", m.settingsTheme)
	}

	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsLibrary)))
	if !m.settingsEditingLibrary {
		t.Fatal("clic en fila Biblioteca debe abrir la edición de ruta")
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsEditingLibrary || !m.settingsOpen {
		t.Fatal("Esc debe cancelar solo la edición de biblioteca, no cerrar Ajustes")
	}

	_ = m.View()
	before := m.settingsVolume
	clickHit(t, m, hitOf(t, m, hitSettingsVolumeMinus, int(settingsVolume)))
	if m.settingsVolume >= before {
		t.Fatalf("clic en mitad izquierda de volumen no restó: %v -> %v", before, m.settingsVolume)
	}
	afterMinus := m.settingsVolume
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsVolumePlus, int(settingsVolume)))
	if m.settingsVolume <= afterMinus {
		t.Fatalf("clic en mitad derecha de volumen no sumó: %v -> %v", afterMinus, m.settingsVolume)
	}

	_ = m.View()
	runCmd(t, clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsSave))))
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Theme != "midnight" {
		t.Fatalf("config guardada por clic = %+v", saved)
	}

	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsClose)))
	if m.settingsOpen {
		t.Fatal("clic en Cerrar debe cerrar Ajustes")
	}

	// El botón también existe en el transporte compacto (4 filas).
	updateModel(t, m, tea.WindowSizeMsg{Width: 80, Height: 20})
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsButton, 0))
	if !m.settingsOpen {
		t.Fatal("botón Ajustes del transporte compacto debe abrir el modal")
	}
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsButton, 0))
	if m.settingsOpen {
		t.Fatal("botón Ajustes debe cerrar el modal si ya está abierto")
	}
}

type fakeLibraryScanner struct {
	tracks []library.Track
}

func (s *fakeLibraryScanner) Scan(context.Context) ([]library.Track, error) {
	return s.tracks, nil
}

func collectCmdMsgs(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, collectCmdMsgs(t, sub)...)
		}
		return out
	}
	if errMsg, ok := msg.(playerErrMsg); ok {
		t.Fatalf("error del reproductor: %v", errMsg.err)
	}
	return []tea.Msg{msg}
}

func TestSettingsLibraryChangeValidatesPersistsAndRescans(t *testing.T) {
	resetThemeAfterTest(t)
	dirA := t.TempDir()
	dirB := filepath.Join(t.TempDir(), "Música Personal")
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	player := &fakePlayer{}
	var scanned []string
	newTracks := []library.Track{{
		ID:       "nueva/01.mp3",
		Path:     filepath.Join(dirB, "Nueva", "01.mp3"),
		Title:    "Nueva canción",
		Artist:   "Banda Nueva",
		Album:    "Nueva",
		Duration: time.Minute,
	}}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: dirA,
		ConfigPath: cfgPath,
		AddonsDir:  t.TempDir(),
		ScannerFactory: func(dir string) library.LibraryScanner {
			scanned = append(scanned, dir)
			return &fakeLibraryScanner{tracks: newTracks}
		},
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})

	updateModel(t, m, keyRune('o'))
	updateModel(t, m, keyRune('j'))
	updateModel(t, m, keyRune('j'))
	if m.settingsCursor != int(settingsLibrary) {
		t.Fatalf("cursor = %d, quiero Biblioteca", m.settingsCursor)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Biblioteca") || !strings.Contains(plain, "Enter editar") {
		t.Fatalf("la fila de biblioteca debe mostrar ruta y edición:\n%s", plain)
	}

	// Esc durante la edición cancela solo el texto, sin cerrar Ajustes.
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsEditingLibrary {
		t.Fatal("Enter en Biblioteca debe iniciar edición")
	}
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Enter confirmar") {
		t.Fatalf("la edición debe mostrar ayuda de confirmar/cancelar:\n%s", plain)
	}
	typeText(t, m, "XYZ")
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsEditingLibrary || !m.settingsOpen {
		t.Fatalf("Esc debe cancelar edición (editando=%v abierto=%v)", m.settingsEditingLibrary, m.settingsOpen)
	}
	if m.settingsLibrary != "" {
		t.Fatalf("Esc no debe modificar el borrador, quedó %q", m.settingsLibrary)
	}

	// Ruta inexistente: error visible y permanece en edición.
	missing := filepath.Join(t.TempDir(), "no-existe")
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, missing)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsEditingLibrary {
		t.Fatal("una ruta inexistente debe mantener la edición activa")
	}
	if !m.statusErr || !strings.Contains(m.status, "no existe") {
		t.Fatalf("estado de error = %q (err=%v)", m.status, m.statusErr)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("no debe crearse la ruta inválida: %v", err)
	}

	// Ruta válida con espacios: se confirma y se aplica al guardar.
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, dirB)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.settingsEditingLibrary {
		t.Fatal("Enter con ruta válida debe confirmar la edición")
	}
	if m.settingsLibrary != dirB {
		t.Fatalf("borrador de biblioteca = %q, quiero %q", m.settingsLibrary, dirB)
	}
	if len(scanned) != 0 || m.libraryDir != dirA {
		t.Fatalf("la biblioteca no debe aplicarse antes de guardar: scanned=%v actual=%q", scanned, m.libraryDir)
	}

	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	if m.settingsCursor != int(settingsSave) {
		t.Fatalf("cursor = %d, quiero Guardar", m.settingsCursor)
	}
	msgs := collectCmdMsgs(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	foundLoad := false
	for _, msg := range msgs {
		if loaded, ok := msg.(libraryLoadedMsg); ok {
			foundLoad = true
			if loaded.err != nil {
				t.Fatalf("escaneo nueva biblioteca: %v", loaded.err)
			}
			if cmd := updateModel(t, m, loaded); cmd != nil {
				collectCmdMsgs(t, cmd)
			}
		}
	}
	if !foundLoad {
		t.Fatalf("guardar una biblioteca nueva debe lanzar el escaneo; mensajes=%T", msgs)
	}
	if len(scanned) != 1 || !strings.EqualFold(scanned[0], dirB) {
		t.Fatalf("rutas escaneadas = %v, quiero [%s]", scanned, dirB)
	}
	if !strings.EqualFold(m.libraryDir, dirB) {
		t.Fatalf("biblioteca activa = %q, quiero %q", m.libraryDir, dirB)
	}
	if len(m.tracks) != 1 || m.tracks[0].Album != "Nueva" || m.SelectedAlbum() != "Nueva" {
		t.Fatalf("biblioteca recargada = %+v, álbum=%q", m.tracks, m.SelectedAlbum())
	}
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if !strings.EqualFold(saved.LibraryDir, dirB) || saved.Theme != config.DefaultTheme {
		t.Fatalf("config guardada = %+v", saved)
	}
	if m.LibraryDir() != saved.LibraryDir {
		t.Fatalf("LibraryDir() = %q, quiero %q", m.LibraryDir(), saved.LibraryDir)
	}
	hasVolume, hasStop := false, false
	for _, call := range player.calls {
		switch call {
		case "volume":
			hasVolume = true
		case "stop":
			hasStop = true
		}
	}
	if !hasVolume || !hasStop {
		t.Fatalf("guardar biblioteca debe aplicar volumen y detener la pista previa: %v", player.calls)
	}
	if !strings.Contains(m.status, "biblioteca actualizada") {
		t.Fatalf("estado tras guardar = %q", m.status)
	}
}
