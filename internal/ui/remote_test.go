package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/artwork"
	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

type fakeStreamPlayer struct {
	fakePlayer
	lastInfo  source.StreamInfo
	streamErr error
}

func (f *fakeStreamPlayer) PlayStream(ctx context.Context, t library.Track, info source.StreamInfo) error {
	f.calls = append(f.calls, "stream:"+t.ID)
	f.lastInfo = info
	if f.streamErr != nil {
		return f.streamErr
	}
	f.snap.Track = t
	f.snap.HasTrack = true
	f.snap.State = audio.StatePlaying
	if f.snap.Duration == 0 {
		f.snap.Duration = t.Duration
	}
	return nil
}

type fakeRemote struct {
	extractor    string
	query        string
	results      []source.TrackRef
	searchErr    error
	resolveErr   error
	artPath      string
	artErr       error
	clearCalls   int
	clearErr     error
	resolveRef   source.TrackRef
	searchCalls  int
	resolveCalls int
	artCalls     int
	artDeadline  bool
}

func (f *fakeRemote) Kind() source.Kind   { return source.KindYouTubeMusic }
func (f *fakeRemote) DisplayName() string { return "YouTube Music" }
func (f *fakeRemote) Extractor() string   { return f.extractor }
func (f *fakeRemote) Capabilities() source.Capabilities {
	return source.Capabilities{Search: true, Streaming: true, Artwork: true}
}
func (f *fakeRemote) Search(ctx context.Context, q source.SearchQuery) (source.SearchResult, error) {
	f.searchCalls++
	f.query = q.Text
	if f.searchErr != nil {
		return source.SearchResult{}, f.searchErr
	}
	return source.SearchResult{Tracks: append([]source.TrackRef(nil), f.results...)}, nil
}
func (f *fakeRemote) Resolve(ctx context.Context, ref source.TrackRef) (source.StreamInfo, error) {
	f.resolveCalls++
	f.resolveRef = ref
	if f.resolveErr != nil {
		return source.StreamInfo{}, f.resolveErr
	}
	return source.StreamInfo{
		URL:       "https://example.invalid/" + ref.ID + ".mp3",
		MIME:      "audio/mpeg",
		ExpiresAt: time.Now().Add(time.Minute),
	}, nil
}
func (f *fakeRemote) ArtworkPath(ctx context.Context, ref source.TrackRef) (string, error) {
	f.artCalls++
	if _, ok := ctx.Deadline(); ok {
		f.artDeadline = true
	}
	if f.artErr != nil {
		return "", f.artErr
	}
	if f.artPath == "" {
		return "", errors.New("sin miniatura")
	}
	return f.artPath, nil
}
func (f *fakeRemote) ClearCache() error {
	f.clearCalls++
	return f.clearErr
}

func fakeRemoteResults() []source.TrackRef {
	return []source.TrackRef{
		{Source: source.KindYouTubeMusic, ID: "r1", Title: "Remota Uno", Artist: "Banda R", Duration: 3 * time.Minute, ArtworkURL: "https://example.invalid/r1.jpg"},
		{Source: source.KindYouTubeMusic, ID: "r2", Title: "Remota Dos", Artist: "Banda R", Duration: 4 * time.Minute},
		{Source: source.KindYouTubeMusic, ID: "r3", Title: "Remota Tres", Duration: 2*time.Minute + 15*time.Second},
	}
}

func TestSettingsYTMusicToggleExtractorCacheAndPersist(t *testing.T) {
	resetThemeAfterTest(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor}
	artDir := t.TempDir()
	artFile := filepath.Join(artDir, "thumb.img")
	if err := os.WriteFile(artFile, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	remote.artPath = artFile
	player := &fakeStreamPlayer{}
	cfg := config.Default()
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		ConfigPath: cfgPath,
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})
	updateModel(t, m, keyRune('o'))
	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"YouTube Music", "Extractor", "Limpiar caché remota"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Ajustes sin %q:\n%s", want, plain)
		}
	}

	// Toggle YouTube Music con Enter.
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsYTMusic); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsYTMusic {
		t.Fatal("Enter en YouTube Music debe activar el borrador")
	}

	// Editar extractor: Esc cancela, Enter confirma.
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsExtractor); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if !m.settingsEditingExtractor {
		t.Fatal("Enter en Extractor debe iniciar edición")
	}
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, "yt-dlp-custom")
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.settingsEditingExtractor || m.settingsExtractor != config.DefaultYTMusicExtractor {
		t.Fatalf("Esc debe cancelar edición: editando=%v valor=%q", m.settingsEditingExtractor, m.settingsExtractor)
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, "yt-dlp-custom")
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.settingsEditingExtractor || m.settingsExtractor != "yt-dlp-custom" {
		t.Fatalf("extractor confirmado = %q (editando=%v)", m.settingsExtractor, m.settingsEditingExtractor)
	}

	// Limpiar caché remota.
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsClearCache); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if remote.clearCalls != 1 || !strings.Contains(m.status, "limpiada") {
		t.Fatalf("limpiar caché: calls=%d status=%q", remote.clearCalls, m.status)
	}

	// Guardar y aplicar persiste y mantiene la fuente remota.
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	saved, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.YTMusicEnabled || saved.YTMusicExtractor != "yt-dlp-custom" {
		t.Fatalf("config YT guardada = %+v", saved)
	}
	if !m.YTMusicEnabled() || m.YTMusicExtractor() != "yt-dlp-custom" {
		t.Fatalf("getters YT = %v / %q", m.YTMusicEnabled(), m.YTMusicExtractor())
	}
	if !m.activeRemote() {
		t.Fatal("YouTube Music debe quedar activo tras guardar")
	}
}

func TestSettingsYTMusicFactoryRebuildAndClearCacheError(t *testing.T) {
	resetThemeAfterTest(t)
	created := []string{}
	base := &fakeRemote{extractor: "viejo"}
	factory := RemoteFactory(func(extractor, ffmpegPath string) RemoteService {
		created = append(created, extractor)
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
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsExtractor); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	updateModel(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeText(t, m, "nuevo")
	updateModel(t, m, keySpecial(tea.KeyEnter))
	for steps := 0; steps < int(settingsCount) && m.settingsCursor != int(settingsSave); steps++ {
		updateModel(t, m, keyRune('j'))
	}
	runCmd(t, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if len(created) != 1 || created[0] != "nuevo" {
		t.Fatalf("factory creada = %v, quiero [nuevo]", created)
	}
	if got := m.remote.Extractor(); got != "nuevo" {
		t.Fatalf("remote activo = %q", got)
	}
}

func TestRemoteSearchPlayKeyboardRespectsLocalSelection(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	cfg.LastAlbum = "Alpha"
	cfg.LastTrack = "alpha/02.mp3"
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor, results: fakeRemoteResults(), artPath: "/tmp/r1.jpg"}
	player := &fakeStreamPlayer{}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if m.SelectedAlbum() != "Alpha" || m.SelectedTrackID() != "alpha/02.mp3" {
		t.Fatalf("restauración local inicial = %q / %q", m.SelectedAlbum(), m.SelectedTrackID())
	}

	updateModel(t, m, keyRune('y'))
	if !m.remoteOpen || !m.remoteTyping {
		t.Fatalf("y debe abrir búsqueda remota: open=%v typing=%v", m.remoteOpen, m.remoteTyping)
	}
	typeText(t, m, "banda")
	if m.remoteQuery != "banda" {
		t.Fatalf("query remota = %q", m.remoteQuery)
	}
	searchCmd := updateModel(t, m, keySpecial(tea.KeyEnter))
	if searchCmd == nil || !m.remoteLoading || m.remoteTyping {
		t.Fatalf("Enter debe lanzar búsqueda: cmd=%v loading=%v typing=%v", searchCmd != nil, m.remoteLoading, m.remoteTyping)
	}
	updateModel(t, m, searchCmd())
	if remote.searchCalls != 1 || remote.query != "banda" || len(m.remoteResults) != 3 || m.remoteLoading {
		t.Fatalf("resultados remotos = %d (calls=%d query=%q loading=%v)", len(m.remoteResults), remote.searchCalls, remote.query, m.remoteLoading)
	}

	// Buscar de nuevo con r y navegar.
	updateModel(t, m, keyRune('j'))
	if m.remoteCursor != 1 {
		t.Fatalf("cursor remoto tras j = %d", m.remoteCursor)
	}
	updateModel(t, m, keyRune('k'))
	if m.remoteCursor != 0 {
		t.Fatalf("cursor remoto tras k = %d", m.remoteCursor)
	}
	playCmd := updateModel(t, m, keySpecial(tea.KeyEnter))
	if playCmd == nil || !m.remoteResolving {
		t.Fatalf("Enter en resultado debe resolver/reproducir: cmd=%v resolving=%v", playCmd != nil, m.remoteResolving)
	}
	artCmd := updateModel(t, m, playCmd())
	if m.remoteResolving || m.remoteOpen {
		t.Fatalf("tras reproducir debe limpiar estado remoto: resolving=%v open=%v", m.remoteResolving, m.remoteOpen)
	}
	if len(player.calls) != 1 || player.calls[0] != "stream:youtube_music:r1" {
		t.Fatalf("llamadas al reproducir remoto = %v", player.calls)
	}
	if player.lastInfo.URL == "" {
		t.Fatal("PlayStream debe recibir el StreamInfo resuelto")
	}
	if remote.artCalls != 0 {
		t.Fatalf("la miniatura no debe descargarse dentro de remotePlayCmd: calls=%d", remote.artCalls)
	}
	if artCmd == nil {
		t.Fatal("tras reproducir una pista con ArtworkURL debe devolver comando de miniatura")
	}
	updateModel(t, m, artCmd())
	if got := m.remoteArt["youtube_music:r1"]; got != "/tmp/r1.jpg" {
		t.Fatalf("portada remota cacheada = %q", got)
	}
	if remote.artCalls != 1 || !remote.artDeadline {
		t.Fatalf("miniatura en segundo plano: calls=%d deadline=%v", remote.artCalls, remote.artDeadline)
	}
	if !strings.Contains(m.status, "Sonando") {
		t.Fatalf("estado tras reproducir = %q", m.status)
	}
	// Restauración/selección local intacta.
	if m.SelectedAlbum() != "Alpha" || m.SelectedTrackID() != "alpha/02.mp3" {
		t.Fatalf("la reproducción remota alteró la selección local: %q / %q", m.SelectedAlbum(), m.SelectedTrackID())
	}
}

func TestRemoteSearchErrorsAndDisabledState(t *testing.T) {
	cfg := config.Default()
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor}
	m := newTestModel(Deps{
		Player:     &fakeStreamPlayer{},
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	updateModel(t, m, keyRune('y'))
	if m.remoteOpen || !strings.Contains(m.status, "Ajustes") {
		t.Fatalf("desactivado no debe abrir búsqueda: open=%v status=%q", m.remoteOpen, m.status)
	}

	cfg.YTMusicEnabled = true
	m.cfg.YTMusicEnabled = true
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "x")
	remote.searchErr = errors.New("extractor no disponible")
	updateModel(t, m, updateModelRaw(updateModel(t, m, keySpecial(tea.KeyEnter))))
	if m.remoteLoading || m.remoteErr == nil || !m.statusErr || len(m.remoteResults) != 0 {
		t.Fatalf("error de búsqueda remota no reflejado: loading=%v err=%v statusErr=%v results=%d",
			m.remoteLoading, m.remoteErr, m.statusErr, len(m.remoteResults))
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "extractor no disponible") {
		t.Fatalf("el panel remoto debe mostrar el error:\n%s", plain)
	}

	// Error al resolver/decodificar: permanece en el panel y no bloquea.
	remote.searchErr = nil
	remote.results = fakeRemoteResults()
	remote.resolveErr = errors.New("stream caducado")
	searchCmd := updateModel(t, m, keyRune('r'))
	runRemoteCmdAndApply(t, m, searchCmd)
	if len(m.remoteResults) != 3 || m.remoteLoading {
		t.Fatalf("resultados tras r = %d (loading=%v)", len(m.remoteResults), m.remoteLoading)
	}
	playCmd := updateModel(t, m, keySpecial(tea.KeyEnter))
	if playCmd == nil {
		t.Fatal("Enter con resultados debe devolver comando")
	}
	updateModel(t, m, playCmd())
	if m.remoteResolving || m.remoteErr == nil || !m.statusErr || !m.remoteOpen {
		t.Fatalf("error al resolver: resolving=%v err=%v statusErr=%v open=%v",
			m.remoteResolving, m.remoteErr, m.statusErr, m.remoteOpen)
	}
}

func TestRemoteUnsupportedAnd403ErrorsStayVisibleWithoutTouchingLocal(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	tracks := sampleTracks()
	local := tracks[0]
	player := &fakeStreamPlayer{}
	player.snap = audio.Snapshot{
		Track:    local,
		HasTrack: true,
		State:    audio.StatePlaying,
		Queue:    tracks,
		Bars:     make([]float64, audio.DefaultBars),
		Volume:   0.8,
	}
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor, results: fakeRemoteResults()}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.onTick(time.Now())
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "x")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))

	// El extractor solo entrega WebM/M4A/HLS: se mapea a ErrStreamUnsupported.
	remote.resolveErr = fmt.Errorf("el extractor solo ofreció WebM/M4A/HLS: %w", source.ErrUnsupported)
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if m.remoteResolving || !m.remoteOpen || m.remoteErr == nil ||
		!errors.Is(m.remoteErr, audio.ErrStreamUnsupported) || !errors.Is(m.remoteErr, source.ErrUnsupported) {
		t.Fatalf("error no soportado: resolving=%v open=%v err=%v", m.remoteResolving, m.remoteOpen, m.remoteErr)
	}
	if remote.resolveCalls != 1 || len(player.calls) != 0 {
		t.Fatalf("no debe reintentar ni tocar el player: resolve=%d calls=%v", remote.resolveCalls, player.calls)
	}
	if !m.statusErr || !strings.Contains(m.status, "WebM/M4A/HLS") || !strings.Contains(m.status, "MP3/OGG/FLAC") {
		t.Fatalf("estado poco claro: err=%v status=%q", m.statusErr, m.status)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "WebM/M4A/HLS") || !strings.Contains(plain, "MP3/OGG/FLAC") {
		t.Fatalf("el panel debe mostrar el error no soportado:\n%s", plain)
	}
	if player.snap.Track.ID != local.ID || player.snap.State != audio.StatePlaying {
		t.Fatalf("la reproducción local cambió: %+v", player.snap)
	}
	// Al expirar el estado transitorio el panel sigue mostrando el error y no reintenta.
	m.onTick(time.Now().Add(20 * time.Second))
	if remote.resolveCalls != 1 || m.remoteErr == nil {
		t.Fatalf("no debe reintentar en bucle: resolve=%d err=%v", remote.resolveCalls, m.remoteErr)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "WebM/M4A/HLS") {
		t.Fatalf("el panel ocultó el error tras expirar el estado:\n%s", ansi.Strip(m.View().Content))
	}

	// 403 del stream: error claro, sin cerrar el panel ni tocar la pista local.
	remote.resolveErr = nil
	player.streamErr = fmt.Errorf("audio: %w: acceso denegado (HTTP 403)", audio.ErrStreamUnavailable)
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if m.remoteResolving || !m.remoteOpen || m.remoteErr == nil ||
		!errors.Is(m.remoteErr, audio.ErrStreamUnavailable) {
		t.Fatalf("error 403: resolving=%v open=%v err=%v", m.remoteResolving, m.remoteOpen, m.remoteErr)
	}
	if !m.statusErr || !strings.Contains(m.status, "HTTP 403") || !strings.Contains(m.status, "acceso denegado") {
		t.Fatalf("estado 403 poco claro: err=%v status=%q", m.statusErr, m.status)
	}
	if len(player.calls) != 1 || player.calls[0] != "stream:youtube_music:r1" {
		t.Fatalf("un 403 no debe disparar más reproducción: %v", player.calls)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "HTTP 403") {
		t.Fatalf("el panel debe mostrar el 403:\n%s", ansi.Strip(m.View().Content))
	}
	if player.snap.Track.ID != local.ID || player.snap.State != audio.StatePlaying {
		t.Fatalf("un 403 remoto no debe tumbar la pista local: %+v", player.snap)
	}
}

// updateModelRaw ejecuta un comando de búsqueda remota y devuelve su mensaje.
func updateModelRaw(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	return cmd()
}

func runRemoteCmdAndApply(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		updateModel(t, m, msg)
	}
}

func TestRemoteExpiredAndMissingFFmpegErrorsStayVisibleWithoutTouchingLocal(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	tracks := sampleTracks()
	local := tracks[0]
	player := &fakeStreamPlayer{}
	player.snap = audio.Snapshot{
		Track:    local,
		HasTrack: true,
		State:    audio.StatePlaying,
		Queue:    tracks,
		Bars:     make([]float64, audio.DefaultBars),
		Volume:   0.8,
	}
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor, results: fakeRemoteResults()}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.onTick(time.Now())
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "x")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))

	// Stream caducado: error claro en estado y panel, sin tocar la pista local.
	player.streamErr = fmt.Errorf("audio: %w", audio.ErrStreamExpired)
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if !m.remoteOpen || m.remoteErr == nil || !errors.Is(m.remoteErr, audio.ErrStreamExpired) {
		t.Fatalf("caducado: open=%v err=%v", m.remoteOpen, m.remoteErr)
	}
	if !strings.Contains(m.status, "caducado") || !strings.Contains(m.status, "resolver") {
		t.Fatalf("estado caducado poco claro: %q", m.status)
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "caducado") || !strings.Contains(plain, "resolver") {
		t.Fatalf("panel sin error de caducado:\n%s", plain)
	}
	if player.snap.Track.ID != local.ID || player.snap.State != audio.StatePlaying {
		t.Fatalf("stream caducado no debe tumbar la pista local: %+v", player.snap)
	}

	// Falta ffmpeg: mensaje específico en estado y panel, sin tocar la pista local.
	player.streamErr = fmt.Errorf("audio: %w: audio/webm/opus requiere ffmpeg para convertir a WAV/PCM y no se encontró en PATH", audio.ErrStreamUnsupported)
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if m.remoteErr == nil || !errors.Is(m.remoteErr, audio.ErrStreamUnsupported) {
		t.Fatalf("falta ffmpeg: err=%v", m.remoteErr)
	}
	if !strings.Contains(m.status, "falta ffmpeg") || !strings.Contains(m.status, "PATH") {
		t.Fatalf("estado falta ffmpeg poco claro: %q", m.status)
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "falta ffmpeg") || !strings.Contains(plain, "PATH") {
		t.Fatalf("panel sin error de falta de ffmpeg:\n%s", plain)
	}
	if player.snap.Track.ID != local.ID || player.snap.State != audio.StatePlaying {
		t.Fatalf("falta ffmpeg no debe tumbar la pista local: %+v", player.snap)
	}

	// En terminales estrechas y modo mínimo el error tampoco se desborda.
	for _, sz := range [][2]int{{47, 11}, {48, 12}, {60, 16}, {75, 20}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "ffmpeg") {
			t.Fatalf("remoto %dx%d ocultó el error de ffmpeg:\n%s", sz[0], sz[1], view)
		}
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > sz[1] {
			t.Errorf("remoto %dx%d: %d líneas superan altura", sz[0], sz[1], len(lines))
		}
		for i, ln := range lines {
			if w := ansi.StringWidth(ln); w > sz[0] {
				t.Errorf("remoto %dx%d línea %d: ancho %d > %d", sz[0], sz[1], i, w, sz[0])
			}
		}
		if strings.Contains(view, "PORTADA") {
			t.Errorf("remoto %dx%d no debe dibujar la portada encima", sz[0], sz[1])
		}
	}
}

func TestRemoteArtworkLoadsInBackgroundRendersPortraitAndFailsSilently(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	remote := &fakeRemote{
		extractor: config.DefaultYTMusicExtractor,
		results:   fakeRemoteResults(),
		artPath:   "/tmp/r1.jpg",
	}
	renderer := &fakeRenderer{}
	m := newTestModel(Deps{
		Player:     &fakeStreamPlayer{},
		Renderer:   renderer,
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "banda")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))

	playCmd := updateModel(t, m, keySpecial(tea.KeyEnter))
	artCmd := updateModel(t, m, playCmd())
	if artCmd == nil || m.remoteResolving || m.remoteOpen {
		t.Fatalf("resolución remota: artCmd=%v resolving=%v open=%v", artCmd != nil, m.remoteResolving, m.remoteOpen)
	}
	// La reproducción ya está activa y la UI responde antes de la miniatura.
	if !strings.Contains(m.status, "Sonando") || m.statusErr {
		t.Fatalf("estado tras resolver = %q (err=%v)", m.status, m.statusErr)
	}
	if len(m.remoteArt) != 0 || renderer.lastKey != "" {
		t.Fatalf("la miniatura no debe bloquear la reproducción: art=%v key=%q", m.remoteArt, renderer.lastKey)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "PORTADA") || !strings.Contains(view, "SIN PORTADA") {
		t.Fatalf("portada debe mostrar placeholder mientras carga la miniatura:\n%s", view)
	}
	updateModel(t, m, artCmd())
	if got := m.remoteArt["youtube_music:r1"]; got != "/tmp/r1.jpg" {
		t.Fatalf("portada remota = %q", got)
	}
	if renderer.lastKey != "file:/tmp/r1.jpg" {
		t.Fatalf("renderer no usó la miniatura remota: %q (calls=%d)", renderer.lastKey, renderer.renderCalls)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "PORTADA") {
		t.Fatalf("vista sin marco de portada:\n%s", view)
	}

	// Fallo de miniatura: se ignora en silencio y la pista sigue sonando.
	m.remoteResults[1].ArtworkURL = "https://example.invalid/r2.jpg"
	remote.artErr = errors.New("HTTP 404 miniatura")
	updateModel(t, m, keyRune('y'))
	updateModel(t, m, keySpecial(tea.KeyEscape))
	updateModel(t, m, keyRune('j'))
	playCmd = updateModel(t, m, keySpecial(tea.KeyEnter))
	artCmd = updateModel(t, m, playCmd())
	if artCmd == nil {
		t.Fatal("la pista con ArtworkURL debe lanzar comando de miniatura aunque falle")
	}
	statusBefore := m.status
	updateModel(t, m, artCmd())
	if got := m.remoteArt["youtube_music:r2"]; got != "" {
		t.Fatalf("miniatura fallida no debe cachearse: %q", got)
	}
	if m.statusErr || m.status != statusBefore || m.remoteErr != nil {
		t.Fatalf("fallo de miniatura no debe ensuciar el estado: status=%q err=%v remoteErr=%v", m.status, m.statusErr, m.remoteErr)
	}
	if renderer.lastKey == "file:https://example.invalid/r2.jpg" {
		t.Fatalf("renderer no debe recibir una miniatura fallida: %q", renderer.lastKey)
	}

	// El fallback de portada no debe desbordar ni encimar texto en ventanas
	// estrechas (<76 / <48 columnas) tras fallar la miniatura.
	for _, sz := range [][2]int{{76, 24}, {75, 20}, {47, 11}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) > sz[1] {
			t.Errorf("portada fallback %dx%d: %d líneas superan altura", sz[0], sz[1], len(lines))
		}
		for i, ln := range lines {
			if w := ansi.StringWidth(ln); w > sz[0] {
				t.Errorf("portada fallback %dx%d línea %d: ancho %d > %d", sz[0], sz[1], i, w, sz[0])
			}
		}
	}
}

func TestRemoteArtworkRealRendererCropsBarsExactCellsTrueColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 12; x++ {
			img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
		}
	}
	content := color.RGBA{30, 140, 220, 255}
	for y := 3; y < 9; y++ {
		for x := 0; x < 12; x++ {
			img.SetRGBA(x, y, content)
		}
	}
	path := filepath.Join(t.TempDir(), "yt-thumb.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	m := &Model{
		renderer:  artwork.NewRenderer(),
		remoteArt: map[string]string{"youtube_music:r1": path},
	}
	track := library.Track{ID: "youtube_music:r1"}
	const cols, rows = 6, 3
	lines := m.renderArtwork(track, true, cols, rows)
	if len(lines) != rows {
		t.Fatalf("renderArtwork filas = %d, quiero %d", len(lines), rows)
	}
	for i, line := range lines {
		if got := strings.Count(line, artwork.UpperHalfBlock); got != cols {
			t.Errorf("fila %d: %d half-blocks, quiero %d exactas", i, got, cols)
		}
		if strings.Contains(line, "38;2;0;0;0") || strings.Contains(line, "48;2;0;0;0") {
			t.Errorf("fila %d conserva barras negras: %q", i, line)
		}
		if !strings.Contains(line, "38;2;30;140;220") || !strings.Contains(line, "48;2;30;140;220") {
			t.Errorf("fila %d no usa TrueColor del contenido: %q", i, line)
		}
	}
}

func TestRemoteResolveCancellationIsSilent(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	m := newTestModel(Deps{
		Player:     &fakeStreamPlayer{},
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
	})
	m.setInfo("Sonando: local")
	m.remoteResolving = true
	cancelErr := fmt.Errorf("audio: reproducción remota cancelada: %w", context.Canceled)
	_ = updateModel(t, m, remoteResolveMsg{err: cancelErr})
	if m.remoteResolving || m.remoteErr != nil || m.statusErr || m.status != "Sonando: local" {
		t.Fatalf("cancelación remota no debe mostrarse como error: resolving=%v remoteErr=%v status=%q err=%v",
			m.remoteResolving, m.remoteErr, m.status, m.statusErr)
	}
}

func TestRemotePanelDegradesWithoutArtworkAndSmallTerminals(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	remote := &fakeRemote{extractor: config.DefaultYTMusicExtractor, results: fakeRemoteResults()}
	m := newTestModel(Deps{
		Player:     &fakeStreamPlayer{},
		Renderer:   &fakeRenderer{},
		Config:     cfg,
		LibraryDir: t.TempDir(),
		AddonsDir:  t.TempDir(),
		Remote:     remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "banda")
	updateModel(t, m, updateModelRaw(updateModel(t, m, keySpecial(tea.KeyEnter))))
	if !m.remoteOpen || len(m.remoteResults) != 3 {
		t.Fatalf("panel remoto no abrió con resultados: open=%v results=%d", m.remoteOpen, len(m.remoteResults))
	}
	sizes := [][2]int{{1, 1}, {20, 5}, {47, 11}, {48, 12}, {60, 16}, {75, 20}, {76, 12}, {80, 24}, {90, 24}, {100, 30}, {120, 40}}
	for _, sz := range sizes {
		updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View().Content
		if view == "" {
			t.Fatalf("remoto %dx%d: contenido vacío", sz[0], sz[1])
		}
		lines := strings.Split(view, "\n")
		if len(lines) > sz[1] {
			t.Errorf("remoto %dx%d: %d líneas superan altura", sz[0], sz[1], len(lines))
		}
		for i, ln := range lines {
			if w := ansi.StringWidth(ln); w > sz[0] {
				t.Errorf("remoto %dx%d línea %d: ancho %d > %d", sz[0], sz[1], i, w, sz[0])
			}
		}
		if strings.Contains(ansi.Strip(view), "PORTADA") {
			t.Errorf("remoto %dx%d no debe dibujar la portada encima", sz[0], sz[1])
		}
	}

	// Ratón: clic en resultado selecciona, doble clic reproduce; clic en búsqueda edita.
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	row := hitOf(t, m, hitRemoteRow, 2)
	if cmd := clickHit(t, m, row); cmd != nil {
		t.Fatal("clic simple en resultado remoto no debe reproducir")
	}
	if m.remoteCursor != 2 {
		t.Fatalf("clic en fila remota: cursor=%d", m.remoteCursor)
	}
	row = hitOf(t, m, hitRemoteRow, 2)
	playCmd := clickHit(t, m, row)
	if playCmd == nil || !m.remoteResolving {
		t.Fatalf("doble clic remoto debe reproducir: cmd=%v resolving=%v", playCmd != nil, m.remoteResolving)
	}
	updateModel(t, m, playCmd())
	if m.remoteOpen {
		t.Fatal("doble clic exitoso debe cerrar el panel remoto")
	}

	updateModel(t, m, keyRune('y'))
	_ = m.View()
	search := hitOf(t, m, hitRemoteSearch, 0)
	clickHit(t, m, search)
	if !m.remoteTyping {
		t.Fatal("clic en búsqueda remota debe activar edición")
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.remoteTyping || !m.remoteOpen {
		t.Fatalf("Esc en edición remota: typing=%v open=%v", m.remoteTyping, m.remoteOpen)
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.remoteOpen {
		t.Fatal("segundo Esc debe cerrar búsqueda remota")
	}
}
