package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

// Hits propios de Sesión 10. Se mantienen fuera de mouse.go para no alterar
// los hitKind existentes ni sus valores.
const (
	hitExtraBase hitKind = 100 + iota
	hitDownloadButton
	hitFavoriteButton
	hitReloadButton
	hitReloadHeader
	hitFavoritesPlay
	hitRepeatButton
	hitSettingsDiscord
)

func init() {
	// La guía de Ajustes vive en settings.go (intacto); añadimos aquí los
	// controles nuevos sin modificar ese archivo.
	settingsGuideSegments = append(settingsGuideSegments,
		"d:descargar",
		"f:favorito",
		"r:recargar",
		"v:favoritos",
		"l:bucle",
	)
}

// toggleRepeatOneCmd alterna la repetición de la canción actual. Funciona
// tanto con pistas locales como con streams remotos porque el modo vive en el
// motor de audio.
func (m *Model) toggleRepeatOneCmd() tea.Cmd {
	if m.player == nil {
		return nil
	}
	rp, ok := m.player.(audio.RepeatOnePlayer)
	if !ok {
		m.setWarning("este reproductor no permite repetir una canción")
		return nil
	}
	want := !m.RepeatOne()
	m.cfg.RepeatOne = want
	m.snap.RepeatOne = want
	if want {
		m.setInfo("Repetir canción: ON")
	} else {
		m.setInfo("Repetir canción: OFF")
	}
	return func() tea.Msg {
		if err := rp.SetRepeatOne(want); err != nil {
			return playerErrMsg{err: err}
		}
		return nil
	}
}

const downloadTimeout = 10*time.Minute + 30*time.Second

type downloadMsg struct {
	ref  source.TrackRef
	path string
	err  error
}

type remotePrefetchMsg struct {
	err error
}

// --- Favoritos ---

func favoriteToRef(f config.Favorite) source.TrackRef {
	return source.TrackRef{
		Source:     source.KindYouTubeMusic,
		ID:         cleanFavoriteID(f.ID),
		Title:      f.Title,
		Artist:     f.Artist,
		Duration:   f.Duration,
		ArtworkURL: f.Thumbnail,
		WebURL:     f.URL,
	}
}

func refToFavorite(ref source.TrackRef) config.Favorite {
	return config.Favorite{
		ID:        strings.TrimSpace(ref.ID),
		Title:     strings.TrimSpace(ref.Title),
		Artist:    strings.TrimSpace(ref.Artist),
		Duration:  ref.Duration,
		Thumbnail: strings.TrimSpace(ref.ArtworkURL),
		URL:       strings.TrimSpace(ref.WebURL),
	}
}

func cleanFavoriteID(id string) string {
	id = strings.TrimSpace(id)
	return strings.TrimPrefix(id, string(source.KindYouTubeMusic)+":")
}

func (m *Model) favoriteRefs() []source.TrackRef {
	refs := make([]source.TrackRef, 0, len(m.favorites))
	for _, f := range m.favorites {
		if strings.TrimSpace(f.ID) == "" {
			continue
		}
		refs = append(refs, favoriteToRef(f))
	}
	return refs
}

func (m *Model) favoriteIndex(id string) int {
	id = cleanFavoriteID(id)
	for i, f := range m.favorites {
		if cleanFavoriteID(f.ID) == id {
			return i
		}
	}
	return -1
}

func (m *Model) isFavorite(id string) bool {
	return m.favoriteIndex(id) >= 0
}

func (m *Model) saveFavorites(favorites []config.Favorite) error {
	if m.favoritesPath != "" {
		return config.SaveFavoritesFile(m.favoritesPath, favorites)
	}
	return config.SaveFavorites(favorites)
}

func (m *Model) toggleFavoriteRef(ref source.TrackRef) {
	if strings.TrimSpace(ref.ID) == "" {
		m.setError(errors.New("pista remota sin id para favoritos"))
		return
	}
	next := append([]config.Favorite(nil), m.favorites...)
	idx := -1
	for i, f := range next {
		if cleanFavoriteID(f.ID) == cleanFavoriteID(ref.ID) {
			idx = i
			break
		}
	}
	added := idx < 0
	if added {
		next = append(next, refToFavorite(ref))
	} else {
		next = append(next[:idx], next[idx+1:]...)
	}
	if err := m.saveFavorites(next); err != nil {
		m.setError(fmt.Errorf("Error al guardar favoritos: %w", err))
		return
	}
	m.favorites = next
	title := strings.TrimSpace(ref.Title)
	if title == "" {
		title = ref.ID
	}
	if added {
		m.setInfo("★ Favorito añadido: " + title)
	} else {
		m.setInfo("Favorito quitado: " + title)
	}
	if m.remoteFavCursor >= len(m.favorites) && m.remoteFavCursor > 0 {
		m.remoteFavCursor = len(m.favorites) - 1
	}
}

func (m *Model) toggleFavoriteSelected() {
	if ref, ok := m.selectedOrActiveRemoteRef(); ok {
		m.toggleFavoriteRef(ref)
		return
	}
	m.setInfo("no hay pista de YouTube Music activa o seleccionada")
}

// selectedOrActiveRemoteRef devuelve la pista remota seleccionada en el panel
// (resultado o favorito) o, si el panel no está abierto, la pista remota activa.
func (m *Model) selectedOrActiveRemoteRef() (source.TrackRef, bool) {
	if m.remoteOpen {
		if m.remoteFavView {
			refs := m.favoriteRefs()
			if len(refs) > 0 {
				idx := clampInt(m.remoteFavCursor, 0, len(refs)-1)
				return refs[idx], true
			}
		} else if len(m.remoteResults) > 0 {
			idx := clampInt(m.remoteCursor, 0, len(m.remoteResults)-1)
			return m.remoteResults[idx], true
		}
	}
	snap := m.currentSnapshot()
	if !snap.HasTrack {
		return source.TrackRef{}, false
	}
	return m.remoteRefForTrack(snap.Track)
}

func (m *Model) remoteRefForTrack(track library.Track) (source.TrackRef, bool) {
	id := strings.TrimSpace(track.ID)
	if !strings.HasPrefix(id, string(source.KindYouTubeMusic)+":") {
		return source.TrackRef{}, false
	}
	id = cleanFavoriteID(id)
	if id == "" {
		return source.TrackRef{}, false
	}
	if idx := m.favoriteIndex(id); idx >= 0 {
		return favoriteToRef(m.favorites[idx]), true
	}
	for _, ref := range m.remoteResults {
		if cleanFavoriteID(ref.ID) == id {
			return ref, true
		}
	}
	return source.TrackRef{
		Source:   source.KindYouTubeMusic,
		ID:       id,
		Title:    track.Title,
		Artist:   track.Artist,
		Duration: track.Duration,
		WebURL:   "https://music.youtube.com/watch?v=" + id,
	}, true
}

func (m *Model) moveFavoriteCursor(delta int) {
	n := len(m.favorites)
	if n == 0 {
		m.remoteFavCursor = 0
		return
	}
	m.remoteFavCursor = clampInt(m.remoteFavCursor+delta, 0, n-1)
}

func (m *Model) moveFavoriteTo(pos int) {
	n := len(m.favorites)
	if n == 0 {
		m.remoteFavCursor = 0
		return
	}
	m.remoteFavCursor = clampInt(pos, 0, n-1)
}

func (m *Model) playFavoritesCmd(start int) tea.Cmd {
	if m.remoteResolving {
		return nil
	}
	if !m.activeRemote() {
		m.setInfo("YouTube Music no disponible")
		return nil
	}
	if m.player == nil {
		m.setInfo("reproductor no disponible")
		return nil
	}
	refs := m.favoriteRefs()
	if len(refs) == 0 {
		m.setInfo("sin favoritos guardados")
		return nil
	}
	idx := clampInt(start, 0, len(refs)-1)
	m.remoteResolving = true
	m.remoteErr = nil
	return remotePlayQueueCmd(m.player, m.remote, refs, idx)
}

type remotePrefetcher interface {
	RegisterStream(track library.Track, info source.StreamInfo) error
}

func remotePlayQueueCmd(p audio.Player, remote RemoteService, refs []source.TrackRef, index int) tea.Cmd {
	refsCopy := append([]source.TrackRef(nil), refs...)
	return func() tea.Msg {
		if p == nil || remote == nil {
			return remoteResolveMsg{err: errors.New("audio: reproducción remota no disponible")}
		}
		if index < 0 || index >= len(refsCopy) {
			return remoteResolveMsg{err: errors.New("audio: índice de favoritos inválido")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), remotePlayTimeout)
		defer cancel()
		first := refsCopy[index]
		info, err := remote.Resolve(ctx, first)
		if err != nil {
			return remoteResolveMsg{err: audio.NormalizeStreamError(err)}
		}
		queue := make([]library.Track, len(refsCopy))
		for i, ref := range refsCopy {
			queue[i] = trackFromRef(ref)
		}
		track := queue[index]
		if sqp, ok := p.(audio.StreamQueuePlayer); ok {
			if err := sqp.PlayStreamQueue(ctx, queue, index, info); err != nil {
				return remoteResolveMsg{err: audio.NormalizeStreamError(err)}
			}
		} else {
			sp, ok := p.(audio.StreamPlayer)
			if !ok {
				return remoteResolveMsg{err: errors.New("audio: el reproductor no soporta streams remotos")}
			}
			if err := p.SetQueue(queue); err != nil {
				return remoteResolveMsg{err: err}
			}
			if err := sp.PlayStream(ctx, track, info); err != nil {
				return remoteResolveMsg{err: audio.NormalizeStreamError(err)}
			}
		}
		return remoteResolveMsg{
			track:         track,
			ref:           first,
			playlistRefs:  refsCopy,
			playlistIndex: index,
		}
	}
}

func remotePrefetchCmd(p audio.Player, remote RemoteService, refs []source.TrackRef) tea.Cmd {
	registrar, ok := p.(remotePrefetcher)
	if !ok || remote == nil || len(refs) == 0 {
		return nil
	}
	rest := make([]source.TrackRef, 0, len(refs))
	for _, ref := range refs {
		if strings.TrimSpace(ref.ID) != "" {
			rest = append(rest, ref)
		}
	}
	if len(rest) == 0 {
		return nil
	}
	return func() tea.Msg {
		var firstErr error
		var firstRef source.TrackRef
		for _, ref := range rest {
			ctx, cancel := context.WithTimeout(context.Background(), remotePlayTimeout)
			info, err := remote.Resolve(ctx, ref)
			cancel()
			if err != nil {
				if firstErr == nil {
					firstErr = audio.NormalizeStreamError(err)
					firstRef = ref
				}
				continue
			}
			if err := registrar.RegisterStream(trackFromRef(ref), info); err != nil && firstErr == nil {
				firstErr = err
				firstRef = ref
			}
		}
		if firstErr != nil {
			return remotePrefetchMsg{err: fmt.Errorf("no se pudo precargar %q: %w", prefetchLabel(firstRef), firstErr)}
		}
		return remotePrefetchMsg{}
	}
}

func prefetchLabel(ref source.TrackRef) string {
	if t := strings.TrimSpace(ref.Title); t != "" {
		return t
	}
	if id := strings.TrimSpace(ref.ID); id != "" {
		return id
	}
	return "pista remota"
}

// --- Descarga ---

type remoteDownloader interface {
	Download(ctx context.Context, ref source.TrackRef, destDir string) (string, error)
}

func (m *Model) effectiveDownloadDir() (string, error) {
	if strings.TrimSpace(m.downloadDir) != "" {
		return m.downloadDir, nil
	}
	dir, err := config.DownloadsDir()
	if err != nil {
		return "", err
	}
	m.downloadDir = dir
	return m.downloadDir, nil
}

func (m *Model) downloadSelectedRemoteCmd() tea.Cmd {
	ref, ok := m.selectedOrActiveRemoteRef()
	if !ok {
		m.setInfo("no hay pista de YouTube Music activa o seleccionada para descargar")
		return nil
	}
	if m.remote == nil {
		m.setInfo("YouTube Music no disponible para descargar")
		return nil
	}
	downloader, ok := m.remote.(remoteDownloader)
	if !ok {
		m.setError(errors.New("descarga no disponible en esta fuente remota"))
		return nil
	}
	if m.downloading {
		m.setInfo("Descargando: ya hay una descarga en curso")
		return nil
	}
	destDir, err := m.effectiveDownloadDir()
	if err != nil {
		m.setError(fmt.Errorf("Error al resolver carpeta de descargas: %w", err))
		return nil
	}
	m.downloading = true
	m.setInfo("Descargando: " + prefetchLabel(ref))
	refCopy := ref
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
		defer cancel()
		path, err := downloader.Download(ctx, refCopy, destDir)
		return downloadMsg{ref: refCopy, path: path, err: err}
	}
}

func (m *Model) onDownloadDone(msg downloadMsg) tea.Cmd {
	m.downloading = false
	if msg.err != nil {
		m.setError(fmt.Errorf("Error al descargar %q: %w", prefetchLabel(msg.ref), msg.err))
		return nil
	}
	name := filepath.Base(msg.path)
	if strings.TrimSpace(name) == "" || name == "." {
		name = prefetchLabel(msg.ref)
	}
	m.setInfo("Descargada: " + name)
	scanner := m.ensureScanner()
	if scanner == nil {
		return nil
	}
	if m.reloading {
		m.reloadPending = true
		return nil
	}
	m.reloading = true
	return scanReloadCmd(scanner)
}

// --- Recarga local en segundo plano ---

func scanReloadCmd(scanner library.LibraryScanner) tea.Cmd {
	return func() tea.Msg {
		tracks, err := scanner.Scan(context.Background())
		return libraryLoadedMsg{tracks: tracks, err: err, reload: true}
	}
}

func (m *Model) ensureScanner() library.LibraryScanner {
	if m.scanner == nil && m.scannerFactory != nil && m.libraryDir != "" {
		m.scanner = m.scannerFactory(m.libraryDir)
	}
	return m.scanner
}

func (m *Model) startLocalReload() tea.Cmd {
	scanner := m.ensureScanner()
	if scanner == nil {
		m.setWarning("escáner de biblioteca no disponible")
		return nil
	}
	if m.reloading {
		m.setInfo("Recargando biblioteca…")
		return nil
	}
	m.reloading = true
	m.setInfo("Recargando biblioteca…")
	return scanReloadCmd(scanner)
}

// --- Clics extra (sin tocar mouse.go) ---

func (m *Model) handleExtraMouseClick(z hitZone) (tea.Cmd, bool) {
	switch z.kind {
	case hitDownloadButton:
		return m.downloadSelectedRemoteCmd(), true
	case hitFavoriteButton:
		m.toggleFavoriteSelected()
		return nil, true
	case hitReloadButton, hitReloadHeader:
		return m.startLocalReload(), true
	case hitFavoritesPlay:
		if m.remoteOpen && m.remoteFavView {
			return m.playFavoritesCmd(0), true
		}
		return nil, true
	case hitRepeatButton:
		return m.toggleRepeatOneCmd(), true
	case hitSettingsDiscord:
		if m.settingsOpen {
			m.settingsCursor = settingsDiscordIndex
			m.toggleSettingsDiscord()
		}
		return nil, true
	case hitRemoteRow:
		if m.remoteOpen && m.remoteFavView {
			m.moveFavoriteTo(z.index)
			if m.registerRowClick(z) {
				return m.playFavoritesCmd(m.remoteFavCursor), true
			}
			return nil, true
		}
	}
	return nil, false
}
