package audio

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/jeral-dev/takt/internal/library"
)

type fakeStreamConfig struct {
	samples    int
	sampleRate int
	freq       float64
	amp        float64
	decodeErr  error
	streamErr  error
}

type fakeStream struct {
	mu     sync.Mutex
	cfg    fakeStreamConfig
	pos    int
	closed bool
}

func newFakeStream(cfg fakeStreamConfig) *fakeStream {
	if cfg.sampleRate == 0 {
		cfg.sampleRate = int(outputSampleRate)
	}
	if cfg.freq == 0 && cfg.amp == 0 {
		cfg.freq = 1000
		cfg.amp = 0.8
	}
	return &fakeStream{cfg: cfg}
}

func (f *fakeStream) Stream(samples [][2]float64) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || f.cfg.streamErr != nil || f.pos >= f.cfg.samples {
		return 0, false
	}
	n := len(samples)
	if rem := f.cfg.samples - f.pos; rem < n {
		n = rem
	}
	if f.cfg.amp == 0 || f.cfg.freq == 0 {
		clear(samples[:n])
	} else {
		for i := 0; i < n; i++ {
			v := f.cfg.amp * math.Sin(2*math.Pi*f.cfg.freq*float64(f.pos+i)/float64(f.cfg.sampleRate))
			samples[i][0], samples[i][1] = v, v
		}
	}
	f.pos += n
	if n == 0 {
		return 0, false
	}
	return n, true
}

func (f *fakeStream) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg.streamErr
}

func (f *fakeStream) Len() int {
	return f.cfg.samples
}

func (f *fakeStream) Position() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *fakeStream) Seek(p int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p < 0 || p > f.cfg.samples {
		return errors.New("seek fuera de rango")
	}
	f.pos = p
	return nil
}

func (f *fakeStream) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

type fakeSink struct {
	mu       sync.Mutex
	streamer beep.Streamer
	playErr  error
	closed   bool
}

func (s *fakeSink) Play(st beep.Streamer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playErr != nil {
		return s.playErr
	}
	s.streamer = st
	return nil
}

func (s *fakeSink) Stop() {
	s.mu.Lock()
	s.streamer = nil
	s.mu.Unlock()
}

func (s *fakeSink) Close() error {
	s.mu.Lock()
	s.streamer = nil
	s.closed = true
	s.mu.Unlock()
	return nil
}

func (s *fakeSink) pull(buf [][2]float64) (int, bool) {
	s.mu.Lock()
	st := s.streamer
	s.mu.Unlock()
	if st == nil {
		return 0, false
	}
	return st.Stream(buf)
}

func newTestEngine(t *testing.T, cfg map[string]fakeStreamConfig) (*Engine, *fakeSink) {
	t.Helper()
	sink := &fakeSink{}
	decoder := func(path string) (beep.StreamSeekCloser, beep.Format, error) {
		c, ok := cfg[path]
		if !ok {
			return nil, beep.Format{}, errors.New("archivo inexistente")
		}
		if c.decodeErr != nil {
			return nil, beep.Format{}, c.decodeErr
		}
		if c.samples <= 0 {
			c.samples = int(outputSampleRate) // 1 segundo por defecto
		}
		if c.sampleRate == 0 {
			c.sampleRate = int(outputSampleRate)
		}
		return newFakeStream(c), beep.Format{
			SampleRate:  beep.SampleRate(c.sampleRate),
			NumChannels: 2,
			Precision:   2,
		}, nil
	}
	e := newEngine(sink, decoder, outputSampleRate, DefaultBars)
	t.Cleanup(func() { _ = e.Close() })
	return e, sink
}

func testTrack(name string) library.Track {
	return library.Track{ID: name, Path: name, Title: name}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("tiempo de espera agotado")
}

func receiveError(t *testing.T, e *Engine) error {
	t.Helper()
	select {
	case err := <-e.Errors():
		if err == nil {
			t.Fatal("se recibió un error nil")
		}
		return err
	case <-time.After(time.Second):
		t.Fatal("no se recibió error en Errors()")
		return nil
	}
}

func TestEngineCommandsSnapshotAndMeter(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"a": {samples: 44100, freq: 1000, amp: 0.8}, // 1s
		"b": {samples: 88200, freq: 440, amp: 0.5},  // 2s
		"c": {samples: 44100, freq: 2000, amp: 0.5},
	}
	e, sink := newTestEngine(t, cfg)
	a, b, c := testTrack("a"), testTrack("b"), testTrack("c")

	queue := []library.Track{a, b, c}
	if err := e.SetQueue(queue); err != nil {
		t.Fatalf("SetQueue() error = %v", err)
	}
	queue[0].Title = "mutado por el llamador"
	snap := e.Snapshot()
	if len(snap.Queue) != 3 || snap.Queue[0].Title != "a" {
		t.Fatalf("cola no copiada correctamente: %+v", snap.Queue)
	}
	if snap.State != StateStopped || snap.HasTrack || snap.QueueIndex != 0 {
		t.Fatalf("estado inicial inesperado: %+v", snap)
	}
	if len(snap.Bars) != DefaultBars {
		t.Fatalf("len(Bars) = %d, quiero %d", len(snap.Bars), DefaultBars)
	}

	if err := e.Play(context.Background(), a); err != nil {
		t.Fatalf("Play() error = %v", err)
	}
	snap = e.Snapshot()
	if snap.State != StatePlaying || !snap.HasTrack || snap.Track.Path != "a" {
		t.Fatalf("estado tras Play inesperado: %+v", snap)
	}
	if snap.Duration != time.Second {
		t.Errorf("Duration = %v, quiero 1s", snap.Duration)
	}
	if snap.Volume != 0.8 {
		t.Errorf("Volume = %v, quiero 0.8", snap.Volume)
	}
	if snap.QueueIndex != 0 {
		t.Errorf("QueueIndex = %d, quiero 0", snap.QueueIndex)
	}

	buf := make([][2]float64, 512)
	for i := 0; i < 6; i++ {
		if n, _ := sink.pull(buf); n != len(buf) {
			t.Fatalf("pull %d devolvió %d samples", i, n)
		}
	}
	snap = e.Snapshot()
	if snap.Position <= 0 {
		t.Errorf("Position = %v, debió avanzar", snap.Position)
	}
	maxBar := 0.0
	for _, v := range snap.Bars {
		if v < 0 || v > 1 {
			t.Errorf("barra fuera de [0,1]: %v", v)
		}
		if v > maxBar {
			maxBar = v
		}
	}
	if maxBar < 0.03 {
		t.Errorf("envolvente RMS demasiado baja: max=%v", maxBar)
	}
	if snap.Peak <= 0.2 || snap.Peak > 1 {
		t.Errorf("Peak = %v, fuera de rango esperado", snap.Peak)
	}

	// Snapshot inmutable: mutar lo devuelto no altera el motor.
	snap.Queue[0].Title = "cambio"
	snap.Bars[0] = 99
	snap2 := e.Snapshot()
	if snap2.Queue[0].Title != "a" {
		t.Errorf("Snapshot compartió la cola: %q", snap2.Queue[0].Title)
	}
	if snap2.Bars[0] > 1 {
		t.Errorf("Snapshot compartió las barras: %v", snap2.Bars[0])
	}

	// Pausa: no avanza la posición y entrega silencio.
	if err := e.Pause(); err != nil {
		t.Fatalf("Pause() error = %v", err)
	}
	paused := e.Snapshot()
	if paused.State != StatePaused {
		t.Fatalf("State = %v, quiero StatePaused", paused.State)
	}
	clear(buf)
	n, ok := sink.pull(buf)
	if n != len(buf) || !ok {
		t.Fatalf("en pausa se esperaba silencio completo: n=%d ok=%v", n, ok)
	}
	for i := range buf {
		if buf[i][0] != 0 || buf[i][1] != 0 {
			t.Fatalf("sample no silencioso en pausa: %+v", buf[i])
		}
	}
	if pos := e.Snapshot().Position; pos != paused.Position {
		t.Errorf("Position cambió en pausa: %v -> %v", paused.Position, pos)
	}

	// Toggle reanuda.
	if err := e.Toggle(); err != nil {
		t.Fatalf("Toggle() error = %v", err)
	}
	if st := e.Snapshot().State; st != StatePlaying {
		t.Fatalf("State tras Toggle = %v, quiero StatePlaying", st)
	}
	if _, _ = sink.pull(buf); e.Snapshot().Position <= paused.Position {
		t.Error("Position no avanzó tras reanudar")
	}

	// Volumen con clamp.
	for _, tc := range []struct{ in, want float64 }{{0.25, 0.25}, {5, 1}, {-1, 0}, {0.8, 0.8}} {
		if err := e.SetVolume(tc.in); err != nil {
			t.Fatalf("SetVolume(%v) error = %v", tc.in, err)
		}
		if got := e.Snapshot().Volume; got != tc.want {
			t.Errorf("Volume = %v, quiero %v", got, tc.want)
		}
	}

	// Seek relativo con clamp a [0, Duration].
	before := e.Snapshot().Position
	if err := e.Seek(500 * time.Millisecond); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	after := e.Snapshot().Position
	if diff := after - before - 500*time.Millisecond; diff < -5*time.Millisecond || diff > 5*time.Millisecond {
		t.Errorf("Seek(+500ms) movió %v (antes %v, después %v)", after-before, before, after)
	}
	if err := e.Seek(-10 * time.Second); err != nil {
		t.Fatalf("Seek(-10s) error = %v", err)
	}
	if pos := e.Snapshot().Position; pos != 0 {
		t.Errorf("Seek(-10s) Position = %v, quiero 0", pos)
	}
	if err := e.Seek(10 * time.Second); err != nil {
		t.Fatalf("Seek(+10s) error = %v", err)
	}
	if pos := e.Snapshot().Position; pos != time.Second {
		t.Errorf("Seek(+10s) Position = %v, quiero 1s", pos)
	}

	// Next / Prev.
	if err := e.Next(); err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	if snap := e.Snapshot(); snap.Track.Path != "b" || snap.QueueIndex != 1 || snap.Duration != 2*time.Second {
		t.Fatalf("Next() inesperado: track=%q idx=%d dur=%v", snap.Track.Path, snap.QueueIndex, snap.Duration)
	}
	if err := e.Prev(); err != nil {
		t.Fatalf("Prev() error = %v", err)
	}
	if snap := e.Snapshot(); snap.Track.Path != "a" || snap.QueueIndex != 0 {
		t.Fatalf("Prev() inesperado: track=%q idx=%d", snap.Track.Path, snap.QueueIndex)
	}

	// Shuffle cambia el orden de Next; al apagarlo vuelve el orden secuencial.
	if err := e.ToggleShuffle(); err != nil {
		t.Fatalf("ToggleShuffle() error = %v", err)
	}
	if !e.Snapshot().Shuffle {
		t.Fatal("Shuffle debió quedar activo")
	}
	if err := e.Next(); err != nil {
		t.Fatalf("Next() con shuffle error = %v", err)
	}
	shuffled := e.Snapshot()
	if shuffled.QueueIndex == 0 || shuffled.QueueIndex < 0 || shuffled.QueueIndex >= 3 {
		t.Fatalf("Next() con shuffle devolvió índice raro: %d", shuffled.QueueIndex)
	}
	if err := e.ToggleShuffle(); err != nil {
		t.Fatalf("ToggleShuffle() off error = %v", err)
	}
	if err := e.Next(); err != nil {
		t.Fatalf("Next() secuencial error = %v", err)
	}
	wantIdx := (shuffled.QueueIndex + 1) % 3
	if got := e.Snapshot().QueueIndex; got != wantIdx {
		t.Errorf("Next() secuencial idx=%d, quiero %d", got, wantIdx)
	}

	// Stop detiene y limpia barras; Toggle en Stopped reanuda la pista actual.
	if err := e.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	stopped := e.Snapshot()
	if stopped.State != StateStopped || stopped.Position != 0 {
		t.Fatalf("estado tras Stop inesperado: %+v", stopped)
	}
	for _, v := range stopped.Bars {
		if v != 0 {
			t.Fatalf("barra no cero tras Stop: %v", v)
		}
	}
	if err := e.Toggle(); err != nil {
		t.Fatalf("Toggle() desde Stopped error = %v", err)
	}
	if st := e.Snapshot().State; st != StatePlaying {
		t.Fatalf("State tras Toggle desde Stopped = %v", st)
	}

	if err := e.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := e.Pause(); !errors.Is(err, ErrClosed) {
		t.Errorf("Pause() tras Close = %v, quiero ErrClosed", err)
	}
}

func TestPlaySkipsDecodeFailureAndReports(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"bad":  {decodeErr: errors.New("archivo corrupto")},
		"good": {samples: 44100},
	}
	e, _ := newTestEngine(t, cfg)
	bad, good := testTrack("bad"), testTrack("good")
	if err := e.SetQueue([]library.Track{bad, good}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), bad); err != nil {
		t.Fatalf("Play() debió saltar al siguiente tema: %v", err)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "good" || snap.State != StatePlaying {
		t.Fatalf("no saltó a good: %+v", snap)
	}
	if err := receiveError(t, e); err == nil {
		t.Fatal("se esperaba error reportado")
	}
}

func TestPlayAllBadReturnsErrorWithoutPanic(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"x": {decodeErr: errors.New("x roto")},
		"y": {decodeErr: errors.New("y roto")},
	}
	e, _ := newTestEngine(t, cfg)
	x, y := testTrack("x"), testTrack("y")
	if err := e.SetQueue([]library.Track{x, y}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), x); err == nil {
		t.Fatal("Play() debió devolver error cuando todas fallan")
	}
	snap := e.Snapshot()
	if snap.State != StateStopped || snap.HasTrack {
		t.Fatalf("estado inesperado tras fallar todo: %+v", snap)
	}
}

func TestStreamErrorSkipsToNext(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"fail": {samples: 4410, streamErr: errors.New("PCM corrupto")},
		"ok":   {samples: 44100},
	}
	e, sink := newTestEngine(t, cfg)
	fail, okTrack := testTrack("fail"), testTrack("ok")
	if err := e.SetQueue([]library.Track{fail, okTrack}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), fail); err != nil {
		t.Fatalf("Play() error = %v", err)
	}
	buf := make([][2]float64, 512)
	_, _ = sink.pull(buf) // dispara el error del streamer
	waitFor(t, time.Second, func() bool {
		s := e.Snapshot()
		return s.State == StatePlaying && s.Track.Path == "ok"
	})
	if err := receiveError(t, e); err == nil {
		t.Fatal("se esperaba error de stream")
	}
}

func TestAutoAdvanceAndStopAtQueueEnd(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"short1": {samples: 1024, freq: 1000, amp: 0.6},
		"short2": {samples: 2048, freq: 500, amp: 0.6},
	}
	e, sink := newTestEngine(t, cfg)
	s1, s2 := testTrack("short1"), testTrack("short2")
	if err := e.SetQueue([]library.Track{s1, s2}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), s1); err != nil {
		t.Fatalf("Play() error = %v", err)
	}
	buf := make([][2]float64, 512)
	drain := func(max int) {
		for i := 0; i < max; i++ {
			n, ok := sink.pull(buf)
			if !ok && n == 0 {
				return
			}
		}
	}
	drain(10)
	waitFor(t, time.Second, func() bool {
		s := e.Snapshot()
		return s.State == StatePlaying && s.Track.Path == "short2"
	})
	drain(20)
	waitFor(t, time.Second, func() bool {
		return e.Snapshot().State == StateStopped
	})
}

func TestSnapshotImmutabilityWhenPlaying(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"a": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	a := testTrack("a")
	if err := e.SetQueue([]library.Track{a}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	s1 := e.Snapshot()
	s1.Queue[0].Title = "x"
	s1.Bars[0] = 123
	s2 := e.Snapshot()
	if s2.Queue[0].Title != "a" || s2.Bars[0] == 123 {
		t.Fatalf("Snapshot no es inmutable: %+v", s2)
	}
}

func TestBeepDecoderRejectsUnsupportedAndMissing(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := beepDecoder(filepath.Join(dir, "no-existe.mp3")); err == nil {
		t.Fatal("beepDecoder debió fallar con archivo inexistente")
	}
	txt := filepath.Join(dir, "notas.txt")
	if err := os.WriteFile(txt, []byte("hola"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := beepDecoder(txt); !errors.Is(err, library.ErrUnsupportedFormat) {
		t.Fatalf("beepDecoder(.txt) error = %v, quiero ErrUnsupportedFormat", err)
	}
	badFLAC := filepath.Join(dir, "roto.flac")
	if err := os.WriteFile(badFLAC, []byte("no es flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := beepDecoder(badFLAC); err == nil || errors.Is(err, library.ErrUnsupportedFormat) {
		t.Fatalf("beepDecoder(.flac roto) error = %v, quiero error de decodificación FLAC", err)
	}
}

// FLAC mínimo válido: 16 samples mono a 44100 Hz, 16 bits (STREAMINFO + frame constante).
const tinyFLACBase64 = "ZkxhQ4AAACIAEAAQAAAAAAAACsRA8AAAABAAAAAAAAAAAAAAAAAAAAAA//hpCAAPMAAAAEaA"

func TestBeepDecoderFLAC(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(tinyFLACBase64)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tiny.FLAC")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	stream, format, err := beepDecoder(path)
	if err != nil {
		t.Fatalf("beepDecoder(FLAC) error = %v", err)
	}
	defer stream.Close()
	if format.SampleRate != 44100 || format.NumChannels != 1 || format.Precision != 2 {
		t.Fatalf("formato FLAC = %+v, quiero 44100 Hz mono 16-bit", format)
	}
	buf := make([][2]float64, 16)
	n, ok := stream.Stream(buf)
	if !ok || n != 16 {
		t.Fatalf("Stream FLAC = (%d, %v), quiero (16, true)", n, ok)
	}
}
