package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

// applyCmdTree ejecuta un comando y sus BatchMsg recursivamente, aplicando cada
// mensaje al modelo.
func applyCmdTree(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			applyCmdTree(t, m, sub)
		}
		return
	}
	next := updateModel(t, m, msg)
	applyCmdTree(t, m, next)
}

type fakeQueueStreamPlayer struct {
	fakePlayer
	lastInfo   source.StreamInfo
	queue      []library.Track
	queueIdx   int
	registered map[string]source.StreamInfo
	queuePlays int
}

func (f *fakeQueueStreamPlayer) PlayStream(ctx context.Context, t library.Track, info source.StreamInfo) error {
	f.calls = append(f.calls, "stream:"+t.ID)
	f.lastInfo = info
	f.snap.Track = t
	f.snap.HasTrack = true
	f.snap.State = audio.StatePlaying
	return nil
}

func (f *fakeQueueStreamPlayer) PlayStreamQueue(ctx context.Context, queue []library.Track, index int, info source.StreamInfo) error {
	f.queuePlays++
	f.calls = append(f.calls, fmt.Sprintf("queueplay:%d/%d", index, len(queue)))
	f.queue = append([]library.Track(nil), queue...)
	f.queueIdx = index
	f.lastInfo = info
	f.snap.Queue = append([]library.Track(nil), queue...)
	f.snap.QueueIndex = index
	if index >= 0 && index < len(queue) {
		f.snap.Track = queue[index]
		f.snap.HasTrack = true
		f.snap.State = audio.StatePlaying
	}
	return nil
}

func (f *fakeQueueStreamPlayer) RegisterStream(track library.Track, info source.StreamInfo) error {
	if f.registered == nil {
		f.registered = make(map[string]source.StreamInfo)
	}
	f.registered[track.ID] = info
	return nil
}

func TestFavoritesPersistViewPlayQueuesAllAndPrefetch(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	player := &fakeQueueStreamPlayer{}
	remote := &fakeRemote{
		extractor: config.DefaultYTMusicExtractor,
		results:   fakeRemoteResults(),
		artPath:   filepath.Join(t.TempDir(), "r1.jpg"),
	}
	favPath := filepath.Join(t.TempDir(), "favorites.json")
	m := newTestModel(Deps{
		Player:        player,
		Renderer:      &fakeRenderer{},
		Config:        cfg,
		LibraryDir:    t.TempDir(),
		AddonsDir:     t.TempDir(),
		FavoritesPath: favPath,
		Remote:        remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})

	// Añadir dos favoritas con f desde la búsqueda remota.
	updateModel(t, m, keyRune('y'))
	typeText(t, m, "banda")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	if len(m.remoteResults) != 3 || m.remoteTyping {
		t.Fatalf("resultados remotos = %d typing=%v", len(m.remoteResults), m.remoteTyping)
	}
	updateModel(t, m, keyRune('f'))
	updateModel(t, m, keyRune('j'))
	updateModel(t, m, keyRune('f'))
	if len(m.Favorites()) != 2 {
		t.Fatalf("favoritas = %+v", m.Favorites())
	}
	saved, err := config.LoadFavoritesFile(favPath)
	if err != nil {
		t.Fatalf("cargar favorites.json: %v", err)
	}
	if len(saved) != 2 || saved[0].ID != "r1" || saved[1].ID != "r2" ||
		saved[0].Title != "Remota Uno" || saved[0].Artist != "Banda R" ||
		saved[0].Duration != 3*time.Minute || saved[0].URL != "" {
		t.Fatalf("favorites.json = %+v", saved)
	}

	// Vista virtual Favoritos con botón Play.
	updateModel(t, m, keyRune('v'))
	if !m.remoteFavView {
		t.Fatal("v debe abrir la vista Favoritos")
	}
	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"★ Favoritos (2)", "▶ Play Favoritos (2)", "Remota Uno", "Remota Dos"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("vista Favoritos sin %q:\n%s", want, plain)
		}
	}
	wantAlbum, wantTrack := m.SelectedAlbum(), m.SelectedTrackID()
	z := hitOf(t, m, hitFavoritesPlay, 0)
	playCmd := clickHit(t, m, z)
	if playCmd == nil || !m.remoteResolving {
		t.Fatalf("clic en Play Favoritos: cmd=%v resolving=%v", playCmd != nil, m.remoteResolving)
	}
	// El comando de reproducción encola toda la lista y deja el resto
	// precargado para la auto-avanzada.
	applyCmdTree(t, m, playCmd)
	if player.queuePlays != 1 || len(player.queue) != 2 || player.queueIdx != 0 {
		t.Fatalf("Play Favoritos no encoló todo: plays=%d queue=%d idx=%d calls=%v",
			player.queuePlays, len(player.queue), player.queueIdx, player.calls)
	}
	if player.queue[0].ID != "youtube_music:r1" || player.queue[1].ID != "youtube_music:r2" {
		t.Fatalf("cola remota = %+v", player.queue)
	}
	if len(player.registered) != 1 {
		t.Fatalf("precarga registrada = %d, quiero 1 (%v)", len(player.registered), player.registered)
	}
	if _, ok := player.registered["youtube_music:r2"]; !ok {
		t.Fatalf("precarga no registró r2: %v", player.registered)
	}
	if !strings.Contains(m.status, "Sonando: Remota Uno") || m.remoteOpen {
		t.Fatalf("estado/cierre tras Play Favoritos: status=%q open=%v", m.status, m.remoteOpen)
	}
	if m.SelectedAlbum() != wantAlbum || m.SelectedTrackID() != wantTrack {
		t.Fatalf("Play Favoritos alteró la selección local: %q/%q (quiero %q/%q)",
			m.SelectedAlbum(), m.SelectedTrackID(), wantAlbum, wantTrack)
	}

	// Quitar una favorita con f en la vista Favoritos y persistir.
	updateModel(t, m, keyRune('y'))
	updateModel(t, m, keySpecial(tea.KeyEscape))
	updateModel(t, m, keyRune('v'))
	updateModel(t, m, keyRune('f'))
	saved, err = config.LoadFavoritesFile(favPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].ID != "r2" {
		t.Fatalf("favorites.json tras quitar = %+v", saved)
	}
	if m.isFavorite("r1") || !m.isFavorite("r2") {
		t.Fatalf("estado de favoritos inconsistente: %+v", m.Favorites())
	}

	// El botón ★ de la barra de transporte añade de nuevo la pista remota activa.
	updateModel(t, m, keySpecial(tea.KeyEscape))
	m.View()
	favBtn := hitOf(t, m, hitFavoriteButton, 0)
	clickHit(t, m, favBtn)
	if !m.isFavorite("r1") || !m.isFavorite("r2") || len(m.Favorites()) != 2 {
		t.Fatalf("botón ★ no añadió la pista activa: %+v", m.Favorites())
	}
}

func TestFavoritesKeyOpensViewFromMainAndQueue(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = false // ver la lista no depende de YouTube Music activo
	m := newTestModel(Deps{
		Player:        &fakePlayer{},
		Renderer:      &fakeRenderer{},
		Config:        cfg,
		LibraryDir:    t.TempDir(),
		FavoritesPath: filepath.Join(t.TempDir(), "favorites.json"),
		Favorites: []config.Favorite{
			{ID: "r1", Title: "Remota Uno", Artist: "Banda R", Duration: 3 * time.Minute},
		},
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: sampleTracks()})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})

	// v desde la vista principal abre directamente Favoritos.
	updateModel(t, m, keyRune('v'))
	if !m.remoteOpen || !m.remoteFavView || m.remoteTyping {
		t.Fatalf("v global no abrió Favoritos: open=%v fav=%v typing=%v", m.remoteOpen, m.remoteFavView, m.remoteTyping)
	}
	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"★ Favoritos (1)", "▶ Play Favoritos (1)", "Remota Uno"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("vista Favoritos desde v global sin %q:\n%s", want, plain)
		}
	}
	// v de nuevo vuelve al panel de búsqueda; Esc lo cierra.
	updateModel(t, m, keyRune('v'))
	if !m.remoteOpen || m.remoteFavView || m.remoteTyping {
		t.Fatalf("segunda v no volvió al panel remoto: open=%v fav=%v typing=%v", m.remoteOpen, m.remoteFavView, m.remoteTyping)
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.remoteOpen {
		t.Fatal("Esc no cerró el panel remoto")
	}

	// v también abre Favoritos desde la cola.
	updateModel(t, m, keyRune('q'))
	if !m.queueOpen {
		t.Fatal("q no abrió la cola")
	}
	updateModel(t, m, keyRune('v'))
	if m.queueOpen || !m.remoteOpen || !m.remoteFavView {
		t.Fatalf("v en cola no abrió Favoritos: queue=%v open=%v fav=%v", m.queueOpen, m.remoteOpen, m.remoteFavView)
	}
}

type fakeDownloadRemote struct {
	*fakeRemote
	downloadCalls int
	destDir       string
	ref           source.TrackRef
	path          string
	err           error
	onDownload    func(destDir string) (string, error)
}

func (f *fakeDownloadRemote) Download(ctx context.Context, ref source.TrackRef, destDir string) (string, error) {
	f.downloadCalls++
	f.ref = ref
	f.destDir = destDir
	if _, ok := ctx.Deadline(); !ok {
		return "", errors.New("descarga sin deadline")
	}
	if f.onDownload != nil {
		return f.onDownload(destDir)
	}
	if f.err != nil {
		return "", f.err
	}
	return f.path, nil
}

func writeDummyTrack(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("audio falso"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadBackgroundStatusAndRefreshesLibrary(t *testing.T) {
	cfg := config.Default()
	cfg.YTMusicEnabled = true
	musicDir := t.TempDir()
	writeDummyTrack(t, filepath.Join(musicDir, "Vieja", "01.mp3"))
	scanner := library.NewScanner(musicDir)
	initial, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(musicDir, "Downloads")
	remote := &fakeDownloadRemote{fakeRemote: &fakeRemote{
		extractor: config.DefaultYTMusicExtractor,
		results:   fakeRemoteResults(),
	}}
	remote.onDownload = func(destDir string) (string, error) {
		if destDir != downloadDir {
			return "", fmt.Errorf("destino inesperado %q", destDir)
		}
		// El archivo aparece donde lo dejaría ytmusic.Download antes de que la
		// UI reciba downloadMsg.
		final := filepath.Join(destDir, "Remota Uno - Banda R.mp3")
		writeDummyTrack(t, final)
		return final, nil
	}
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		Track:    initial[0],
		HasTrack: true,
		State:    audio.StatePlaying,
	}
	m := newTestModel(Deps{
		Player:      player,
		Renderer:    &fakeRenderer{},
		Scanner:     scanner,
		Config:      cfg,
		LibraryDir:  musicDir,
		AddonsDir:   t.TempDir(),
		DownloadDir: downloadDir,
		Remote:      remote,
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: initial})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})

	updateModel(t, m, keyRune('y'))
	typeText(t, m, "banda")
	runRemoteCmdAndApply(t, m, updateModel(t, m, keySpecial(tea.KeyEnter)))
	updateModel(t, m, keyRune('j')) // selecciona r2
	dlCmd := updateModel(t, m, keyRune('d'))
	if dlCmd == nil || !m.downloading {
		t.Fatalf("d debe iniciar descarga asíncrona: cmd=%v downloading=%v open=%v typing=%v results=%d status=%q",
			dlCmd != nil, m.downloading, m.remoteOpen, m.remoteTyping, len(m.remoteResults), m.status)
	}
	if !strings.Contains(m.status, "Descargando") {
		t.Fatalf("estado de descarga = %q", m.status)
	}
	if remote.downloadCalls != 0 {
		t.Fatal("la descarga no debe ejecutarse dentro de Update (bloquearía Snapshot)")
	}
	// Mientras descarga, la UI/Snapshot siguen respondiendo.
	if snap := m.currentSnapshot(); !snap.HasTrack || snap.Track.ID != initial[0].ID {
		t.Fatalf("descarga alteró la reproducción activa: %+v", snap)
	}
	msg := dlCmd()
	reloadCmd := updateModel(t, m, msg)
	if m.downloading {
		t.Fatal("downloadMsg debe limpiar downloading")
	}
	if remote.downloadCalls != 1 || remote.destDir != downloadDir || remote.ref.ID != "r2" {
		t.Fatalf("descarga recibió ref=%+v dest=%q calls=%d", remote.ref, remote.destDir, remote.downloadCalls)
	}
	if !strings.Contains(m.status, "Descargada") || !strings.Contains(m.status, "Remota Uno") {
		t.Fatalf("estado tras descargar = %q", m.status)
	}
	if reloadCmd == nil || !m.reloading {
		t.Fatalf("descarga debe refrescar la biblioteca: cmd=%v reloading=%v", reloadCmd != nil, m.reloading)
	}
	beforeCalls := len(player.calls)
	applyCmdTree(t, m, reloadCmd)
	if m.reloading {
		t.Fatal("la recarga debe terminar")
	}
	found := false
	for _, tr := range m.tracks {
		if tr.Album == "Downloads" && strings.Contains(tr.Title, "Remota Uno") {
			found = true
		}
	}
	if !found {
		t.Fatalf("la recarga no añadió el archivo descargado: %+v", m.tracks)
	}
	if len(player.calls) != beforeCalls {
		t.Fatalf("la recarga detuvo/alteró la reproducción: %v", player.calls)
	}

	// Error de descarga: estado breve de error y sin tocar la biblioteca.
	remote.onDownload = nil
	remote.err = errors.New("yt-dlp no encontrado")
	errCmd := updateModel(t, m, keyRune('d'))
	if errCmd == nil {
		t.Fatal("d debe devolver comando de descarga")
	}
	if cmd := updateModel(t, m, errCmd()); cmd != nil {
		t.Fatal("una descarga fallida no debe lanzar recarga")
	}
	if m.downloading || !m.statusErr || !strings.Contains(m.status, "Error") {
		t.Fatalf("error de descarga no reflejado: downloading=%v statusErr=%v status=%q", m.downloading, m.statusErr, m.status)
	}

	// El botón ↓ de la barra de transporte también inicia la descarga.
	remote.err = nil
	remote.onDownload = func(destDir string) (string, error) {
		final := filepath.Join(destDir, "Remota Dos.mp3")
		writeDummyTrack(t, final)
		return final, nil
	}
	m.View()
	dlBtn := hitOf(t, m, hitDownloadButton, 0)
	btnCmd := clickHit(t, m, dlBtn)
	if btnCmd == nil || !m.downloading || m.statusErr {
		t.Fatalf("botón ↓ no inició descarga: cmd=%v downloading=%v status=%q", btnCmd != nil, m.downloading, m.status)
	}
	applyCmdTree(t, m, btnCmd)
	if m.downloading || m.reloading || !strings.Contains(m.status, "Descargada") {
		t.Fatalf("descarga por botón no terminó/refrescó: downloading=%v reloading=%v status=%q", m.downloading, m.reloading, m.status)
	}
}

func TestReloadLocalRescansDeletedAndAddedAndKeepsPlayback(t *testing.T) {
	root := t.TempDir()
	writeDummyTrack(t, filepath.Join(root, "Alpha", "01.mp3"))
	writeDummyTrack(t, filepath.Join(root, "Alpha", "02.mp3"))
	writeDummyTrack(t, filepath.Join(root, "Beta", "01.mp3"))
	scanner := library.NewScanner(root)
	initial, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	playing := initial[0]
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		Track:    playing,
		HasTrack: true,
		State:    audio.StatePlaying,
		Position: 10 * time.Second,
		Duration: 2 * time.Minute,
		Queue:    initial,
	}
	m := newTestModel(Deps{
		Player:     player,
		Renderer:   &fakeRenderer{},
		Scanner:    scanner,
		Config:     config.Default(),
		LibraryDir: root,
		AddonsDir:  t.TempDir(),
	})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: initial})
	updateModel(t, m, tea.WindowSizeMsg{Width: 130, Height: 40})
	m.focus = focusSongs
	m.selectedAlbum = "Alpha"
	m.albumCursor = 0
	alphaSongs := m.albumTracks["Alpha"]
	if len(alphaSongs) != 2 {
		t.Fatalf("pistas Alpha = %d", len(alphaSongs))
	}
	m.songCursor = 1
	selectedID := alphaSongs[1].ID

	// Borrar la pista seleccionada y añadir otra en el mismo álbum y un álbum nuevo.
	if err := os.Remove(filepath.Join(root, "Alpha", "02.mp3")); err != nil {
		t.Fatal(err)
	}
	writeDummyTrack(t, filepath.Join(root, "Alpha", "03.mp3"))
	writeDummyTrack(t, filepath.Join(root, "Gamma", "01.mp3"))

	reloadCmd := updateModel(t, m, keyRune('r'))
	if reloadCmd == nil || !m.reloading {
		t.Fatalf("r debe lanzar recarga asíncrona: cmd=%v reloading=%v", reloadCmd != nil, m.reloading)
	}
	if !strings.Contains(m.headerSummary(), "recargando") {
		t.Fatalf("resumen durante recarga = %q", m.headerSummary())
	}
	if len(player.calls) != 0 {
		t.Fatalf("recargar no debe enviar comandos al reproductor: %v", player.calls)
	}
	if snap := m.currentSnapshot(); snap.Track.ID != playing.ID || snap.State != audio.StatePlaying {
		t.Fatalf("recargar detuvo la reproducción activa: %+v", snap)
	}
	applyCmdTree(t, m, reloadCmd)
	if m.reloading {
		t.Fatal("la recarga debe finalizar")
	}
	if len(m.tracks) != 4 {
		t.Fatalf("pistas tras recargar = %d, quiero 4: %+v", len(m.tracks), m.tracks)
	}
	if m.selectedAlbum != "Alpha" {
		t.Fatalf("álbum seleccionado = %q, quiero Alpha", m.selectedAlbum)
	}
	songs := m.visibleSongs()
	if len(songs) != 2 || m.songCursor < 0 || m.songCursor >= len(songs) {
		t.Fatalf("índice de canción inseguro tras borrar: cursor=%d len=%d", m.songCursor, len(songs))
	}
	for _, tr := range songs {
		if tr.ID == selectedID {
			t.Fatalf("la pista borrada sigue visible: %+v", tr)
		}
	}
	hasGamma := false
	for _, a := range m.albumNames {
		if a == "Gamma" {
			hasGamma = true
		}
	}
	if !hasGamma {
		t.Fatalf("no se añadió el álbum nuevo: %v", m.albumNames)
	}
	if len(player.calls) != 0 || m.currentSnapshot().Track.ID != playing.ID {
		t.Fatalf("recargar alteró la reproducción: calls=%v snap=%+v", player.calls, m.currentSnapshot())
	}

	// Si desaparece el álbum seleccionado, el cursor queda en un índice válido.
	m.selectedAlbum = "Beta"
	for i, a := range m.filteredAlbums() {
		if a == "Beta" {
			m.albumCursor = i
		}
	}
	isalpha := m.albumTracks["Alpha"][0].ID
	if err := os.RemoveAll(filepath.Join(root, "Beta")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "Alpha", "01.mp3")); err != nil {
		t.Fatal(err)
	}
	_ = isalpha
	// Borrar TODOS los álbumes menos uno para forzar ajuste.
	writeDummyTrack(t, filepath.Join(root, "Delta", "01.mp3"))
	if err := os.RemoveAll(filepath.Join(root, "Alpha")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "Gamma")); err != nil {
		t.Fatal(err)
	}
	// También prueba el clic en la cabecera para recargar.
	m.View()
	z := hitOf(t, m, hitReloadHeader, 0)
	clickCmd := clickHit(t, m, z)
	if clickCmd == nil || !m.reloading {
		t.Fatalf("clic en cabecera debe recargar: cmd=%v reloading=%v", clickCmd != nil, m.reloading)
	}
	applyCmdTree(t, m, clickCmd)
	albums := m.filteredAlbums()
	if len(albums) != 1 || albums[0] != "Delta" {
		t.Fatalf("álbumes tras recargar = %v, quiero [Delta]", albums)
	}
	if m.selectedAlbum != "Delta" || m.albumCursor != 0 {
		t.Fatalf("selección insegura tras desaparecer Beta: album=%q cursor=%d", m.selectedAlbum, m.albumCursor)
	}
	if m.songCursor < 0 || m.songCursor >= len(m.visibleSongs()) {
		t.Fatalf("songCursor fuera de rango: %d (len=%d)", m.songCursor, len(m.visibleSongs()))
	}
	if len(player.calls) != 0 || m.currentSnapshot().Track.ID != playing.ID {
		t.Fatalf("la recarga por clic alteró la reproducción: calls=%v", player.calls)
	}

	// El botón ↻ de la barra de transporte también recarga en segundo plano.
	m.View()
	rlBtn := hitOf(t, m, hitReloadButton, 0)
	rlCmd := clickHit(t, m, rlBtn)
	if rlCmd == nil || !m.reloading {
		t.Fatalf("botón ↻ no inició recarga: cmd=%v reloading=%v", rlCmd != nil, m.reloading)
	}
	applyCmdTree(t, m, rlCmd)
	if m.reloading || m.selectedAlbum != "Delta" {
		t.Fatalf("recarga por botón: reloading=%v album=%q", m.reloading, m.selectedAlbum)
	}
	if len(player.calls) != 0 {
		t.Fatalf("la recarga por botón alteró la reproducción: %v", player.calls)
	}
}
