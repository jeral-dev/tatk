package ui

import (
	"errors"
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
)

func hitOf(t *testing.T, m *Model, kind hitKind, index int) hitZone {
	t.Helper()
	for i := len(m.hits) - 1; i >= 0; i-- {
		z := m.hits[i]
		if z.kind == kind && (index < 0 || z.index == index) {
			return z
		}
	}
	t.Fatalf("no se encontró hit kind=%d index=%d (total=%d)", kind, index, len(m.hits))
	return hitZone{}
}

func clickHit(t *testing.T, m *Model, z hitZone) tea.Cmd {
	t.Helper()
	return updateModel(t, m, tea.MouseClickMsg{X: z.x + z.w/2, Y: z.y + z.h/2, Button: tea.MouseLeft})
}

func TestMouseSelectsFocusesAndDoubleClickPlays(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Config{Volume: 0.8}})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()

	songRow := hitOf(t, m, hitSongRow, 1)
	if cmd := clickHit(t, m, songRow); cmd != nil {
		t.Fatal("un clic simple no debe reproducir")
	}
	if m.focus != focusSongs || m.songCursor != 1 {
		t.Fatalf("clic en canción: focus=%v cursor=%d", m.focus, m.songCursor)
	}
	if len(player.calls) != 0 {
		t.Fatalf("llamadas tras clic simple: %v", player.calls)
	}
	// Segundo clic seguido en la misma fila: doble clic reproduce.
	runCmd(t, clickHit(t, m, songRow))
	if len(player.calls) != 2 || player.calls[1] != "play:alpha/02.mp3" {
		t.Fatalf("doble clic en canción = %v", player.calls)
	}

	_ = m.View()
	albumRow := hitOf(t, m, hitAlbumRow, 1)
	if cmd := clickHit(t, m, albumRow); cmd != nil {
		t.Fatal("un clic simple en álbum no debe reproducir")
	}
	if m.focus != focusAlbums || m.SelectedAlbum() != "Beta" {
		t.Fatalf("clic en álbum: focus=%v album=%q", m.focus, m.SelectedAlbum())
	}
	runCmd(t, clickHit(t, m, albumRow))
	if len(player.calls) != 4 || player.calls[3] != "play:beta/01.mp3" {
		t.Fatalf("doble clic en álbum = %v", player.calls)
	}

	// Clic en la fila de búsqueda activa el modo búsqueda del panel.
	_ = m.View()
	search := hitOf(t, m, hitSongSearch, 0)
	clickHit(t, m, search)
	if m.focus != focusSongs || !m.searchActive {
		t.Fatalf("clic en búsqueda: focus=%v active=%v", m.focus, m.searchActive)
	}
}

func TestMouseTransportQueueShuffleAndProgressSeek(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	player.snap = audio.Snapshot{
		HasTrack: true,
		Track:    tracks[0],
		State:    audio.StatePlaying,
		Position: 30 * time.Second,
		Duration: 225 * time.Second,
		Volume:   0.8,
		Queue:    tracks[:2],
	}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Config{Volume: 0.8, LastAlbum: "Alpha"}})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	updateModel(t, m, tickMsg(time.Now()))
	_ = m.View()

	runCmd(t, clickHit(t, m, hitOf(t, m, hitPrev, 0)))
	runCmd(t, clickHit(t, m, hitOf(t, m, hitNext, 0)))
	runCmd(t, clickHit(t, m, hitOf(t, m, hitPlayPause, 0)))
	if len(player.calls) < 3 ||
		player.calls[len(player.calls)-3] != "prev" ||
		player.calls[len(player.calls)-2] != "next" ||
		player.calls[len(player.calls)-1] != "toggle" {
		t.Fatalf("botones de transporte = %v", player.calls)
	}

	runCmd(t, clickHit(t, m, hitOf(t, m, hitShuffleButton, 0)))
	if !m.Shuffle() {
		t.Fatal("el botón de aleatorio debe activar shuffle")
	}
	clickHit(t, m, hitOf(t, m, hitQueueButton, 0))
	if !m.queueOpen {
		t.Fatal("el botón Cola debe abrir la cola")
	}
	updateModel(t, m, tickMsg(time.Now()))
	_ = m.View()
	queueRow := hitOf(t, m, hitQueueRow, 1)
	clickHit(t, m, queueRow)
	if m.queueCursor != 1 {
		t.Fatalf("clic en cola: cursor=%d", m.queueCursor)
	}
	// Cerrar la cola con el botón del transporte.
	_ = m.View()
	clickHit(t, m, hitOf(t, m, hitQueueButton, 0))
	if m.queueOpen {
		t.Fatal("el botón Cola debe cerrar la cola")
	}

	// Clic en la barra de progreso: busca el porcentaje correspondiente.
	player.snap.Position = 30 * time.Second
	updateModel(t, m, tickMsg(time.Now()))
	_ = m.View()
	bar := hitOf(t, m, hitProgress, 0)
	x := bar.x + 8
	runCmd(t, updateModel(t, m, tea.MouseClickMsg{X: x, Y: bar.y, Button: tea.MouseLeft}))
	want := time.Duration((8.0 + 0.5) / float64(bar.w) * float64(225*time.Second))
	if got := player.snap.Position; got < want-time.Second || got > want+time.Second {
		t.Fatalf("seek por clic: pos=%v quiero ~%v (bar w=%d)", got, want, bar.w)
	}
	// Arrastrar mueve la posición y soltar desactiva el arrastre.
	runCmd(t, updateModel(t, m, tea.MouseMotionMsg{X: bar.x + bar.w - 1, Y: bar.y, Button: tea.MouseLeft}))
	if !m.seekDragging {
		t.Fatal("el arrastre debe seguir activo")
	}
	updateModel(t, m, tea.MouseReleaseMsg{X: bar.x + bar.w - 1, Y: bar.y, Button: tea.MouseLeft})
	if m.seekDragging {
		t.Fatal("soltar debe terminar el arrastre")
	}
}

func TestMouseWheelScrollsAndAdjustsVolume(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	m := newTestModel(Deps{Player: player, Renderer: &fakeRenderer{}, Config: config.Config{Volume: 0.8}})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	l := computeLayout(m.width, m.height, m.focus)

	// Rueda sobre Albums.
	updateModel(t, m, tea.MouseWheelMsg{X: l.albums.x + 2, Y: l.albums.y + 4, Button: tea.MouseWheelDown})
	if m.focus != focusAlbums || m.SelectedAlbum() != "Beta" {
		t.Fatalf("rueda en Albums: focus=%v album=%q", m.focus, m.SelectedAlbum())
	}
	updateModel(t, m, tea.MouseWheelMsg{X: l.albums.x + 2, Y: l.albums.y + 4, Button: tea.MouseWheelUp})
	if m.SelectedAlbum() != "Alpha" {
		t.Fatalf("rueda arriba en Albums: album=%q", m.SelectedAlbum())
	}

	// Rueda sobre Songs desplaza la selección de canciones.
	_ = m.View()
	l = computeLayout(m.width, m.height, m.focus)
	updateModel(t, m, tea.MouseWheelMsg{X: l.songs.x + 3, Y: l.songs.y + 4, Button: tea.MouseWheelDown})
	if m.focus != focusSongs || m.songCursor != 1 {
		t.Fatalf("rueda en Songs: focus=%v cursor=%d", m.focus, m.songCursor)
	}

	// Rueda sobre el transporte ajusta el volumen.
	before := m.Volume()
	runCmd(t, updateModel(t, m, tea.MouseWheelMsg{X: 10, Y: l.transportY + 1, Button: tea.MouseWheelUp}))
	if m.Volume() <= before {
		t.Fatalf("rueda sobre transporte no subió volumen: %v -> %v", before, m.Volume())
	}
	runCmd(t, updateModel(t, m, tea.MouseWheelMsg{X: 10, Y: l.transportY + 1, Button: tea.MouseWheelDown}))
	if m.Volume() != before {
		t.Fatalf("rueda abajo debería restaurar volumen: %v != %v", m.Volume(), before)
	}
}

func TestArtworkUsesSelectedTrackBeforePlayback(t *testing.T) {
	tracks := sampleTracks()
	player := &fakePlayer{}
	renderer := &fakeRenderer{}
	cfg := config.Config{Volume: 0.8, LastAlbum: "Alpha", LastTrack: "alpha/02.mp3"}
	m := newTestModel(Deps{Player: player, Renderer: renderer, Config: cfg})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: tracks})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	if renderer.renderCalls != 1 || renderer.lastKey != "file:/music/alpha/cover.jpg" {
		t.Fatalf("portada seleccionada antes de reproducir: calls=%d key=%q", renderer.renderCalls, renderer.lastKey)
	}
	l := computeLayout(m.width, m.height, m.focus)
	if l.art.empty() || len(m.artLines) != l.art.h {
		t.Fatalf("líneas de portada = %d, recuadro = %+v", len(m.artLines), l.art)
	}
}

func TestArtworkFallsBackToFolderCoverWhenEmbeddedFails(t *testing.T) {
	dir := t.TempDir()
	trackPath := filepath.Join(dir, "track.mp3")
	coverPath := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(trackPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverPath, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := library.Track{
		ID:      "x/track.mp3",
		Path:    trackPath,
		Title:   "Track",
		Album:   "X",
		Artwork: library.Artwork{Data: []byte("bad"), MIME: "image/jpeg"},
	}
	player := &fakePlayer{}
	player.snap = audio.Snapshot{HasTrack: true, Track: track, State: audio.StatePlaying, Duration: time.Minute}
	renderer := &fakeRenderer{bytesErr: errors.New("imagen inválida")}
	m := newTestModel(Deps{Player: player, Renderer: renderer, Config: config.Config{Volume: 0.8}})
	m.onLibraryLoaded(libraryLoadedMsg{tracks: []library.Track{track}})
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	if renderer.renderCalls != 2 || renderer.lastKey != "file:"+coverPath {
		t.Fatalf("fallback a cover.jpg: calls=%d key=%q", renderer.renderCalls, renderer.lastKey)
	}
}

func TestArtPlaceholderCleanAndFramed(t *testing.T) {
	inner := artPlaceholder(20, 8)
	if len(inner) != 8 {
		t.Fatalf("placeholder interior filas = %d, quiero 8", len(inner))
	}
	plain := ""
	for i, ln := range inner {
		if w := ansi.StringWidth(ln); w != 20 {
			t.Errorf("línea interior %d ancho=%d, quiero 20", i, w)
		}
		plain += ansi.Strip(ln) + "\n"
	}
	if !strings.Contains(plain, "SIN PORTADA") {
		t.Fatalf("placeholder sin etiqueta:\n%s", plain)
	}
	if strings.ContainsAny(plain, "▀▄") {
		t.Fatal("el placeholder no debe dibujar bloques pixel-art")
	}

	framed := wrapArtFrame(inner, 20, 8)
	if len(framed) != 10 {
		t.Fatalf("placeholder enmarcado filas = %d, quiero 10", len(framed))
	}
	for i, ln := range framed {
		if w := ansi.StringWidth(ln); w != 22 {
			t.Errorf("marco fila %d ancho=%d, quiero 22", i, w)
		}
	}
	top := ansi.Strip(framed[0])
	if !strings.Contains(top, "PORTADA") {
		t.Fatalf("marco sin título: %q", top)
	}
}

func TestArtAndHeaderStayCleanInsideLayout(t *testing.T) {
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
	for _, size := range [][2]int{{120, 30}, {120, 40}, {100, 24}} {
		updateModel(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		_ = m.View()
		l := computeLayout(size[0], size[1], m.focus)
		if l.art.empty() {
			t.Fatalf("size %v: falta recuadro de portada", size)
		}
		if l.art.y+l.art.h > l.transportY {
			t.Fatalf("size %v: la portada pisa el transporte: art=%+v transportY=%d", size, l.art, l.transportY)
		}
		if l.art.x < 0 || l.art.x+l.art.w > l.width {
			t.Fatalf("size %v: portada fuera de pantalla: art=%+v w=%d", size, l.art, l.width)
		}
		if len(m.artLines) != l.art.h {
			t.Fatalf("size %v: líneas de portada=%d, quiero %d", size, len(m.artLines), l.art.h)
		}
		for i, ln := range m.artLines {
			if w := ansi.StringWidth(ln); w != l.art.w {
				t.Fatalf("size %v: portada línea %d ancho=%d, quiero %d", size, i, w, l.art.w)
			}
		}
	}
	updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	_ = m.View()
	l := computeLayout(120, 40, m.focus)
	lines := strings.Split(m.View().Content, "\n")
	for i := 0; i < l.header.h && i < len(lines); i++ {
		plain := ansi.Strip(lines[i])
		if strings.ContainsAny(plain, "▀▄") {
			t.Fatalf("cabecera con bloques pixel-art en fila %d: %q", i, plain)
		}
		if i == 0 && !strings.Contains(plain, "TAKT") {
			t.Fatalf("cabecera sin marca TAKT: %q", plain)
		}
		if i == 0 && !strings.Contains(plain, "MP3 · OGG · FLAC") {
			t.Fatalf("cabecera sin formatos MP3 · OGG · FLAC: %q", plain)
		}
	}
}
