package audio

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

func TestRepeatOneLocalTrackLoopsUntilDisabled(t *testing.T) {
	cfg := map[string]fakeStreamConfig{
		"a": {samples: 1024, freq: 440, amp: 0.5},
		"b": {samples: 1024, freq: 880, amp: 0.5},
	}
	e, sink := newTestEngine(t, cfg)
	var mu sync.Mutex
	counts := map[string]int{}
	base := e.decoder
	e.decoder = func(path string) (beep.StreamSeekCloser, beep.Format, error) {
		mu.Lock()
		counts[path]++
		mu.Unlock()
		return base(path)
	}
	countFor := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[path]
	}

	a, b := testTrack("a"), testTrack("b")
	if err := e.SetQueue([]library.Track{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRepeatOne(true); err != nil {
		t.Fatalf("SetRepeatOne: %v", err)
	}
	if !e.Snapshot().RepeatOne {
		t.Fatal("RepeatOne debe quedar activo")
	}

	buf := make([][2]float64, 512)
	drain := func(max int) {
		for i := 0; i < max; i++ {
			sink.pull(buf)
		}
	}
	// Cada pista dura 1024 muestras; varios ciclos deben volver a abrir "a"
	// sin pasar nunca a "b".
	for i := 0; i < 3; i++ {
		want := countFor("a") + 1
		drain(8)
		waitFor(t, time.Second, func() bool { return countFor("a") >= want })
	}
	snap := e.Snapshot()
	if snap.Track.ID != "a" || snap.QueueIndex != 0 || snap.State != StatePlaying {
		t.Fatalf("bucle local inesperado: %+v", snap)
	}
	if got := countFor("b"); got != 0 {
		t.Fatalf("b se decodificó %d veces con bucle activo", got)
	}

	// Al desactivar el bucle, la siguiente pista suena al terminar la actual.
	if err := e.SetRepeatOne(false); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().RepeatOne {
		t.Fatal("RepeatOne debe quedar inactivo")
	}
	drain(10)
	waitFor(t, time.Second, func() bool { return countFor("b") >= 1 })
	if snap := e.Snapshot(); snap.Track.ID != "b" || snap.QueueIndex != 1 {
		t.Fatalf("tras desactivar bucle: %+v", snap)
	}
}

func TestRepeatOneRestartsAfterShortReadWithoutAnotherPull(t *testing.T) {
	// beep.Mixer retira el streamer en la lectura parcial final (n < len) sin
	// volver a llamar a Stream; el fin de pista debe detectarse en esa misma
	// lectura para que el bucle reinicie la pista.
	cfg := map[string]fakeStreamConfig{
		"a": {samples: 1000, freq: 440, amp: 0.5},
		"b": {samples: 1000, freq: 880, amp: 0.5},
	}
	e, sink := newTestEngine(t, cfg)
	var mu sync.Mutex
	counts := map[string]int{}
	base := e.decoder
	e.decoder = func(path string) (beep.StreamSeekCloser, beep.Format, error) {
		mu.Lock()
		counts[path]++
		mu.Unlock()
		return base(path)
	}
	countFor := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[path]
	}

	a, b := testTrack("a"), testTrack("b")
	if err := e.SetQueue([]library.Track{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRepeatOne(true); err != nil {
		t.Fatal(err)
	}

	buf := make([][2]float64, 512)
	if n, ok := sink.pull(buf); n != 512 || !ok {
		t.Fatalf("primera lectura = %d, %v", n, ok)
	}
	if n, ok := sink.pull(buf); n != 488 || !ok {
		t.Fatalf("lectura final parcial = %d, %v", n, ok)
	}
	waitFor(t, time.Second, func() bool { return countFor("a") >= 2 })
	if got := countFor("b"); got != 0 {
		t.Fatalf("b se decodificó %d veces con bucle activo", got)
	}
	if snap := e.Snapshot(); snap.Track.ID != "a" || snap.QueueIndex != 0 || snap.State != StatePlaying {
		t.Fatalf("estado tras lectura parcial: %+v", snap)
	}
}

func TestRepeatOneRemoteTrackLoopsRegisteredStream(t *testing.T) {
	e, sink := newTestEngine(t, nil)
	var mu sync.Mutex
	decoded := map[string]int{}
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		mu.Lock()
		decoded[info.URL]++
		mu.Unlock()
		return newFakeStream(fakeStreamConfig{samples: 1024, freq: 440, amp: 0.5}), beep.Format{
			SampleRate:  outputSampleRate,
			NumChannels: 2,
			Precision:   2,
		}, nil
	}
	countFor := func(url string) int {
		mu.Lock()
		defer mu.Unlock()
		return decoded[url]
	}
	q1, q2 := remoteTrack("repeat1", "Uno"), remoteTrack("repeat2", "Dos")
	info1 := source.StreamInfo{URL: "https://example.invalid/repeat1.mp3", ExpiresAt: time.Now().Add(time.Minute)}
	info2 := source.StreamInfo{URL: "https://example.invalid/repeat2.mp3", ExpiresAt: time.Now().Add(time.Minute)}
	if err := e.PlayStreamQueue(context.Background(), []library.Track{q1, q2}, 0, info1); err != nil {
		t.Fatalf("PlayStreamQueue: %v", err)
	}
	if err := e.RegisterStream(q2, info2); err != nil {
		t.Fatal(err)
	}
	if err := e.ToggleRepeatOne(); err != nil {
		t.Fatalf("ToggleRepeatOne: %v", err)
	}
	if !e.Snapshot().RepeatOne {
		t.Fatal("ToggleRepeatOne debe activar el bucle")
	}

	buf := make([][2]float64, 512)
	drain := func(max int) {
		for i := 0; i < max; i++ {
			sink.pull(buf)
		}
	}
	for i := 0; i < 2; i++ {
		want := countFor(info1.URL) + 1
		drain(8)
		waitFor(t, time.Second, func() bool { return countFor(info1.URL) >= want })
	}
	if got := countFor(info2.URL); got != 0 {
		t.Fatalf("stream siguiente abierto %d veces con bucle online activo", got)
	}
	snap := e.Snapshot()
	if snap.Track.ID != q1.ID || snap.QueueIndex != 0 || snap.State != StatePlaying {
		t.Fatalf("bucle remoto inesperado: %+v", snap)
	}

	if err := e.ToggleRepeatOne(); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().RepeatOne {
		t.Fatal("segundo ToggleRepeatOne debe desactivar el bucle")
	}
	drain(10)
	waitFor(t, time.Second, func() bool { return countFor(info2.URL) >= 1 })
	if snap := e.Snapshot(); snap.Track.ID != q2.ID || snap.QueueIndex != 1 {
		t.Fatalf("auto-avance remoto tras desactivar bucle: %+v", snap)
	}
}
