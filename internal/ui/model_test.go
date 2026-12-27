package ui

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/artwork"
	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/config"
	"github.com/jeral-dev/takt/internal/library"
)

type fakePlayer struct {
	snap  audio.Snapshot
	calls []string
}

func (f *fakePlayer) Play(ctx context.Context, t library.Track) error {
	f.calls = append(f.calls, "play:"+t.ID)
	f.snap.Track = t
	f.snap.HasTrack = true
	f.snap.State = audio.StatePlaying
	if f.snap.Duration == 0 {
		f.snap.Duration = t.Duration
	}
	return nil
}

func (f *fakePlayer) Pause() error {
	f.calls = append(f.calls, "pause")
	f.snap.State = audio.StatePaused
	return nil
}

func (f *fakePlayer) Resume() error {
	f.calls = append(f.calls, "resume")
	f.snap.State = audio.StatePlaying
	return nil
}

func (f *fakePlayer) Toggle() error {
	f.calls = append(f.calls, "toggle")
	if f.snap.State == audio.StatePlaying {
		f.snap.State = audio.StatePaused
	} else {
		f.snap.State = audio.StatePlaying
	}
	return nil
}

func (f *fakePlayer) Next() error {
	f.calls = append(f.calls, "next")
	return nil
}

func (f *fakePlayer) Prev() error {
	f.calls = append(f.calls, "prev")
	return nil
}

func (f *fakePlayer) Seek(delta time.Duration) error {
	f.calls = append(f.calls, "seek")
	f.snap.Position += delta
	if f.snap.Position < 0 {
		f.snap.Position = 0
	}
	return nil
}

func (f *fakePlayer) SetVolume(volume float64) error {
	f.calls = append(f.calls, "volume")
	f.snap.Volume = volume
	return nil
}

func (f *fakePlayer) ToggleShuffle() error {
	f.calls = append(f.calls, "shuffle")
	f.snap.Shuffle = !f.snap.Shuffle
	return nil
}

func (f *fakePlayer) ToggleRepeatOne() error {
	f.calls = append(f.calls, "repeat")
	f.snap.RepeatOne = !f.snap.RepeatOne
	return nil
}

func (f *fakePlayer) SetRepeatOne(enabled bool) error {
	f.calls = append(f.calls, "repeat")
	f.snap.RepeatOne = enabled
	return nil
}

func (f *fakePlayer) SetQueue(tracks []library.Track) error {
	f.calls = append(f.calls, "queue")
	f.snap.Queue = append([]library.Track(nil), tracks...)
	return nil
}

func (f *fakePlayer) Stop() error {
	f.calls = append(f.calls, "stop")
	f.snap.State = audio.StateStopped
	return nil
}

func (f *fakePlayer) Snapshot() audio.Snapshot {
	cp := f.snap
	cp.Queue = append([]library.Track(nil), f.snap.Queue...)
	cp.Bars = append([]float64(nil), f.snap.Bars...)
	return cp
}

func (f *fakePlayer) Errors() <-chan error { return nil }
func (f *fakePlayer) Close() error         { return nil }

type fakeRenderer struct {
	renderCalls int
	lastKey     string
	fileErr     error
	bytesErr    error
}

func (f *fakeRenderer) Render(img image.Image, cols, rows int) []string {
	return artwork.Placeholder(cols, rows)
}

func (f *fakeRenderer) RenderKeyed(key string, img image.Image, cols, rows int) []string {
	return artwork.Placeholder(cols, rows)
}

func (f *fakeRenderer) RenderFile(path string, cols, rows int) ([]string, error) {
	f.renderCalls++
	f.lastKey = "file:" + path
	if f.fileErr != nil {
		return nil, f.fileErr
	}
	return artwork.Placeholder(cols, rows), nil
}

func (f *fakeRenderer) RenderBytes(key string, data []byte, cols, rows int) ([]string, error) {
	f.renderCalls++
	f.lastKey = "bytes:" + key
	if f.bytesErr != nil {
		return nil, f.bytesErr
	}
	return artwork.Placeholder(cols, rows), nil
}

func (f *fakeRenderer) Placeholder(cols, rows int) []string {
	return artwork.Placeholder(cols, rows)
}

func sampleTracks() []library.Track {
	return []library.Track{
		{
			ID:       "alpha/01.mp3",
			Path:     "/music/alpha/01.mp3",
			Title:    "Amanecer",
			Artist:   "Los Prismas",
			Album:    "Alpha",
			Duration: 3*time.Minute + 45*time.Second,
		},
		{
			ID:       "alpha/02.mp3",
			Path:     "/music/alpha/02.mp3",
			Title:    "Mediodía",
			Artist:   "Los Prismas",
			Album:    "Alpha",
			Duration: 4 * time.Minute,
			Artwork:  library.Artwork{Path: "/music/alpha/cover.jpg"},
		},
		{
			ID:       "beta/01.mp3",
			Path:     "/music/beta/01.mp3",
			Title:    "Noche",
			Artist:   "Otra Banda",
			Album:    "Beta",
			Duration: 2*time.Minute + 30*time.Second,
			Artwork:  library.Artwork{Path: "/music/beta/cover.jpg"},
		},
	}
}

func updateModel(t *testing.T, m *Model, msg tea.Msg) tea.Cmd {
	t.Helper()
	next, cmd := m.Update(msg)
	got, ok := next.(*Model)
	if !ok || got != m {
		t.Fatalf("Update devolvió un modelo inesperado (%T)", next)
	}
	return cmd
}

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keySpecial(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func typeText(t *testing.T, m *Model, text string) {
	t.Helper()
	for _, r := range text {
		if r == ' ' {
			updateModel(t, m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		updateModel(t, m, keyRune(r))
	}
}

func runCmd(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("comando nil")
	}
	if msg, ok := cmd().(playerErrMsg); ok {
		t.Fatalf("error del reproductor: %v", msg.err)
	}
}

func newTestModel(deps Deps) *Model {
	m := NewModel(deps)
	m.menuOpen = false
	return m
}

func TestViewSmallTerminalsNoPanic(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		HasTrack: true,
		Track:    tracks[0],
		State:    audio.StatePlaying,
		Position: 42 * time.Second,
		Duration: tracks[0].Duration,
		Volume:   0.8,
		Shuffle:  true,
		Queue:    tracks,
		Bars:     []float64{0, 0.004, 0.02, 0.1, 0.4, 0.9},
	}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})

	sizes := [][2]int{
		{1, 1}, {4, 1}, {10, 3}, {30, 8}, {47, 11},
		{48, 12}, {60, 15}, {75, 20}, {76, 12}, {80, 16},
		{80, 24}, {90, 24}, {100, 30}, {120, 40}, {160, 50},
	}
	for _, queueOpen := range []bool{false, true} {
		m.queueOpen = queueOpen
		for _, sz := range sizes {
			updateModel(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			content := m.View().Content
			if content == "" {
				t.Fatalf("queue=%v size=%dx%d: contenido vacío", queueOpen, sz[0], sz[1])
			}
			lines := strings.Split(content, "\n")
			if len(lines) > sz[1] {
				t.Errorf("queue=%v size=%dx%d: %d líneas superan la altura", queueOpen, sz[0], sz[1], len(lines))
			}
			for i, line := range lines {
				if w := ansi.StringWidth(line); w > sz[0] {
					t.Errorf("queue=%v size=%dx%d línea %d: ancho %d > %d", queueOpen, sz[0], sz[1], i, w, sz[0])
				}
			}
		}
	}
}

func TestLyricsRemovedAndSongsUseFreedSpace(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		HasTrack: true,
		Track:    tracks[1],
		State:    audio.StatePlaying,
		Duration: tracks[1].Duration,
		Volume:   0.8,
	}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})

	for _, size := range [][2]int{{76, 22}, {76, 40}, {90, 24}, {100, 24}, {120, 30}, {120, 40}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		if strings.Contains(view, "Lyrics") || strings.Contains(view, "sin letra") {
			t.Fatalf("size %v: la vista aún muestra Lyrics", size)
		}
		l := computeLayout(size[0], size[1], m.focus)
		if l.songs.empty() || l.art.empty() || l.albums.empty() {
			t.Fatalf("size %v: faltan Albums, Songs o PORTADA: albums=%+v songs=%+v art=%+v", size, l.albums, l.songs, l.art)
		}
		top := 0
		if !l.header.empty() {
			top = l.header.y + l.header.h
		}
		if l.songs.y != top || l.songs.y+l.songs.h != l.transportY {
			t.Fatalf("size %v: Songs no ocupa toda la altura: songs=%+v transportY=%d top=%d", size, l.songs, l.transportY, top)
		}
		if l.art.x != 0 {
			t.Fatalf("size %v: PORTADA debe ir a la izquierda: art=%+v", size, l.art)
		}
		if l.art.x+l.art.w > l.albums.x || l.albums.x+l.albums.w > l.songs.x {
			t.Fatalf("size %v: paneles solapados o desordenados: art=%+v albums=%+v songs=%+v", size, l.art, l.albums, l.songs)
		}
		if l.songs.w < minSongsWidth {
			t.Fatalf("size %v: Songs demasiado estrecha (%d < %d)", size, l.songs.w, minSongsWidth)
		}
		if l.art.y < top || l.art.y+l.art.h > l.transportY || l.art.x+l.art.w > l.width {
			t.Fatalf("size %v: PORTADA fuera de área: art=%+v", size, l.art)
		}
		if gap := l.albums.x - (l.art.x + l.art.w); gap != panelGap {
			t.Fatalf("size %v: separación PORTADA/Albums = %d, quiero %d", size, gap, panelGap)
		}
		if gap := l.songs.x - (l.albums.x + l.albums.w); gap != panelGap {
			t.Fatalf("size %v: separación Albums/Songs = %d, quiero %d", size, gap, panelGap)
		}
		if size == [2]int{120, 40} {
			if l.art.h-2 < 20 {
				t.Fatalf("size %v: PORTADA interior demasiado pequeña (%d filas)", size, l.art.h-2)
			}
			if l.art.h != l.albums.h || l.art.y != l.albums.y {
				t.Fatalf("size %v: PORTADA no queda alineada a toda altura: art=%+v albums=%+v", size, l.art, l.albums)
			}
		}
	}

	updateModel(t, m, tea.WindowSizeMsg{Width: 75, Height: 20})
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "Lyrics") {
		t.Fatal("terminal estrecha aún muestra Lyrics")
	}
	if l := computeLayout(75, 20, m.focus); !l.single || !l.art.empty() {
		t.Fatalf("terminal estrecha: single=%v art=%+v", l.single, l.art)
	}
	updateModel(t, m, tea.WindowSizeMsg{Width: 47, Height: 11})
	if l := computeLayout(47, 11, m.focus); l.mode != layoutMinimal {
		t.Fatalf("terminal mínima: mode=%v", l.mode)
	}
}

func TestArtworkRerendersOnlyOnTrackOrSizeChange(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		HasTrack: true,
		Track:    tracks[1],
		State:    audio.StatePlaying,
		Duration: tracks[1].Duration,
		Volume:   0.8,
	}
	renderer := &fakeRenderer{}
	m := newTestModel(Deps{Player: player, Renderer: renderer, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})

	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if renderer.renderCalls != 1 {
		t.Fatalf("renderCalls inicial = %d, quiero 1", renderer.renderCalls)
	}
	_ = m.View()
	_ = m.View()
	if renderer.renderCalls != 1 {
		t.Fatalf("se re-renderizó sin cambios: %d", renderer.renderCalls)
	}

	player.snap.Position = 90 * time.Second
	player.snap.Bars = []float64{0.3, 0.6}
	updateModel(t, m, tickMsg(time.Now()))
	_ = m.View()
	if renderer.renderCalls != 1 {
		t.Fatalf("se re-renderizó al cambiar solo la posición: %d", renderer.renderCalls)
	}

	player.snap.Track = tracks[2]
	player.snap.HasTrack = true
	player.snap.Position = 0
	updateModel(t, m, tickMsg(time.Now()))
	_ = m.View()
	if renderer.renderCalls != 2 || renderer.lastKey != "file:/music/beta/cover.jpg" {
		t.Fatalf("cambio de pista: calls=%d key=%q", renderer.renderCalls, renderer.lastKey)
	}

	updateModel(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	_ = m.View()
	if renderer.renderCalls != 3 {
		t.Fatalf("cambio de tamaño del recuadro: calls=%d, quiero 3", renderer.renderCalls)
	}
}

func TestKeysSearchNavigationAndPlayback(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	cfg := config.Config{Volume: 0.8, LastAlbum: "Alpha", LastTrack: "alpha/02.mp3"}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: cfg})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	if m.SelectedAlbum() != "Alpha" || m.SelectedTrackID() != "alpha/02.mp3" {
		t.Fatalf("restauración = %q / %q", m.SelectedAlbum(), m.SelectedTrackID())
	}

	// Buscar álbum: "/" entra en búsqueda y las letras filtran.
	updateModel(t, m, keyRune('/'))
	if !m.searchActive {
		t.Fatal("la búsqueda debería estar activa")
	}
	typeText(t, m, "be")
	if m.albumSearch != "be" || m.SelectedAlbum() != "Beta" {
		t.Fatalf("filtro de álbum = %q, seleccionado %q", m.albumSearch, m.SelectedAlbum())
	}
	typeText(t, m, "t")
	if m.albumSearch != "bet" || len(player.calls) != 0 {
		t.Fatalf("escribir no debe disparar acciones: query=%q calls=%v", m.albumSearch, player.calls)
	}
	updateModel(t, m, keySpecial(tea.KeyBackspace))
	if m.albumSearch != "be" {
		t.Fatalf("backspace dejó %q", m.albumSearch)
	}
	updateModel(t, m, keySpecial(tea.KeyEnter))
	if m.searchActive || m.SelectedAlbum() != "Beta" {
		t.Fatalf("Enter debe confirmar la búsqueda sin reproducir: active=%v album=%q", m.searchActive, m.SelectedAlbum())
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.albumSearch != "" || m.SelectedAlbum() != "Alpha" {
		t.Fatalf("Esc debe limpiar la búsqueda: query=%q album=%q", m.albumSearch, m.SelectedAlbum())
	}

	// Songs: búsqueda y reproducción con Enter.
	updateModel(t, m, keySpecial(tea.KeyTab))
	if m.focus != focusSongs {
		t.Fatal("Tab debe enfocar Songs")
	}
	updateModel(t, m, keyRune('/'))
	typeText(t, m, "dio")
	songs := m.visibleSongs()
	if m.songSearch != "dio" || len(songs) != 1 || songs[0].ID != "alpha/02.mp3" {
		t.Fatalf("filtro de canciones = %q, visibles=%d", m.songSearch, len(songs))
	}
	updateModel(t, m, keySpecial(tea.KeyEnter)) // confirma búsqueda
	playCmd := updateModel(t, m, keySpecial(tea.KeyEnter))
	runCmd(t, playCmd)
	if len(player.calls) != 2 || player.calls[0] != "queue" || player.calls[1] != "play:alpha/02.mp3" {
		t.Fatalf("llamadas al reproducir = %v", player.calls)
	}
	updateModel(t, m, tickMsg(time.Now()))
	if !m.snap.HasTrack || m.snap.Track.ID != "alpha/02.mp3" {
		t.Fatalf("snapshot tras tick = %+v", m.snap)
	}

	// Esc en búsqueda de canción limpia solo Songs.
	updateModel(t, m, keyRune('/'))
	typeText(t, m, "x")
	updateModel(t, m, keySpecial(tea.KeyEscape))
	if m.songSearch != "" || m.searchActive {
		t.Fatalf("Esc no limpió Songs: query=%q active=%v", m.songSearch, m.searchActive)
	}

	// Volumen y shuffle.
	beforeVol := m.Volume()
	runCmd(t, updateModel(t, m, keyRune('+')))
	if m.Volume() <= beforeVol {
		t.Fatalf("volumen no subió: %v -> %v", beforeVol, m.Volume())
	}
	runCmd(t, updateModel(t, m, keyRune('s')))
	if !m.Shuffle() {
		t.Fatal("shuffle debería estar activo")
	}
	updateModel(t, m, tickMsg(time.Now()))
	if !m.snap.Shuffle {
		t.Fatal("el snapshot debería reflejar shuffle")
	}

	// Cola: abrir con q, navegar y reproducir sin reenviar SetQueue.
	updateModel(t, m, keyRune('q'))
	if !m.queueOpen {
		t.Fatal("q debe abrir la cola")
	}
	callsBefore := len(player.calls)
	updateModel(t, m, keyRune('j'))
	queuePlay := updateModel(t, m, keySpecial(tea.KeyEnter))
	runCmd(t, queuePlay)
	if m.queueOpen {
		t.Fatal("la cola debe cerrarse tras reproducir")
	}
	if len(player.calls) != callsBefore+1 || player.calls[len(player.calls)-1] != "play:alpha/02.mp3" {
		t.Fatalf("reproducir desde cola no debe reenviar SetQueue: %v", player.calls)
	}

	// Ctrl+C sale.
	quit := updateModel(t, m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if quit == nil {
		t.Fatal("ctrl+c debe devolver tea.Quit")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("ctrl+c devolvió %T", quit())
	}
}

func TestSpaceStartsSelectedTrackWhenStopped(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Default()})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	runCmd(t, updateModel(t, m, keySpecial(tea.KeySpace)))
	if len(player.calls) != 2 || player.calls[0] != "queue" || player.calls[1] != "play:alpha/01.mp3" {
		t.Fatalf("espacio en detenido = %v", player.calls)
	}
	// Abrir la cola antes del siguiente tick debe reflejar el snapshot real.
	updateModel(t, m, keyRune('q'))
	if !m.queueOpen || len(m.snap.Queue) != 2 {
		t.Fatalf("cola sin refrescar: abierta=%v queue=%d", m.queueOpen, len(m.snap.Queue))
	}
	updateModel(t, m, keySpecial(tea.KeyEscape))
	updateModel(t, m, tickMsg(time.Now()))
	runCmd(t, updateModel(t, m, keySpecial(tea.KeySpace)))
	if got := player.calls[len(player.calls)-1]; got != "toggle" {
		t.Fatalf("espacio reproduciendo = %v", player.calls)
	}
}
