package audio

import (
	"context"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

func TestPlayStreamQueueAutoAdvancesWithRegisteredStreams(t *testing.T) {
	e, sink := newTestEngine(t, nil)
	var decoded []string
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		decoded = append(decoded, info.URL)
		return newFakeStream(fakeStreamConfig{samples: 1024, freq: 440, amp: 0.5}), beep.Format{
			SampleRate:  outputSampleRate,
			NumChannels: 2,
			Precision:   2,
		}, nil
	}
	q1, q2, q3 := remoteTrack("q1", "Uno"), remoteTrack("q2", "Dos"), remoteTrack("q3", "Tres")
	queue := []library.Track{q1, q2, q3}
	info1 := source.StreamInfo{URL: "https://example.invalid/q1.mp3", ExpiresAt: time.Now().Add(time.Minute)}
	info2 := source.StreamInfo{URL: "https://example.invalid/q2.mp3", ExpiresAt: time.Now().Add(time.Minute)}
	info3 := source.StreamInfo{URL: "https://example.invalid/q3.mp3", ExpiresAt: time.Now().Add(time.Minute)}

	if err := e.PlayStreamQueue(context.Background(), queue, 0, info1); err != nil {
		t.Fatalf("PlayStreamQueue: %v", err)
	}
	if err := e.RegisterStream(q2, info2); err != nil {
		t.Fatalf("RegisterStream q2: %v", err)
	}
	if err := e.RegisterStream(q3, info3); err != nil {
		t.Fatalf("RegisterStream q3: %v", err)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != q1.ID || len(snap.Queue) != 3 || snap.QueueIndex != 0 {
		t.Fatalf("estado tras PlayStreamQueue = %+v", snap)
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
	drain(5)
	waitFor(t, time.Second, func() bool {
		s := e.Snapshot()
		return s.State == StatePlaying && s.Track.ID == q2.ID && s.QueueIndex == 1
	})
	drain(10)
	waitFor(t, time.Second, func() bool {
		s := e.Snapshot()
		return s.State == StatePlaying && s.Track.ID == q3.ID && s.QueueIndex == 2
	})
	drain(20)
	waitFor(t, time.Second, func() bool {
		return e.Snapshot().State == StateStopped
	})
	if len(decoded) != 3 {
		t.Fatalf("streamDecoder llamadas = %d (%v), quiero 3", len(decoded), decoded)
	}
}

func TestPlayStreamQueueFailureKeepsLocalPlayback(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatalf("Play local: %v", err)
	}
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		return nil, beep.Format{}, source.ErrUnsupported
	}
	q1 := remoteTrack("bad", "Mala")
	info := source.StreamInfo{URL: "https://example.invalid/bad.webm", ExpiresAt: time.Now().Add(time.Minute)}
	err := e.PlayStreamQueue(context.Background(), []library.Track{q1}, 0, info)
	if err == nil {
		t.Fatal("PlayStreamQueue debía fallar con stream no soportado")
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != local.Path || snap.State != StatePlaying {
		t.Fatalf("fallo remoto alteró la reproducción local: %+v", snap)
	}
	if len(snap.Queue) != 1 || snap.Queue[0].Path != local.Path {
		t.Fatalf("fallo remoto alteró la cola local: %+v", snap.Queue)
	}
}
