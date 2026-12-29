package ui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/artwork"
	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

const (
	tickInterval          = 55 * time.Millisecond // ~18 FPS
	seekStep              = 5 * time.Second
	volumeStep            = 0.05
	errorStatusDuration   = 5 * time.Second
	infoStatusDuration    = 1500 * time.Millisecond
	warningStatusDuration = 8 * time.Second
)

type panelFocus uint8

const (
	focusAlbums panelFocus = iota
	focusSongs
)

// Deps reúne las dependencias que main inyecta en la TUI.
type Deps struct {
	Player     audio.Player
	Renderer   artwork.ArtworkRenderer
	Scanner    library.LibraryScanner
	Config     config.Config
	LibraryDir string
	ConfigPath string // opcional: ruta de config.json para guardar Ajustes
	AddonsDir  string // opcional: carpeta addons/ para temas JSON
	// DownloadDir es la carpeta de destino de descargas (por defecto
	// <Música>/Downloads). Favorites/FavoritesPath persisten favorites.json.
	DownloadDir   string
	Favorites     []config.Favorite
	FavoritesPath string
	// ScannerFactory permite crear un escáner al cambiar la biblioteca desde
	// Ajustes. Si es nil se usa library.NewScanner.
	ScannerFactory func(dir string) library.LibraryScanner
	// Remote y RemoteFactory habilitan la fuente remota (YouTube Music).
	// Si RemoteFactory no es nil, la UI recrea la fuente al cambiar el
	// extractor desde Ajustes.
	Remote        RemoteService
	RemoteFactory RemoteFactory
	// Presence publica la actividad opcional de Discord Rich Presence. Si es
	// nil la UI funciona igual y simplemente no envía actividad.
	Presence PresenceClient
}

type tickMsg time.Time

type libraryLoadedMsg struct {
	tracks []library.Track
	err    error
	reload bool
}

type playerErrMsg struct {
	err error
}

// Model es el estado completo de la TUI de Takt.
type Model struct {
	player         audio.Player
	renderer       artwork.ArtworkRenderer
	scanner        library.LibraryScanner
	scannerFactory func(string) library.LibraryScanner
	cfg            config.Config
	libraryDir     string
	configPath     string
	addonsDir      string
	downloadDir    string
	favorites      []config.Favorite
	favoritesPath  string
	downloading    bool
	reloading      bool
	reloadPending  bool
	errCh          <-chan error
	errClosed      bool

	width  int
	height int

	tracks        []library.Track
	albumNames    []string
	albumTracks   map[string][]library.Track
	loading       bool
	scanErr       error
	albumSearch   string
	songSearch    string
	selectedAlbum string
	albumCursor   int
	songCursor    int

	focus        panelFocus
	searchActive bool
	menuOpen     bool
	queueOpen    bool
	queueCursor  int

	settingsOpen              bool
	settingsCursor            int
	settingsTheme             string
	settingsVolume            float64
	settingsLibrary           string
	settingsLibraryInput      string
	settingsEditingLibrary    bool
	settingsYTMusic           bool
	settingsExtractor         string
	settingsExtractorInput    string
	settingsEditingExtractor  bool
	settingsExtractorResolved string
	settingsFFmpeg            string
	settingsFFmpegInput       string
	settingsEditingFFmpeg     bool
	settingsFFmpegResolved    string
	settingsDiscord           bool
	settingsDiscordSession    bool
	themes                    []config.Theme
	themeWarnings             []string

	presence         PresenceClient
	presenceActive   bool
	presenceSig      string
	presenceTrackKey string
	presenceStartMs  int64
	presenceEndMs    int64
	presencePos      time.Duration
	presenceAt       time.Time
	presenceRefs     map[string]source.TrackRef

	remote           RemoteService
	remoteFactory    RemoteFactory
	remoteFFmpegPath string
	remoteOpen       bool
	remoteTyping     bool
	remoteQuery      string
	remoteResults    []source.TrackRef
	remoteCursor     int
	remoteLoading    bool
	remoteErr        error
	remoteResolving  bool
	remoteFavView    bool
	remoteFavCursor  int
	remoteArt        map[string]string

	snap        audio.Snapshot
	volume      float64
	status      string
	statusErr   bool
	statusUntil time.Time

	artKey   string
	artLines []string

	hits           []hitZone
	lastClickTime  time.Time
	lastClickKind  hitKind
	lastClickIndex int
	seekDragging   bool
	seekZone       hitZone
	seekPos        time.Duration
}

// NewModel construye la TUI con las dependencias ya resueltas por main.
func NewModel(deps Deps) *Model {
	cfg := deps.Config
	if strings.TrimSpace(cfg.Theme) == "" {
		cfg.Theme = config.DefaultTheme
	}
	factory := deps.ScannerFactory
	if factory == nil {
		factory = func(dir string) library.LibraryScanner { return library.NewScanner(dir) }
	}
	m := &Model{
		player:            deps.Player,
		renderer:          deps.Renderer,
		scanner:           deps.Scanner,
		scannerFactory:    factory,
		cfg:               cfg,
		libraryDir:        deps.LibraryDir,
		configPath:        deps.ConfigPath,
		addonsDir:         deps.AddonsDir,
		downloadDir:       deps.DownloadDir,
		favorites:         append([]config.Favorite(nil), deps.Favorites...),
		favoritesPath:     deps.FavoritesPath,
		loading:           deps.Scanner != nil,
		focus:             focusAlbums,
		menuOpen:          true,
		volume:            clamp01(deps.Config.Volume),
		settingsTheme:     cfg.Theme,
		settingsVolume:    clamp01(deps.Config.Volume),
		settingsLibrary:   cfg.LibraryDir,
		settingsYTMusic:   cfg.YTMusicEnabled,
		settingsExtractor: cfg.YTMusicExtractor,
		settingsFFmpeg:    cfg.FFmpegPath,
		settingsDiscord:   cfg.DiscordRPCEnabled,
		remote:            deps.Remote,
		remoteFactory:     deps.RemoteFactory,
		remoteFFmpegPath:  cfg.FFmpegPath,
		remoteArt:         make(map[string]string),
		presence:          deps.Presence,
		presenceRefs:      make(map[string]source.TrackRef),
	}
	if len(m.favorites) == 0 && m.favoritesPath != "" {
		if loaded, err := config.LoadFavoritesFile(m.favoritesPath); err == nil {
			m.favorites = loaded
		}
	}
	if m.settingsExtractor == "" {
		m.settingsExtractor = m.effectiveExtractor()
	}
	if m.cfg.YTMusicEnabled && m.remote == nil && m.remoteFactory != nil {
		m.remote = m.remoteFactory(m.effectiveExtractor(), cfg.FFmpegPath)
		m.remoteFFmpegPath = cfg.FFmpegPath
	}
	if m.player != nil {
		m.snap = m.player.Snapshot()
		m.errCh = m.player.Errors()
	}
	m.loadThemeCatalog(false)
	if m.presence != nil {
		m.presence.SetEnabled(cfg.DiscordRPCEnabled)
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tickCmd()}
	if m.scanner != nil {
		cmds = append(cmds, scanCmd(m.scanner))
	}
	if m.player != nil {
		cmds = append(cmds, initAudioCmd(m.player, m.cfg))
	}
	return tea.Batch(cmds...)
}

func tickCmd() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func scanCmd(scanner library.LibraryScanner) tea.Cmd {
	return func() tea.Msg {
		tracks, err := scanner.Scan(context.Background())
		return libraryLoadedMsg{tracks: tracks, err: err}
	}
}

func initAudioCmd(player audio.Player, cfg config.Config) tea.Cmd {
	return func() tea.Msg {
		if err := player.SetVolume(cfg.Volume); err != nil {
			return playerErrMsg{err: err}
		}
		if cfg.Shuffle {
			if err := player.ToggleShuffle(); err != nil {
				return playerErrMsg{err: err}
			}
		}
		if cfg.RepeatOne {
			if rp, ok := player.(audio.RepeatOnePlayer); ok {
				if err := rp.SetRepeatOne(true); err != nil {
					return playerErrMsg{err: err}
				}
			}
		}
		return nil
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampCursors()
		m.ensureArtwork()
		return m, nil
	case tea.KeyPressMsg:
		if m.menuOpen {
			return m, m.handleMenuKey(msg)
		}
		return m, m.handleKey(msg)
	case tea.MouseClickMsg:
		if m.menuOpen {
			return m, m.handleMenuClick(msg)
		}
		if msg.Button == tea.MouseLeft {
			if z, ok := m.hitAt(msg.X, msg.Y); ok {
				if z.kind == hitSettingsButton {
					if m.settingsOpen {
						m.closeSettingsExtended()
					} else {
						m.openSettingsExtended()
					}
					return m, nil
				}
				if m.settingsOpen && z.kind == hitSettingsRow {
					switch z.index {
					case int(settingsSave):
						m.settingsCursor = int(settingsSave)
						return m, m.saveSettingsExtended()
					case int(settingsClose):
						m.settingsCursor = int(settingsClose)
						m.closeSettingsExtended()
						return m, nil
					}
				}
				extra := z.kind >= hitExtraBase || (m.remoteOpen && m.remoteFavView && z.kind == hitRemoteRow)
				if extra {
					if cmd, handled := m.handleExtraMouseClick(z); handled {
						return m, cmd
					}
				}
			}
		}
		return m, m.handleMouseClick(msg)
	case tea.MouseWheelMsg:
		if m.menuOpen {
			return m, nil
		}
		if m.settingsOpen {
			if !m.settingsEditingLibrary && !m.settingsEditingExtractor && !m.settingsEditingFFmpeg {
				dir := 0
				switch msg.Button {
				case tea.MouseWheelUp:
					dir = -1
				case tea.MouseWheelDown:
					dir = 1
				}
				if dir != 0 {
					m.moveSettingsCursorExtended(dir)
				}
			}
			return m, nil
		}
		if m.remoteOpen && m.remoteFavView && !m.remoteTyping {
			dir := 0
			switch msg.Button {
			case tea.MouseWheelUp:
				dir = -1
			case tea.MouseWheelDown:
				dir = 1
			}
			if dir != 0 {
				m.moveFavoriteCursor(dir)
			}
			return m, nil
		}
		return m, m.handleMouseWheel(msg)
	case tea.MouseMotionMsg:
		if m.menuOpen {
			return m, nil
		}
		return m, m.handleMouseMotion(msg)
	case tea.MouseReleaseMsg:
		m.seekDragging = false
		return m, nil
	case tickMsg:
		m.onTick(time.Time(msg))
		return m, tickCmd()
	case libraryLoadedMsg:
		m.onLibraryLoaded(msg)
		if msg.reload {
			if m.reloadPending && !m.reloading {
				m.reloadPending = false
				if scanner := m.ensureScanner(); scanner != nil {
					m.reloading = true
					return m, scanReloadCmd(scanner)
				}
			}
			return m, nil
		}
		return m, m.initialQueueCmd()
	case downloadMsg:
		return m, m.onDownloadDone(msg)
	case remotePrefetchMsg:
		if msg.err != nil {
			m.setWarning("precarga de favoritos: " + msg.err.Error())
		}
		return m, nil
	case remoteSearchMsg:
		m.onRemoteSearch(msg)
		return m, nil
	case remoteResolveMsg:
		m.rememberRemoteRefs(msg)
		return m, m.onRemoteResolve(msg)
	case remoteArtMsg:
		m.onRemoteArt(msg)
		return m, nil
	case playerErrMsg:
		m.setError(msg.err)
		return m, nil
	default:
		return m, nil
	}
}

func (m *Model) onTick(now time.Time) {
	if m.player != nil {
		m.snap = m.player.Snapshot()
	}
	m.drainErrors()
	if m.status != "" && !m.statusUntil.IsZero() && !now.Before(m.statusUntil) {
		m.status = ""
		m.statusErr = false
		m.statusUntil = time.Time{}
	}
	m.clampCursors()
	m.ensureArtwork()
	m.syncPresence(now)
}

func (m *Model) drainErrors() {
	if m.errCh == nil || m.errClosed {
		return
	}
	for {
		select {
		case err, ok := <-m.errCh:
			if !ok {
				m.errClosed = true
				return
			}
			m.setError(err)
		default:
			return
		}
	}
}

func (m *Model) onLibraryLoaded(msg libraryLoadedMsg) {
	m.loading = false
	if msg.reload {
		m.onLibraryReloaded(msg)
		return
	}
	m.scanErr = msg.err
	if msg.err != nil {
		m.tracks = nil
		m.albumNames = nil
		m.albumTracks = nil
		m.selectedAlbum = ""
		m.setError(msg.err)
		return
	}
	m.tracks = msg.tracks
	m.rebuildAlbums()
	m.albumSearch = ""
	m.songSearch = ""
	m.searchActive = false
	m.albumCursor = 0
	m.songCursor = 0
	if len(m.albumNames) == 0 {
		m.selectedAlbum = ""
		return
	}

	albumIdx := -1
	for i, name := range m.albumNames {
		if name == m.cfg.LastAlbum {
			albumIdx = i
			break
		}
	}
	if albumIdx < 0 && m.cfg.LastTrack != "" {
		for _, t := range m.tracks {
			if trackMatchesLast(t, m.cfg.LastTrack) {
				for i, name := range m.albumNames {
					if name == t.Album {
						albumIdx = i
						break
					}
				}
				break
			}
		}
	}
	if albumIdx < 0 {
		albumIdx = 0
	}
	m.albumCursor = albumIdx
	m.selectedAlbum = m.albumNames[albumIdx]
	if m.cfg.LastTrack != "" {
		for i, t := range m.albumTracks[m.selectedAlbum] {
			if trackMatchesLast(t, m.cfg.LastTrack) {
				m.songCursor = i
				break
			}
		}
	}
	m.clampCursors()
}

func trackMatchesLast(t library.Track, last string) bool {
	return t.ID == last || t.Path == last || t.Title == last
}

// onLibraryReloaded reconcilia un reescaneo en segundo plano sin tocar la
// reproducción activa: conserva álbum/pista seleccionados si siguen existiendo
// y ajusta los cursores a un índice seguro si desaparecieron.
func (m *Model) onLibraryReloaded(msg libraryLoadedMsg) {
	m.reloading = false
	if msg.err != nil {
		m.scanErr = msg.err
		m.setError(msg.err)
		return
	}
	m.scanErr = nil
	oldAlbum := m.selectedAlbum
	oldAlbumCursor := m.albumCursor
	oldSongCursor := m.songCursor
	oldTrackID := ""
	if oldAlbum != "" {
		if songs := m.albumTracks[oldAlbum]; len(songs) > 0 {
			oldTrackID = songs[clampInt(oldSongCursor, 0, len(songs)-1)].ID
		}
	}
	m.tracks = msg.tracks
	m.rebuildAlbums()
	albums := m.filteredAlbums()
	if len(albums) == 0 {
		m.selectedAlbum = ""
		m.albumCursor = 0
		m.songCursor = 0
		return
	}

	desiredAlbum := oldAlbum
	var oldTrack *library.Track
	if oldTrackID != "" {
		for i := range m.tracks {
			if m.tracks[i].ID == oldTrackID {
				t := m.tracks[i]
				oldTrack = &t
				desiredAlbum = t.Album
				break
			}
		}
	}
	albumIdx := -1
	for i, name := range albums {
		if name == desiredAlbum {
			albumIdx = i
			break
		}
	}
	if albumIdx < 0 {
		albumIdx = clampInt(oldAlbumCursor, 0, len(albums)-1)
	}
	m.albumCursor = albumIdx
	m.selectedAlbum = albums[albumIdx]
	m.songCursor = 0
	songs := m.visibleSongs()
	if len(songs) == 0 {
		return
	}
	if oldTrack != nil {
		for i, t := range songs {
			if t.ID == oldTrack.ID || t.Path == oldTrack.Path {
				m.songCursor = i
				break
			}
		}
	} else if oldAlbum == m.selectedAlbum {
		m.songCursor = clampInt(oldSongCursor, 0, len(songs)-1)
	}
	m.clampCursors()
}

func (m *Model) rebuildAlbums() {
	m.albumNames = nil
	m.albumTracks = make(map[string][]library.Track)
	seen := make(map[string]bool)
	for _, t := range m.tracks {
		if !seen[t.Album] {
			seen[t.Album] = true
			m.albumNames = append(m.albumNames, t.Album)
		}
		m.albumTracks[t.Album] = append(m.albumTracks[t.Album], t)
	}
}

func (m *Model) initialQueueCmd() tea.Cmd {
	if m.player == nil || m.selectedAlbum == "" {
		return nil
	}
	songs := m.albumTracks[m.selectedAlbum]
	if len(songs) == 0 {
		return nil
	}
	p := m.player
	queue := append([]library.Track(nil), songs...)
	return func() tea.Msg {
		if err := p.SetQueue(queue); err != nil {
			return playerErrMsg{err: err}
		}
		return nil
	}
}

func (m *Model) filteredAlbums() []string {
	q := strings.ToLower(strings.TrimSpace(m.albumSearch))
	if q == "" {
		return m.albumNames
	}
	out := make([]string, 0, len(m.albumNames))
	for _, name := range m.albumNames {
		if strings.Contains(strings.ToLower(name), q) {
			out = append(out, name)
		}
	}
	return out
}

func (m *Model) visibleSongs() []library.Track {
	if m.selectedAlbum == "" {
		return nil
	}
	songs := m.albumTracks[m.selectedAlbum]
	q := strings.ToLower(strings.TrimSpace(m.songSearch))
	if q == "" {
		return songs
	}
	out := make([]library.Track, 0, len(songs))
	for _, t := range songs {
		hay := strings.ToLower(t.Title + " " + t.Artist)
		if strings.Contains(hay, q) {
			out = append(out, t)
		}
	}
	return out
}

func (m *Model) syncAlbumFromCursor() {
	albums := m.filteredAlbums()
	if len(albums) == 0 {
		m.albumCursor = 0
		return
	}
	m.albumCursor = clampInt(m.albumCursor, 0, len(albums)-1)
	sel := albums[m.albumCursor]
	if sel != m.selectedAlbum {
		m.selectedAlbum = sel
		m.songSearch = ""
		m.songCursor = 0
	}
}

func (m *Model) clampCursors() {
	albums := m.filteredAlbums()
	if len(albums) == 0 {
		m.albumCursor = 0
	} else {
		m.albumCursor = clampInt(m.albumCursor, 0, len(albums)-1)
	}
	songs := m.visibleSongs()
	if len(songs) == 0 {
		m.songCursor = 0
	} else {
		m.songCursor = clampInt(m.songCursor, 0, len(songs)-1)
	}
	if len(m.snap.Queue) == 0 {
		m.queueCursor = 0
	} else {
		m.queueCursor = clampInt(m.queueCursor, 0, len(m.snap.Queue)-1)
	}
	if len(m.remoteResults) == 0 {
		m.remoteCursor = 0
	} else {
		m.remoteCursor = clampInt(m.remoteCursor, 0, len(m.remoteResults)-1)
	}
	if len(m.favorites) == 0 {
		m.remoteFavCursor = 0
	} else {
		m.remoteFavCursor = clampInt(m.remoteFavCursor, 0, len(m.favorites)-1)
	}
}

func (m *Model) currentSnapshot() audio.Snapshot {
	if m.player != nil {
		return m.player.Snapshot()
	}
	return m.snap
}

func (m *Model) setError(err error) {
	if err == nil {
		return
	}
	m.status = remoteErrorText(err)
	m.statusErr = true
	m.statusUntil = time.Now().Add(errorStatusDuration)
}

func (m *Model) setInfo(text string) {
	m.status = text
	m.statusErr = false
	m.statusUntil = time.Now().Add(infoStatusDuration)
}

func (m *Model) setWarning(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	m.status = "aviso: " + text
	m.statusErr = false
	m.statusUntil = time.Now().Add(warningStatusDuration)
}

func (m *Model) isPlayingTrack(t library.Track) bool {
	return m.snap.HasTrack && sameTrack(m.snap.Track, t)
}

func sameTrack(a, b library.Track) bool {
	if a.Path != "" && b.Path != "" {
		return a.Path == b.Path
	}
	if a.ID != "" && b.ID != "" {
		return a.ID == b.ID
	}
	return a.Title == b.Title && a.Album == b.Album
}

// --- Getter para que main persista la configuración al salir ---

func (m *Model) Volume() float64 {
	return m.volume
}

func (m *Model) Shuffle() bool {
	if m.player != nil {
		return m.player.Snapshot().Shuffle
	}
	return m.snap.Shuffle
}

func (m *Model) RepeatOne() bool {
	if m.player != nil {
		return m.player.Snapshot().RepeatOne
	}
	return m.snap.RepeatOne
}

func (m *Model) SelectedAlbum() string {
	return m.selectedAlbum
}

func (m *Model) SelectedTrackID() string {
	songs := m.visibleSongs()
	if len(songs) == 0 {
		return ""
	}
	idx := clampInt(m.songCursor, 0, len(songs)-1)
	return songs[idx].ID
}

// Theme devuelve el tema activo guardado en la configuración del modelo.
func (m *Model) Theme() string {
	if strings.TrimSpace(m.cfg.Theme) == "" {
		return config.DefaultTheme
	}
	return m.cfg.Theme
}

// LibraryDir devuelve la ruta de biblioteca configurada por el usuario
// (vacía significa la predeterminada) para que main la persista al salir.
func (m *Model) LibraryDir() string {
	return m.cfg.LibraryDir
}

// YTMusicEnabled indica si YouTube Music está habilitado en la configuración
// activa para que main la persista al salir.
func (m *Model) YTMusicEnabled() bool {
	return m.cfg.YTMusicEnabled
}

// YTMusicExtractor devuelve el comando extractor configurado para YouTube Music.
func (m *Model) YTMusicExtractor() string {
	return m.effectiveExtractor()
}

// FFmpegPath devuelve la ruta o comando de ffmpeg configurado (vacío =
// detección automática) para que main la persista al salir.
func (m *Model) FFmpegPath() string {
	return m.cfg.FFmpegPath
}

// Favorites devuelve una copia de las canciones favoritas para persistirlas.
func (m *Model) Favorites() []config.Favorite {
	return append([]config.Favorite(nil), m.favorites...)
}
