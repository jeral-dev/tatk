package ui

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/discordrpc"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

type fakePresence struct {
	mu         sync.Mutex
	enabled    []bool
	activities []discordrpc.Activity
	clears     int
	closed     bool
}

func (f *fakePresence) SetEnabled(enabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled = append(f.enabled, enabled)
}

func (f *fakePresence) SetActivity(activity discordrpc.Activity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activities = append(f.activities, activity)
}

func (f *fakePresence) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clears++
}

func (f *fakePresence) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakePresence) lastActivity() (discordrpc.Activity, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.activities) == 0 {
		return discordrpc.Activity{}, 0
	}
	return f.activities[len(f.activities)-1], len(f.activities)
}

func (f *fakePresence) clearCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clears
}

func (f *fakePresence) lastEnabled() (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.enabled) == 0 {
		return false, false
	}
	return f.enabled[len(f.enabled)-1], true
}

func moveSettingsCursorTo(t *testing.T, m *Model, target int) {
	t.Helper()
	for steps := 0; steps < len(settingsOrder)+1 && m.settingsCursor != target; steps++ {
		updateModel(t, m, keyRune('j'))
	}
	if m.settingsCursor != target {
		t.Fatalf("cursor de Ajustes = %d, quiero %d", m.settingsCursor, target)
	}
}

func TestSettingsDiscordTogglePersistsRevertsAndAppliesCli(t *testing.T) {
	resetThemeAfterTest(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	player := &fakePlayer{}
	presence := &fakePresence{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  t.TempDir(),
		Presence:   presence,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	updateModel(t, m, keyRune('o'))
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Discord Rich Presence") || !strings.Contains(plain, "Desactivado") {
		t.Fatalf("Ajustes debe mostrar Discord Rich Presence desactivado:\n%s", plain)
	}
	if strings.Index(plain, "Discord Rich Presence") > strings.Index(plain, "Cerrar") {
		t.Fatalf("Discord Rich Presence debe ir antes de Cerrar:\n%s", plain)
	}

	moveSettingsCursorTo(t, m, settingsDiscordIndex)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsDiscord {
		t.Fatal("Enter en Discord Rich Presence debe activar el borrador")
	}
	if m.DiscordRPCEnabled() {
		t.Fatal("el borrador no debe persistirse hasta Guardar")
	}
	if enabled, ok := presence.lastEnabled(); ok && enabled {
		t.Fatal("no debe habilitarse la presencia antes de Guardar")
	}
	updateModel(t, m, keyRune('k'))
	if m.settingsCursor != int(settingsSave) {
		t.Fatalf("cursor = %d, quiero Guardar", m.settingsCursor)
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))

	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.DiscordRPCEnabled || !m.DiscordRPCEnabled() {
		t.Fatalf("discord_rpc_enabled no guardado: %+v / modelo=%v", saved, m.DiscordRPCEnabled())
	}
	if enabled, ok := presence.lastEnabled(); !ok || !enabled {
		t.Fatalf("SetEnabled(true) no aplicado: %v", presence.enabled)
	}
	if !strings.Contains(m.status, "Discord Rich Presence activado") {
		t.Fatalf("estado tras guardar = %q", m.status)
	}

	// Esc revierte el borrador sin modificar lo persistido.
	updateModel(t, m, keyRune('o'))
	moveSettingsCursorTo(t, m, settingsDiscordIndex)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.settingsDiscord {
		t.Fatal("Enter debe desactivar el borrador")
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsOpen || !m.DiscordRPCEnabled() {
		t.Fatalf("Esc no debe cambiar lo persistido: abierto=%v cfg=%v", m.settingsOpen, m.DiscordRPCEnabled())
	}
	updateModel(t, m, keyRune('o'))
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Discord Rich Presence") || !strings.Contains(plain, "Activado") {
		t.Fatalf("reabrir Ajustes debe mostrar Activado:\n%s", plain)
	}

	// Guardar desactivado aplica SetEnabled(false).
	moveSettingsCursorTo(t, m, settingsDiscordIndex)
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, keyRune('k'))
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	saved, err = config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DiscordRPCEnabled || m.DiscordRPCEnabled() {
		t.Fatalf("discord_rpc_enabled debió guardarse false: %+v", saved)
	}
	if enabled, ok := presence.lastEnabled(); !ok || enabled {
		t.Fatalf("SetEnabled(false) no aplicado: %v", presence.enabled)
	}
}

func TestSettingsDiscordMouseClickAndSmallTerminals(t *testing.T) {
	resetThemeAfterTest(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	presence := &fakePresence{}
	m := newTestModel(Deps{
		Player:     &fakePlayer{},
		Renderer:   &fakeRenderer{},
		Config:     config.Default(),
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  t.TempDir(),
		Presence:   presence,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsButton, 0))
	if !m.settingsOpen {
		t.Fatal("botón Ajustes debe abrir el modal")
	}
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsDiscord, settingsDiscordIndex))
	if m.settingsCursor != settingsDiscordIndex || !m.settingsDiscord {
		t.Fatalf("clic Discord: cursor=%d draft=%v", m.settingsCursor, m.settingsDiscord)
	}
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitSettingsRow, int(settingsSave)))
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.DiscordRPCEnabled {
		t.Fatal("clic en Guardar debe persistir Discord Rich Presence")
	}

	for _, sz := range [][2]int{{47, 11}, {48, 12}, {60, 16}, {80, 24}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.settingsCursor = settingsDiscordIndex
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

func TestPresenceTracksPlaybackPauseResumeRemoteArtAndDisable(t *testing.T) {
	resetThemeAfterTest(t)
	tracks := sampleTracks()
	player := &fakePlayer{}
	presence := &fakePresence{}
	cfg := config.Default()
	cfg.DiscordRPCEnabled = true
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Presence:   presence,
	})
	if enabled, ok := presence.lastEnabled(); !ok || !enabled {
		t.Fatal("NewModel debe activar la presencia si config la habilita")
	}

	now := time.Now()
	player.snap = audio.Snapshot{
		Track:    tracks[0],
		HasTrack: true,
		State:    audio.StatePlaying,
		Position: 2 * time.Second,
		Duration: tracks[0].Duration,
	}
	m.onTick(now)
	act, count := presence.lastActivity()
	if count != 1 {
		t.Fatalf("actividades = %d, quiero 1", count)
	}
	if act.Details != "Amanecer" || act.State != "Los Prismas" || act.LargeImage != "logo" || act.SmallImage != "" {
		t.Fatalf("actividad local = %+v", act)
	}
	if act.LargeText != "" || act.StartMs <= 0 || act.EndMs != act.StartMs+tracks[0].Duration.Milliseconds() {
		t.Fatalf("timestamps/asset local = %+v", act)
	}
	if act.StartMs != now.UnixMilli()-2000 {
		t.Fatalf("start = %d, quiero %d", act.StartMs, now.UnixMilli()-2000)
	}

	// Mismo tema sonando: no reenvía actividad cada tick.
	player.snap.Position += time.Second
	m.onTick(now.Add(time.Second))
	if _, count = presence.lastActivity(); count != 1 {
		t.Fatalf("ticks sin cambios no deben reenviar actividad: %d", count)
	}

	// Pausa: limpia actividad una sola vez.
	player.snap.State = audio.StatePaused
	m.onTick(now.Add(2 * time.Second))
	m.onTick(now.Add(3 * time.Second))
	if presence.clearCount() != 1 {
		t.Fatalf("Clear al pausar = %d, quiero 1", presence.clearCount())
	}

	// Reanudar: nueva actividad con timestamps ajustados a la posición.
	player.snap.State = audio.StatePlaying
	player.snap.Position = 5 * time.Second
	resumeAt := now.Add(4 * time.Second)
	m.onTick(resumeAt)
	act, count = presence.lastActivity()
	if count != 2 {
		t.Fatalf("actividad tras reanudar = %d", count)
	}
	if act.StartMs != resumeAt.UnixMilli()-5000 {
		t.Fatalf("start tras reanudar = %d", act.StartMs)
	}

	// Búsqueda/seek grande: reajusta timestamps.
	player.snap.Position += 30 * time.Second
	seekAt := resumeAt.Add(time.Second)
	m.onTick(seekAt)
	act, count = presence.lastActivity()
	if count != 3 {
		t.Fatalf("actividad tras seek = %d", count)
	}
	if act.StartMs != seekAt.UnixMilli()-player.snap.Position.Milliseconds() {
		t.Fatalf("start tras seek = %d, pos=%v", act.StartMs, player.snap.Position)
	}

	// Pista remota con portada HTTPS.
	ref := source.TrackRef{
		Source:     source.KindYouTubeMusic,
		ID:         "abc123",
		Title:      "Remota",
		Artist:     "Canal",
		Duration:   time.Minute,
		ArtworkURL: "https://img.example/abc.jpg",
	}
	remoteTrack := library.Track{
		ID:       ref.Key(),
		Title:    "Remota",
		Artist:   "Canal",
		Duration: time.Minute,
	}
	m.rememberRemoteRefs(remoteResolveMsg{track: remoteTrack, ref: ref})
	player.snap.Track = remoteTrack
	player.snap.Position = 0
	player.snap.Duration = time.Minute
	m.onTick(seekAt.Add(time.Second))
	act, _ = presence.lastActivity()
	if act.LargeImage != "https://img.example/abc.jpg" || act.SmallImage != "logo" ||
		act.LargeText != "" || act.State != "Canal" {
		t.Fatalf("assets remotos = %+v", act)
	}

	// Sin artista no se inventa un texto extra de Takt.
	noArtist := library.Track{ID: "sin-artista", Title: "Solo título", Duration: 90 * time.Second}
	player.snap.Track = noArtist
	player.snap.Position = 0
	player.snap.Duration = noArtist.Duration
	m.onTick(seekAt.Add(2 * time.Second))
	act, _ = presence.lastActivity()
	if act.Details != "Solo título" || act.State != "" || act.LargeText != "" {
		t.Fatalf("actividad sin artista = %+v", act)
	}

	// Desactivar limpia y desactiva el cliente.
	m.applyDiscordEnabled(false)
	if enabled, ok := presence.lastEnabled(); !ok || enabled {
		t.Fatalf("SetEnabled(false) no aplicado: %v", presence.enabled)
	}
	beforeClears := presence.clearCount()
	m.onTick(seekAt.Add(2 * time.Second))
	if presence.clearCount() != beforeClears {
		t.Fatal("desactivado no debe seguir enviando/limpiando")
	}
}
