package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/config"
)

func writeUIFakeBinary(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSettingsFFmpegFieldStatusEditCancelConfirmPersistAndClick(t *testing.T) {
	resetThemeAfterTest(t)
	root := t.TempDir()
	extractorPath := writeUIFakeBinary(t, filepath.Join(root, "tool", "yt-dlp.exe"))
	initialFFmpeg := writeUIFakeBinary(t, filepath.Join(root, "old", "ffmpeg.exe"))
	newFFmpeg := writeUIFakeBinary(t, filepath.Join(root, "new tools", "ffmpeg.exe"))
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	cfg.YTMusicExtractor = extractorPath
	cfg.FFmpegPath = initialFFmpeg
	cfg.DiscordRPCEnabled = true
	m := newTestModel(Deps{
		Player:     &fakePlayer{},
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  t.TempDir(),
		Remote:     &fakeRemote{extractor: extractorPath},
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 220, Height: 40})
	updateModel(t, m, keyRune('o'))

	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"Extractor", "Ubicación de ffmpeg", "Limpiar caché remota", extractorPath, initialFFmpeg} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Ajustes sin %q:\n%s", want, plain)
		}
	}
	if strings.Index(plain, "Extractor") > strings.Index(plain, "Ubicación de ffmpeg") {
		t.Fatalf("Ubicación de ffmpeg debe ir debajo de Extractor:\n%s", plain)
	}
	if strings.Index(plain, "Ubicación de ffmpeg") > strings.Index(plain, "Limpiar caché remota") {
		t.Fatalf("Ubicación de ffmpeg debe ir antes de Limpiar caché remota:\n%s", plain)
	}

	moveSettingsCursorTo(t, m, int(settingsFFmpeg))
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsEditingFFmpeg {
		t.Fatal("Enter en Ubicación de ffmpeg debe iniciar edición")
	}
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Enter confirmar") || !strings.Contains(plain, "automático") {
		t.Fatalf("edición de ffmpeg sin ayuda contextual:\n%s", plain)
	}
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, "temporal")
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsEditingFFmpeg || !m.settingsOpen || m.settingsFFmpeg != initialFFmpeg {
		t.Fatalf("Esc debe cancelar solo la edición: editando=%v abierto=%v valor=%q",
			m.settingsEditingFFmpeg, m.settingsOpen, m.settingsFFmpeg)
	}

	// Clic en la fila abre edición; Ctrl+U + ruta nueva + Enter confirma.
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsFFmpeg)))
	if !m.settingsEditingFFmpeg {
		t.Fatal("clic en Ubicación de ffmpeg debe iniciar edición")
	}
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, newFFmpeg)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.settingsEditingFFmpeg || m.settingsFFmpeg != newFFmpeg {
		t.Fatalf("ffmpeg confirmado = %q (editando=%v)", m.settingsFFmpeg, m.settingsEditingFFmpeg)
	}
	if m.settingsFFmpegResolved != newFFmpeg {
		t.Fatalf("estado ffmpeg tras confirmar = %q, quiero %q", m.settingsFFmpegResolved, newFFmpeg)
	}

	for steps := 0; steps < len(settingsOrder)+1 && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	if m.settingsCursor != int(settingsSave) {
		t.Fatalf("cursor = %d, quiero Guardar", m.settingsCursor)
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if saved.FFmpegPath != newFFmpeg {
		t.Fatalf("ffmpeg_path guardado = %q, quiero %q", saved.FFmpegPath, newFFmpeg)
	}
	if !saved.YTMusicEnabled || saved.YTMusicExtractor != extractorPath || !saved.DiscordRPCEnabled {
		t.Fatalf("guardar ffmpeg no debe perder campos existentes: %+v", saved)
	}
	if m.FFmpegPath() != newFFmpeg || m.YTMusicExtractor() != extractorPath {
		t.Fatalf("getters = ffmpeg %q extractor %q", m.FFmpegPath(), m.YTMusicExtractor())
	}
	if !strings.Contains(m.status, "ffmpeg actualizado") {
		t.Fatalf("estado tras guardar = %q", m.status)
	}

	// Vacío vuelve a detección automática.
	updateModel(t, m, keyRune('o'))
	moveSettingsCursorTo(t, m, int(settingsFFmpeg))
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.settingsFFmpeg != "" || m.settingsEditingFFmpeg {
		t.Fatalf("ffmpeg vacío debe quedar automático: %q (editando=%v)", m.settingsFFmpeg, m.settingsEditingFFmpeg)
	}
	for steps := 0; steps < len(settingsOrder)+1 && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	saved, err = config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.FFmpegPath != "" {
		t.Fatalf("ffmpeg_path vacío guardado = %q", saved.FFmpegPath)
	}
}

func TestSettingsBinaryStatusShowsNotFoundForBoth(t *testing.T) {
	resetThemeAfterTest(t)
	oldResolve := resolveSettingsBinary
	resolveSettingsBinary = func(name, configured string) (string, error) {
		return "", errors.New("no encontrado en test")
	}
	t.Cleanup(func() { resolveSettingsBinary = oldResolve })

	m := newTestModel(Deps{
		Player:     &fakePlayer{},
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	updateModel(t, m, keyRune('o'))
	plain := ansi.Strip(m.View().Content)
	if strings.Count(plain, "No encontrado") < 2 {
		t.Fatalf("Ajustes debe mostrar No encontrado para extractor y ffmpeg:\n%s", plain)
	}
	for _, want := range []string{"Extractor", "Ubicación de ffmpeg", "No encontrado"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Ajustes sin %q:\n%s", want, plain)
		}
	}
}

func TestSettingsFFmpegRebuildsRemoteFactoryAndSmallTerminals(t *testing.T) {
	resetThemeAfterTest(t)
	ffmpegPath := writeUIFakeBinary(t, filepath.Join(t.TempDir(), "ffmpeg.exe"))
	type created struct{ extractor, ffmpegPath string }
	var calls []created
	base := &fakeRemote{extractor: "viejo"}
	factory := RemoteFactory(func(extractor, ffmpegPath string) RemoteService {
		calls = append(calls, created{extractor: extractor, ffmpegPath: ffmpegPath})
		return &fakeRemote{extractor: extractor}
	})
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	cfg.YTMusicExtractor = "viejo"
	m := newTestModel(Deps{
		Player:        &fakePlayer{},
		Renderer:      &fakeRenderer{},
		Config:        cfg,
		LibraryDir:    t.TempDir(),
		ConfigPath:    filepath.Join(t.TempDir(), "config.json"),
		AddonsDir:     t.TempDir(),
		Remote:        base,
		RemoteFactory: factory,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	updateModel(t, m, keyRune('o'))
	moveSettingsCursorTo(t, m, int(settingsFFmpeg))
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, ffmpegPath)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	for steps := 0; steps < len(settingsOrder)+1 && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if len(calls) != 1 || calls[0].extractor != "viejo" || calls[0].ffmpegPath != ffmpegPath {
		t.Fatalf("factory creada = %+v, quiero extractor viejo y ffmpeg %q", calls, ffmpegPath)
	}

	for _, sz := range [][2]int{{47, 11}, {48, 12}, {60, 16}, {120, 40}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.settingsOpen = true
		m.settingsCursor = int(settingsFFmpeg)
		view := m.View().Content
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
}
