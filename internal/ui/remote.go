package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

// RemoteService agrupa las capacidades de la fuente remota que necesita la
// TUI: búsqueda, resolución de stream, miniaturas y limpieza de caché.
type RemoteService interface {
	source.Source
	ArtworkPath(ctx context.Context, ref source.TrackRef) (string, error)
	ClearCache() error
	Extractor() string
}

// RemoteFactory crea una fuente remota nueva al cambiar el extractor o la
// ubicación de ffmpeg desde Ajustes. main la usa para reconstruir YouTube
// Music sin acoplar la UI.
type RemoteFactory func(extractor, ffmpegPath string) RemoteService

const (
	remoteSearchTimeout  = 15 * time.Second
	remotePlayTimeout    = 45 * time.Second
	remoteArtworkTimeout = 12 * time.Second
	remoteSearchLimit    = 12
)

type remoteSearchMsg struct {
	query string
	res   source.SearchResult
	err   error
}

type remoteResolveMsg struct {
	track         library.Track
	ref           source.TrackRef
	err           error
	playlistRefs  []source.TrackRef
	playlistIndex int
}

type remoteArtMsg struct {
	trackID string
	path    string
	err     error
}

func (m *Model) effectiveExtractor() string {
	if e := strings.TrimSpace(m.cfg.YTMusicExtractor); e != "" {
		return e
	}
	return config.DefaultYTMusicExtractor
}

func (m *Model) activeRemote() bool {
	return m.cfg.YTMusicEnabled && m.remote != nil
}

func (m *Model) openRemoteSearch() {
	if !m.cfg.YTMusicEnabled {
		m.setInfo("YouTube Music desactivado · actívalo en Ajustes (o)")
		return
	}
	if m.remote == nil {
		m.setError(errors.New("YouTube Music no disponible · revisa el extractor en Ajustes (o)"))
		return
	}
	m.queueOpen = false
	m.settingsOpen = false
	m.searchActive = false
	m.remoteOpen = true
	m.remoteTyping = true
	m.remoteFavView = false
	m.remoteErr = nil
	m.clampCursors()
}

// openFavoritesView abre directamente la lista virtual de Favoritos desde la
// vista principal o la cola, sin pasar por la búsqueda remota. La lista puede
// verse aunque YouTube Music esté desactivado (reproducir pide activarlo).
func (m *Model) openFavoritesView() {
	m.queueOpen = false
	m.settingsOpen = false
	m.searchActive = false
	m.remoteOpen = true
	m.remoteTyping = false
	m.remoteFavView = true
	m.remoteErr = nil
	m.clampCursors()
}

func (m *Model) closeRemoteSearch() {
	m.remoteOpen = false
	m.remoteTyping = false
	m.remoteFavView = false
	m.remoteErr = nil
}

func (m *Model) triggerRemoteSearch() tea.Cmd {
	if !m.activeRemote() {
		if !m.cfg.YTMusicEnabled {
			m.setInfo("YouTube Music desactivado · actívalo en Ajustes (o)")
		} else {
			m.setError(errors.New("YouTube Music no disponible"))
		}
		return nil
	}
	query := strings.TrimSpace(m.remoteQuery)
	if query == "" {
		m.setInfo("escribe una búsqueda para YouTube Music")
		m.remoteTyping = true
		return nil
	}
	m.remoteQuery = query
	m.remoteTyping = false
	m.remoteLoading = true
	m.remoteErr = nil
	return remoteSearchCmd(m.remote, query)
}

func remoteSearchCmd(remote RemoteService, query string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSearchTimeout)
		defer cancel()
		res, err := remote.Search(ctx, source.SearchQuery{Text: query, Limit: remoteSearchLimit})
		return remoteSearchMsg{query: query, res: res, err: err}
	}
}

func (m *Model) handleRemoteKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	if m.remoteTyping {
		switch key {
		case "esc":
			m.remoteTyping = false
			return nil
		case "enter":
			return m.triggerRemoteSearch()
		case "backspace":
			m.remoteQuery = removeLastRune(m.remoteQuery)
			return nil
		case "ctrl+u":
			m.remoteQuery = ""
			return nil
		}
		text := msg.Key().Text
		if text == "" && key == "space" {
			text = " "
		}
		if text != "" && msg.Key().Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta) == 0 {
			text = strings.ReplaceAll(text, "\n", " ")
			text = strings.ReplaceAll(text, "\r", "")
			if text != "" {
				m.remoteQuery += text
			}
		}
		return nil
	}

	if m.remoteFavView {
		return m.handleRemoteFavoritesKey(key)
	}

	switch key {
	case "esc", "y", "q":
		m.closeRemoteSearch()
	case "/", "e", "i":
		m.remoteTyping = true
	case "r":
		return m.triggerRemoteSearch()
	case "v":
		m.remoteFavView = true
		m.remoteTyping = false
		m.remoteErr = nil
	case "f":
		if len(m.remoteResults) > 0 {
			idx := clampInt(m.remoteCursor, 0, len(m.remoteResults)-1)
			m.toggleFavoriteRef(m.remoteResults[idx])
		}
	case "d":
		return m.downloadSelectedRemoteCmd()
	case "l":
		return m.toggleRepeatOneCmd()
	case "p":
		return m.playFavoritesCmd(0)
	case "up", "k":
		m.moveRemoteCursor(-1)
	case "down", "j":
		m.moveRemoteCursor(1)
	case "pgup":
		m.moveRemoteCursor(-m.remotePageSize())
	case "pgdown":
		m.moveRemoteCursor(m.remotePageSize())
	case "home", "g":
		m.moveRemoteTo(0)
	case "end", "G":
		m.moveRemoteTo(len(m.remoteResults) - 1)
	case "enter":
		return m.playRemoteSelectionCmd()
	}
	return nil
}

func (m *Model) handleRemoteFavoritesKey(key string) tea.Cmd {
	switch key {
	case "esc", "y", "q":
		m.closeRemoteSearch()
	case "v", "/", "e", "i":
		m.remoteFavView = false
		m.remoteErr = nil
		if key == "/" || key == "e" || key == "i" {
			m.remoteTyping = true
		}
	case "up", "k":
		m.moveFavoriteCursor(-1)
	case "down", "j":
		m.moveFavoriteCursor(1)
	case "pgup":
		m.moveFavoriteCursor(-m.remotePageSize())
	case "pgdown":
		m.moveFavoriteCursor(m.remotePageSize())
	case "home", "g":
		m.moveFavoriteTo(0)
	case "end", "G":
		m.moveFavoriteTo(len(m.favorites) - 1)
	case "p":
		return m.playFavoritesCmd(0)
	case "enter":
		return m.playFavoritesCmd(m.remoteFavCursor)
	case "f":
		if len(m.favorites) > 0 {
			idx := clampInt(m.remoteFavCursor, 0, len(m.favorites)-1)
			m.toggleFavoriteRef(favoriteToRef(m.favorites[idx]))
		}
	case "d":
		return m.downloadSelectedRemoteCmd()
	case "l":
		return m.toggleRepeatOneCmd()
	}
	return nil
}

func (m *Model) moveRemoteCursor(delta int) {
	n := len(m.remoteResults)
	if n == 0 {
		m.remoteCursor = 0
		return
	}
	m.remoteCursor = clampInt(m.remoteCursor+delta, 0, n-1)
}

func (m *Model) moveRemoteTo(pos int) {
	n := len(m.remoteResults)
	if n == 0 {
		m.remoteCursor = 0
		return
	}
	m.remoteCursor = clampInt(pos, 0, n-1)
}

func (m *Model) remotePageSize() int {
	l := computeLayout(m.width, m.height, m.focus)
	if l.mode == layoutMinimal {
		return maxInt(1, l.height-2)
	}
	rows := panelListRows(l.transportY, true)
	if rows < 1 {
		rows = 1
	}
	return rows
}

func (m *Model) onRemoteSearch(msg remoteSearchMsg) {
	m.remoteLoading = false
	if !m.cfg.YTMusicEnabled {
		m.remoteResults = nil
		m.remoteCursor = 0
		return
	}
	if msg.query != "" {
		m.remoteQuery = msg.query
	}
	if msg.err != nil {
		m.remoteErr = msg.err
		m.remoteResults = nil
		m.remoteCursor = 0
		m.setError(msg.err)
		return
	}
	m.remoteErr = nil
	m.remoteResults = append([]source.TrackRef(nil), msg.res.Tracks...)
	m.remoteCursor = 0
	if len(m.remoteResults) == 0 {
		m.setInfo("YouTube Music: sin resultados")
	}
}

func trackFromRef(ref source.TrackRef) library.Track {
	title := strings.TrimSpace(ref.Title)
	if title == "" {
		title = strings.TrimSpace(ref.ID)
	}
	return library.Track{
		ID:       ref.Key(),
		Title:    title,
		Artist:   ref.Artist,
		Album:    ref.Album,
		Duration: ref.Duration,
	}
}

func (m *Model) playRemoteSelectionCmd() tea.Cmd {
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
	if len(m.remoteResults) == 0 {
		m.setInfo("sin resultados remotos")
		return nil
	}
	idx := clampInt(m.remoteCursor, 0, len(m.remoteResults)-1)
	m.remoteCursor = idx
	ref := m.remoteResults[idx]
	if strings.TrimSpace(ref.ID) == "" {
		m.setError(errors.New("pista remota sin id"))
		return nil
	}
	m.remoteResolving = true
	m.remoteErr = nil
	return remotePlayCmd(m.player, m.remote, ref)
}

func remotePlayCmd(p audio.Player, remote RemoteService, ref source.TrackRef) tea.Cmd {
	return func() tea.Msg {
		if p == nil || remote == nil {
			return remoteResolveMsg{err: errors.New("audio: reproducción remota no disponible")}
		}
		sp, ok := p.(audio.StreamPlayer)
		if !ok {
			return remoteResolveMsg{err: errors.New("audio: el reproductor no soporta streams remotos")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), remotePlayTimeout)
		defer cancel()
		info, err := remote.Resolve(ctx, ref)
		if err != nil {
			return remoteResolveMsg{err: audio.NormalizeStreamError(err)}
		}
		track := trackFromRef(ref)
		// PlayStream reemplaza la cola solo cuando el stream ya decodificó;
		// así un fallo remoto no altera la reproducción ni la cola local.
		if err := sp.PlayStream(ctx, track, info); err != nil {
			return remoteResolveMsg{err: audio.NormalizeStreamError(err)}
		}
		return remoteResolveMsg{track: track, ref: ref}
	}
}

// remoteArtCmd descarga la miniatura en segundo plano con su propio timeout,
// una vez que la pista ya empezó a sonar y la UI volvió a responder.
func remoteArtCmd(remote RemoteService, ref source.TrackRef) tea.Cmd {
	if remote == nil || strings.TrimSpace(ref.ArtworkURL) == "" {
		return nil
	}
	trackID := trackFromRef(ref).ID
	if trackID == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteArtworkTimeout)
		defer cancel()
		path, err := remote.ArtworkPath(ctx, ref)
		return remoteArtMsg{trackID: trackID, path: path, err: err}
	}
}

func (m *Model) onRemoteResolve(msg remoteResolveMsg) tea.Cmd {
	m.remoteResolving = false
	if msg.err != nil {
		msg.err = audio.NormalizeStreamError(msg.err)
		if errors.Is(msg.err, context.Canceled) {
			// El cambio de pista canceló la resolución en curso: no es un error.
			return nil
		}
		m.remoteErr = msg.err
		m.setError(msg.err)
		return nil
	}
	m.remoteErr = nil
	m.remoteOpen = false
	m.remoteTyping = false
	m.remoteFavView = false
	m.refreshSnapshot()
	m.setInfo("Sonando: " + trackTitle(msg.track))
	m.ensureArtwork()
	cmds := make([]tea.Cmd, 0, 2)
	if art := remoteArtCmd(m.remote, msg.ref); art != nil {
		cmds = append(cmds, art)
	}
	if len(msg.playlistRefs) > 0 {
		rest := make([]source.TrackRef, 0, len(msg.playlistRefs)-1)
		for i, ref := range msg.playlistRefs {
			if i == msg.playlistIndex {
				continue
			}
			rest = append(rest, ref)
		}
		if pref := remotePrefetchCmd(m.player, m.remote, rest); pref != nil {
			cmds = append(cmds, pref)
		}
	}
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	default:
		return tea.Batch(cmds...)
	}
}

func (m *Model) onRemoteArt(msg remoteArtMsg) {
	if msg.err != nil || msg.path == "" || msg.trackID == "" {
		return
	}
	if m.remoteArt == nil {
		m.remoteArt = make(map[string]string)
	}
	if m.remoteArt[msg.trackID] == msg.path {
		return
	}
	m.remoteArt[msg.trackID] = msg.path
	track, ok := m.artworkTrack()
	if !ok || track.ID != msg.trackID {
		return
	}
	m.artKey = ""
	m.ensureArtwork()
}

func (m *Model) remoteStatusText() string {
	switch {
	case m.remoteLoading:
		return "buscando…"
	case m.remoteResolving:
		return "resolviendo…"
	case m.remoteErr != nil:
		return "error"
	default:
		return ""
	}
}

// remoteErrorText resume en la UI los errores remotos más frecuentes sin
// ocultar el fallo: el error original sigue disponible en Model.remoteErr.
func remoteErrorText(err error) string {
	if err == nil {
		return ""
	}
	err = audio.NormalizeStreamError(err)
	lower := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, audio.ErrStreamExpired):
		return "stream caducado: vuelve a resolver la pista para obtener una URL nueva"
	case strings.Contains(err.Error(), "403"):
		return "acceso denegado (HTTP 403): el stream rechazó la petición; revisa el extractor o vuelve a resolver"
	case errors.Is(err, audio.ErrStreamUnsupported), errors.Is(err, source.ErrUnsupported):
		if missingFFmpegError(lower) {
			return "falta ffmpeg: instálalo en PATH o en %LocalAppData%\\Takt\\bin, o ajusta su ubicación en Ajustes, para WebM/M4A/AAC/Opus/HLS; o usa un extractor que entregue MP3/OGG/FLAC"
		}
		return "stream no soportado: el extractor solo entregó WebM/M4A/HLS; usa MP3/OGG/FLAC"
	case strings.Contains(lower, "caducad") || strings.Contains(lower, "expir"):
		return "stream caducado: vuelve a resolver la pista para obtener una URL nueva"
	default:
		return err.Error()
	}
}

func missingFFmpegError(lower string) bool {
	if !strings.Contains(lower, "ffmpeg") {
		return false
	}
	for _, marker := range []string{
		"no se encontró en path",
		"no se encontro en path",
		"no encontrado",
		"no está",
		"ausente",
		"executable file not found",
		"lookpath",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (m *Model) remoteEmptyText() string {
	switch {
	case m.remoteLoading:
		return "buscando en YouTube Music…"
	case m.remoteResolving:
		return "resolviendo stream…"
	case m.remoteErr != nil:
		return "error: " + remoteErrorText(m.remoteErr)
	case strings.TrimSpace(m.remoteQuery) == "" && len(m.remoteResults) == 0:
		return "escribe una búsqueda y pulsa Enter"
	case len(m.remoteResults) == 0:
		return "sin resultados"
	default:
		return ""
	}
}

func (m *Model) remoteErrorLine() string {
	if m.remoteErr == nil {
		return ""
	}
	return remoteErrorText(m.remoteErr)
}

func (m *Model) remoteTopRows(width, height int) int {
	if m.remoteErrorLine() != "" && maxInt(0, width-2) > 0 && panelListRows(height, true) > 0 {
		return 1
	}
	return 0
}
func (m *Model) renderRemotePanel(width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	favView := m.remoteFavView
	refs := m.remoteResults
	cursor := m.remoteCursor
	if favView {
		refs = m.favoriteRefs()
		cursor = m.remoteFavCursor
	}
	title := "♪ YouTube Music"
	if favView {
		title = fmt.Sprintf("★ Favoritos (%d)", len(refs))
	} else if st := m.remoteStatusText(); st != "" {
		title += " · " + st
	} else if len(refs) > 0 {
		title += fmt.Sprintf(" (%d)", len(refs))
	}
	contentW := maxInt(0, width-2)
	listH := panelListRows(height, true)
	var rows []rowKind
	rowsH := listH
	if errText := m.remoteErrorLine(); errText != "" && rowsH > 0 && contentW > 0 {
		rows = append(rows, rowKind{
			text:   rowWithPrefix("! ", errText, contentW),
			errRow: true,
		})
		rowsH--
	}
	if len(refs) > 0 && rowsH > 0 && contentW > 0 {
		start, end := windowRange(cursor, len(refs), rowsH)
		for i := start; i < end; i++ {
			ref := refs[i]
			marker := "  "
			if i == cursor {
				marker = "▸ "
			}
			playing := m.isPlayingTrack(trackFromRef(ref))
			flag := " "
			if playing {
				flag = "♪"
			}
			star := " "
			if favView || m.isFavorite(ref.ID) {
				star = "★"
			}
			prefix := marker + flag + star + fmt.Sprintf("%5s", formatTrackDuration(ref.Duration)) + " "
			label := strings.TrimSpace(ref.Title)
			if label == "" {
				label = ref.ID
			}
			if artist := strings.TrimSpace(ref.Artist); artist != "" {
				label += " - " + artist
			}
			rows = append(rows, rowKind{
				text:     rowWithPrefix(prefix, label, contentW),
				selected: i == cursor,
				accent:   playing,
			})
		}
	}
	var search *searchBox
	if favView {
		search = &searchBox{
			query:  fmt.Sprintf("▶ Play Favoritos (%d) · Enter/p", len(refs)),
			active: false,
		}
	} else {
		search = &searchBox{
			query:       m.remoteQuery,
			active:      m.remoteTyping,
			placeholder: "buscar en YouTube Music…",
		}
	}
	empty := m.remoteEmptyText()
	if favView {
		empty = "sin favoritos · pulsa f en una pista de YouTube Music"
	}
	return renderListPanel(width, height, title, true, search, rows, empty)
}

func (m *Model) renderMinimalRemote(put func(int, string), w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	favView := m.remoteFavView
	refs := m.remoteResults
	cursor := m.remoteCursor
	if favView {
		refs = m.favoriteRefs()
		cursor = m.remoteFavCursor
	}
	header := "YOUTUBE MUSIC"
	if favView {
		header = fmt.Sprintf("FAVORITOS (%d)", len(refs))
	} else if st := m.remoteStatusText(); st != "" {
		header += " · " + st
	} else if len(refs) > 0 {
		header += fmt.Sprintf(" (%d)", len(refs))
	}
	put(0, styleTitleFocused.Render(clipText(header, w)))
	if h <= 1 {
		return
	}
	if favView {
		put(1, styleSearchValue.Render(clipText(fmt.Sprintf("▶ Play Favoritos (%d) · Enter/p", len(refs)), w)))
		m.addHit(hitFavoritesPlay, 0, 1, w, 1, 0)
	} else {
		switch {
		case m.remoteTyping:
			put(1, styleSearchActive.Render(clipTail("/"+m.remoteQuery+"…", w)))
		case strings.TrimSpace(m.remoteQuery) != "":
			put(1, styleSearchValue.Render(clipText("/"+m.remoteQuery+" · / editar", w)))
		default:
			put(1, styleSearchPlaceholder.Render(clipText("/buscar en YouTube Music…", w)))
		}
		m.addHit(hitRemoteSearch, 0, 1, w, 1, 0)
	}
	if h <= 2 {
		return
	}
	row := 2
	errText := m.remoteErrorLine()
	if errText != "" {
		put(row, styleError.Render(clipText(" ! "+errText, w)))
		row++
	}
	if len(refs) == 0 {
		if row < h && errText == "" {
			empty := m.remoteEmptyText()
			if favView {
				empty = "sin favoritos"
			}
			put(row, styleDim.Render(clipText(" "+empty, w)))
		}
		return
	}
	listH := h - row
	if listH <= 0 {
		return
	}
	start, end := windowRange(cursor, len(refs), listH)
	for i := start; i < end && row < h; i++ {
		ref := refs[i]
		marker := "  "
		if i == cursor {
			marker = "> "
		}
		playing := m.isPlayingTrack(trackFromRef(ref))
		flag := " "
		if playing {
			flag = "♪"
		}
		star := " "
		if favView || m.isFavorite(ref.ID) {
			star = "★"
		}
		text := marker + flag + star + fmt.Sprintf("%5s", formatTrackDuration(ref.Duration)) + " " + strings.TrimSpace(ref.Title)
		if artist := strings.TrimSpace(ref.Artist); artist != "" {
			text += " - " + artist
		}
		put(row, renderRowContent(w, rowKind{
			text:     text,
			selected: i == cursor,
			accent:   playing,
		}, true))
		m.addHit(hitRemoteRow, 0, row, w, 1, i)
		row++
	}
}
