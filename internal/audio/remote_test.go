package audio

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

func remoteTrack(id, title string) library.Track {
	return library.Track{
		ID:       "youtube_music:" + id,
		Title:    title,
		Artist:   "Artista",
		Duration: 90 * time.Second,
	}
}

type closeSignalStream struct {
	beep.StreamSeekCloser
	closed chan<- struct{}
}

func (s *closeSignalStream) Close() error {
	if s.closed != nil {
		select {
		case s.closed <- struct{}{}:
		default:
		}
	}
	return s.StreamSeekCloser.Close()
}

func TestPlayStreamStartsSnapshotMeterAndReplaysRemoteQueue(t *testing.T) {
	e, sink := newTestEngine(t, nil)
	calls := 0
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		calls++
		return newFakeStream(fakeStreamConfig{samples: 88200, freq: 440, amp: 0.7}), beep.Format{
			SampleRate:  outputSampleRate,
			NumChannels: 2,
			Precision:   2,
		}, nil
	}

	track := remoteTrack("abc", "Remota")
	info := source.StreamInfo{
		URL:       "https://example.invalid/audio.mp3",
		MIME:      "audio/mpeg",
		ExpiresAt: time.Now().Add(time.Minute),
	}
	if err := e.PlayStream(context.Background(), track, info); err != nil {
		t.Fatalf("PlayStream() error = %v", err)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != track.ID || snap.State != StatePlaying {
		t.Fatalf("estado tras PlayStream inesperado: %+v", snap)
	}
	if len(snap.Bars) != DefaultBars {
		t.Fatalf("len(Bars) = %d, quiero %d", len(snap.Bars), DefaultBars)
	}
	if snap.Duration != 2*time.Second {
		t.Fatalf("Duration = %v, quiero 2s", snap.Duration)
	}

	buf := make([][2]float64, 512)
	for i := 0; i < 4; i++ {
		if n, _ := sink.pull(buf); n != len(buf) {
			t.Fatalf("pull %d = %d samples", i, n)
		}
	}
	if e.Snapshot().Position <= 0 {
		t.Fatal("la posición debe avanzar con el stream remoto")
	}
	maxBar := 0.0
	for _, v := range e.Snapshot().Bars {
		if v > maxBar {
			maxBar = v
		}
	}
	if maxBar < 0.03 {
		t.Fatalf("envolvente RMS remota demasiado baja: %v", maxBar)
	}

	// Next reutiliza el StreamInfo vigente guardado para la pista remota.
	if err := e.Next(); err != nil {
		t.Fatalf("Next() remoto error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("streamDecoder calls = %d, quiero 2", calls)
	}
	if err := e.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestPlayStreamCancelsInFlightDecodeWhenSwitchingToLocal(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		close(started)
		<-ctx.Done()
		return nil, beep.Format{}, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), remoteTrack("slow", "Lenta"), source.StreamInfo{
			URL:       "https://example.invalid/slow.mp3",
			MIME:      "audio/mpeg",
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("el decodificador remoto no arrancó")
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatalf("Play local tras resolver remoto error = %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("PlayStream cancelado = %v, quiero context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayStream no terminó al cancelar el cambio de pista")
	}
	select {
	case err := <-e.Errors():
		t.Fatalf("una cancelación por cambio de pista no debe emitir error: %v", err)
	default:
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("la pista local no quedó activa: %+v", snap)
	}
}

func TestPlayStreamStopsAndReleasesActiveRemoteWhileOpeningNext(t *testing.T) {
	e, _ := newTestEngine(t, nil)
	oldClosed := make(chan struct{}, 1)
	nextStarted := make(chan struct{})
	releaseNext := make(chan struct{})
	calls := 0
	format := beep.Format{SampleRate: outputSampleRate, NumChannels: 2, Precision: 2}
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		calls++
		if calls == 1 {
			return &closeSignalStream{
				StreamSeekCloser: newFakeStream(fakeStreamConfig{samples: 44100}),
				closed:           oldClosed,
			}, format, nil
		}
		close(nextStarted)
		<-releaseNext
		return newFakeStream(fakeStreamConfig{samples: 44100}), format, nil
	}
	first := remoteTrack("first", "Primera")
	second := remoteTrack("second", "Segunda")
	if err := e.PlayStream(context.Background(), first, source.StreamInfo{
		URL:       "https://example.invalid/first.mp3",
		MIME:      "audio/mpeg",
		ExpiresAt: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("PlayStream primera error = %v", err)
	}
	select {
	case <-oldClosed:
		t.Fatal("el stream activo no debe cerrarse antes de cambiar de pista")
	default:
	}
	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), second, source.StreamInfo{
			URL:       "https://example.invalid/second.mp3",
			MIME:      "audio/mpeg",
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}()
	select {
	case <-nextStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("la segunda pista no empezó a abrirse")
	}
	select {
	case <-oldClosed:
	default:
		t.Fatal("el stream remoto activo debe liberarse antes de abrir el siguiente")
	}
	if snap := e.Snapshot(); snap.State != StateStopped {
		t.Fatalf("la pista remota anterior debe quedar detenida mientras se abre la nueva: %+v", snap)
	}
	close(releaseNext)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayStream segunda error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("la segunda pista no terminó de abrirse")
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != second.ID || snap.State != StatePlaying {
		t.Fatalf("la segunda pista remota no quedó activa: %+v", snap)
	}
}

func TestPlayLocalStopsAndReleasesActiveRemote(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	remote := remoteTrack("remote", "Remota")
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{remote, local}); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{}, 1)
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		return &closeSignalStream{
			StreamSeekCloser: newFakeStream(fakeStreamConfig{samples: 44100}),
			closed:           closed,
		}, beep.Format{SampleRate: outputSampleRate, NumChannels: 2, Precision: 2}, nil
	}
	if err := e.PlayStream(context.Background(), remote, source.StreamInfo{
		URL:       "https://example.invalid/remote.mp3",
		MIME:      "audio/mpeg",
		ExpiresAt: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("PlayStream error = %v", err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatalf("Play local error = %v", err)
	}
	select {
	case <-closed:
	default:
		t.Fatal("cambiar a una pista local debe liberar el stream remoto activo")
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("estado local tras cambiar de pista: %+v", snap)
	}
}

func TestPlayCancelsInFlightFFmpegWhenSwitchingToLocal(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), remoteTrack("hls", "HLS"), source.StreamInfo{
			URL:       "https://cdn.invalid/live.m3u8",
			MIME:      "application/vnd.apple.mpegurl",
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("ffmpeg falso no arrancó")
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatalf("Play local error = %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("PlayStream con ffmpeg cancelado = %v, quiero context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayStream no terminó tras cancelar ffmpeg")
	}
	select {
	case err := <-e.Errors():
		t.Fatalf("cancelar ffmpeg por cambio de pista no debe emitir error: %v", err)
	default:
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("la pista local no quedó activa: %+v", snap)
	}
}

func TestDecodeHTTPStream403FallsBackToExtractorPipeFFmpeg(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()

	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(file string) (string, error) {
		if file != "ffmpeg" {
			t.Fatalf("LookPath ffmpeg inesperado: %q", file)
		}
		return exe, nil
	}
	lookPathExtractor = func(file string) (string, error) {
		if file != "yt-dlp-fake" {
			t.Fatalf("LookPath extractor inesperado: %q", file)
		}
		return exe, nil
	}
	runFFmpegPipe = oldPipe
	t.Cleanup(func() {
		lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe
	})
	t.Setenv("TAKT_FAKE_FFMPEG_HELPER", "1")
	t.Setenv("TAKT_FAKE_YTDLP_HELPER", "1")
	t.Setenv("TAKT_FAKE_FFMPEG_REQUIRE_STDIN", "1")
	ffLog := filepath.Join(t.TempDir(), "ffmpeg-args.txt")
	extLog := filepath.Join(t.TempDir(), "ytdlp-args.txt")
	t.Setenv("TAKT_FAKE_FFMPEG_LOG", ffLog)
	t.Setenv("TAKT_FAKE_YTDLP_LOG", extLog)

	target := "https://music.youtube.com/watch?v=abc403"
	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:         forbidden.URL + "/stream.mp3",
		MIME:        "audio/mpeg",
		FallbackURL: target,
		Extractor:   "yt-dlp-fake",
	})
	if err != nil {
		t.Fatalf("respaldo 403 yt-dlp->ffmpeg error = %v", err)
	}
	rawExt, err := os.ReadFile(extLog)
	if err != nil {
		t.Fatalf("yt-dlp fake no se ejecutó: %v", err)
	}
	extArgs := strings.Split(string(rawExt), "\x00")
	if argAfter(extArgs, "-f") != extractorPipeFormat || argAfter(extArgs, "-o") != "-" {
		t.Fatalf("argumentos yt-dlp inesperados: %v", extArgs)
	}
	if got := argAfter(extArgs, "--ffmpeg-location"); got != exe {
		t.Fatalf("--ffmpeg-location = %q, quiero %q (args=%v)", got, exe, extArgs)
	}
	if extArgs[len(extArgs)-1] != target {
		t.Fatalf("yt-dlp debe recibir la pista %q: %v", target, extArgs)
	}
	rawFF, err := os.ReadFile(ffLog)
	if err != nil {
		t.Fatalf("ffmpeg fake no se ejecutó: %v", err)
	}
	ffArgs := strings.Split(string(rawFF), "\x00")
	if argAfter(ffArgs, "-i") != "-" {
		t.Fatalf("ffmpeg debe leer stdin de la tubería: %v", ffArgs)
	}
	if argAfter(ffArgs, "-f") != "wav" || argAfter(ffArgs, "-acodec") != "pcm_s16le" ||
		argAfter(ffArgs, "-ar") != "44100" || argAfter(ffArgs, "-ac") != "2" {
		t.Fatalf("argumentos WAV/PCM de tubería inesperados: %v", ffArgs)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 {
		t.Fatalf("formato WAV de tubería = %+v", format)
	}
	outPath := ffArgs[len(ffArgs)-1]
	if err := stream.Close(); err != nil {
		t.Fatalf("Close stream = %v", err)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("WAV temporal de tubería no borrado: %v", statErr)
	}
}

func TestDecodeHTTPStream403PipeCancellationCleansTemp(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()

	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	started := make(chan struct{})
	outPathCh := make(chan string, 1)
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		if len(args) > 0 {
			outPathCh <- args[len(args)-1]
		}
		close(started)
		<-ctx.Done()
		return nil, nil, ctx.Err(), ctx.Err()
	}
	t.Cleanup(func() { lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		err error
	}
	done := make(chan result, 1)
	go func() {
		_, _, err := decodeHTTPStream(ctx, source.StreamInfo{
			URL:         forbidden.URL + "/stream.mp3",
			MIME:        "audio/mpeg",
			FallbackURL: "https://music.youtube.com/watch?v=cancel403",
			Extractor:   "yt-dlp-fake",
		})
		done <- result{err: err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("la tubería yt-dlp->ffmpeg no arrancó")
	}
	outPath := <-outPathCh
	cancel()
	select {
	case res := <-done:
		if res.err == nil || !errors.Is(res.err, context.Canceled) {
			t.Fatalf("tubería cancelada = %v, quiero context.Canceled", res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("decodeHTTPStream no terminó al cancelar la tubería")
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("temporal de tubería no borrado al cancelar: %v", statErr)
	}
}

func TestPlayStream403PipeFallbackKeepsLocalAndSnapshotResponsive(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()

	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	started := make(chan struct{})
	release := make(chan struct{})
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		close(started)
		<-release
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(128), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil, nil, nil
	}
	t.Cleanup(func() { lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe })

	track := remoteTrack("pipe403", "Pipe 403")
	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), track, source.StreamInfo{
			URL:         forbidden.URL + "/stream.mp3",
			MIME:        "audio/mpeg",
			ExpiresAt:   time.Now().Add(time.Minute),
			FallbackURL: "https://music.youtube.com/watch?v=pipe403",
			Extractor:   "yt-dlp-fake",
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("la tubería de respaldo no arrancó")
	}
	snapCh := make(chan Snapshot, 1)
	go func() { snapCh <- e.Snapshot() }()
	select {
	case snap := <-snapCh:
		if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
			t.Fatalf("la pista local debe seguir activa durante la tubería: %+v", snap)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Snapshot() se bloqueó durante la tubería yt-dlp->ffmpeg")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayStream con respaldo de tubería error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayStream no terminó tras el respaldo de tubería")
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != track.ID || snap.State != StatePlaying {
		t.Fatalf("la pista remota recuperada no quedó activa: %+v", snap)
	}
	if len(snap.Bars) != DefaultBars {
		t.Fatalf("len(Bars) = %d, quiero %d", len(snap.Bars), DefaultBars)
	}
}

func TestPlayStream403PipeFallbackFailureKeepsLocal(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		return []byte("HTTP error 403 Forbidden"), []byte("extractor falló"), errors.New("exit status 1"), nil
	}
	t.Cleanup(func() { lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe })

	err := e.PlayStream(context.Background(), remoteTrack("pipefail", "Pipe falla"), source.StreamInfo{
		URL:         forbidden.URL + "/stream.mp3",
		MIME:        "audio/mpeg",
		ExpiresAt:   time.Now().Add(time.Minute),
		FallbackURL: "https://music.youtube.com/watch?v=pipefail",
		Extractor:   "yt-dlp-fake",
	})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("fallo de tubería = %v, quiero ErrStreamUnavailable con 403", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnavailable) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnavailable", got)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("fallo de la tubería no debe tumbar la pista local: %+v", snap)
	}
}

func TestPlayStreamCancelsInFlightExtractorPipeWhenSwitchingToLocal(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	started := make(chan struct{})
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		close(started)
		<-ctx.Done()
		return nil, nil, ctx.Err(), ctx.Err()
	}
	t.Cleanup(func() { lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe })

	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), remoteTrack("pipecancel", "Pipe cancel"), source.StreamInfo{
			URL:         forbidden.URL + "/stream.mp3",
			MIME:        "audio/mpeg",
			ExpiresAt:   time.Now().Add(time.Minute),
			FallbackURL: "https://music.youtube.com/watch?v=pipecancel",
			Extractor:   "yt-dlp-fake",
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("la tubería de respaldo no arrancó")
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatalf("Play local error = %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("PlayStream con tubería cancelada = %v, quiero context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayStream no terminó al cancelar la tubería")
	}
	select {
	case err := <-e.Errors():
		t.Fatalf("cancelar la tubería por cambio de pista no debe emitir error: %v", err)
	default:
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("la pista local no quedó activa: %+v", snap)
	}
}

func TestPlayStreamCancelsInFlightPipeWhenStartingAnotherRemote(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()
	e, _ := newTestEngine(t, nil)
	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	started := make(chan struct{})
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		if strings.HasSuffix(target, "first") {
			close(started)
			<-ctx.Done()
			return nil, nil, ctx.Err(), ctx.Err()
		}
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(128), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil, nil, nil
	}
	t.Cleanup(func() { lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe })

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- e.PlayStream(context.Background(), remoteTrack("first", "Primera"), source.StreamInfo{
			URL:         forbidden.URL + "/one.mp3",
			MIME:        "audio/mpeg",
			ExpiresAt:   time.Now().Add(time.Minute),
			FallbackURL: "https://music.youtube.com/watch?v=first",
			Extractor:   "yt-dlp-fake",
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("la tubería de la primera pista no arrancó")
	}
	second := remoteTrack("second", "Segunda")
	if err := e.PlayStream(context.Background(), second, source.StreamInfo{
		URL:         forbidden.URL + "/two.mp3",
		MIME:        "audio/mpeg",
		ExpiresAt:   time.Now().Add(time.Minute),
		FallbackURL: "https://music.youtube.com/watch?v=second",
		Extractor:   "yt-dlp-fake",
	}); err != nil {
		t.Fatalf("PlayStream segunda con primera cancelada error = %v", err)
	}
	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("primera pista cancelada = %v, quiero context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("la primera pista no terminó cancelada")
	}
	select {
	case err := <-e.Errors():
		t.Fatalf("cancelar por nueva pista remota no debe emitir error: %v", err)
	default:
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != second.ID || snap.State != StatePlaying {
		t.Fatalf("la segunda pista remota no quedó activa: %+v", snap)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestPlayStreamRejectsInvalidAndExpiredAndReportsErrors(t *testing.T) {
	e, _ := newTestEngine(t, nil)
	track := remoteTrack("x", "Caducada")

	if err := e.PlayStream(context.Background(), track, source.StreamInfo{}); !errors.Is(err, ErrStreamInvalid) {
		t.Fatalf("PlayStream vacío = %v, quiero ErrStreamInvalid", err)
	}
	if err := receiveError(t, e); !errors.Is(err, ErrStreamInvalid) {
		t.Fatalf("Errors() = %v, quiero ErrStreamInvalid", err)
	}

	expired := source.StreamInfo{
		URL:       "https://example.invalid/a.mp3",
		ExpiresAt: time.Now().Add(-time.Second),
	}
	if err := e.PlayStream(context.Background(), track, expired); !errors.Is(err, ErrStreamExpired) {
		t.Fatalf("PlayStream caducado = %v, quiero ErrStreamExpired", err)
	}
	if err := receiveError(t, e); !errors.Is(err, ErrStreamExpired) {
		t.Fatalf("Errors() = %v, quiero ErrStreamExpired", err)
	}
	if snap := e.Snapshot(); snap.State != StateStopped || snap.HasTrack {
		t.Fatalf("un stream caducado no debe iniciar reproducción: %+v", snap)
	}
}

func TestPlayStreamDecoderFailureDegradesWithoutStoppingCurrent(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		return nil, beep.Format{}, ErrStreamUnsupported
	}
	track := remoteTrack("bad", "Remota rota")
	err := e.PlayStream(context.Background(), track, source.StreamInfo{
		URL:       "https://example.invalid/bad.webm",
		MIME:      "audio/webm",
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if !errors.Is(err, ErrStreamUnsupported) {
		t.Fatalf("PlayStream error = %v, quiero ErrStreamUnsupported", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnsupported) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnsupported", got)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("un fallo remoto no debe tumbar la reproducción local: %+v", snap)
	}
}

func TestNormalizeStreamErrorMapsSourceUnsupportedAndKeepsCause(t *testing.T) {
	srcErr := fmt.Errorf("source: el extractor %q no ofreció audio directo (WebM/M4A/HLS): %w", "yt-dlp", source.ErrUnsupported)
	mapped := NormalizeStreamError(srcErr)
	if !errors.Is(mapped, ErrStreamUnsupported) || !errors.Is(mapped, source.ErrUnsupported) {
		t.Fatalf("mapeo = %v, quiero ErrStreamUnsupported y source.ErrUnsupported", mapped)
	}
	for _, want := range []string{"WebM/M4A/HLS", "MP3/OGG/FLAC"} {
		if !strings.Contains(mapped.Error(), want) {
			t.Fatalf("mapeo sin %q: %v", want, mapped)
		}
	}
	if NormalizeStreamError(nil) != nil {
		t.Fatal("NormalizeStreamError(nil) debe ser nil")
	}
}

func TestPlayStreamMapsSourceUnsupportedWithoutTouchingLocal(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	e.streamDecoder = func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
		return nil, beep.Format{}, fmt.Errorf("%w: solo WebM/M4A/HLS", source.ErrUnsupported)
	}
	track := remoteTrack("unsupported", "Solo WebM")
	err := e.PlayStream(context.Background(), track, source.StreamInfo{
		URL:       "https://example.invalid/audio.webm",
		MIME:      "audio/webm",
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if !errors.Is(err, ErrStreamUnsupported) || !errors.Is(err, source.ErrUnsupported) {
		t.Fatalf("PlayStream error = %v, quiero ErrStreamUnsupported", err)
	}
	if !strings.Contains(err.Error(), "WebM/M4A/HLS") || !strings.Contains(err.Error(), "MP3/OGG/FLAC") {
		t.Fatalf("error poco claro: %v", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnsupported) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnsupported", got)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("un fallo remoto no debe tumbar la reproducción local: %+v", snap)
	}
}

func TestPlayStreamHTTP403ReportsClearErrorAndPreservesLocal(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()
	info := source.StreamInfo{URL: forbidden.URL + "/stream.mp3", MIME: "audio/mpeg"}
	if _, _, err := decodeHTTPStream(context.Background(), info); !errors.Is(err, ErrStreamUnavailable) ||
		!strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), "acceso denegado") {
		t.Fatalf("HTTP 403 = %v, quiero ErrStreamUnavailable claro", err)
	}

	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	track := remoteTrack("forbidden", "403")
	err := e.PlayStream(context.Background(), track, source.StreamInfo{
		URL:       forbidden.URL + "/stream.mp3",
		MIME:      "audio/mpeg",
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("PlayStream 403 = %v, quiero ErrStreamUnavailable con HTTP 403", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnavailable) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnavailable", got)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("un 403 remoto no debe tumbar la reproducción local: %+v", snap)
	}
}

func TestPlayStreamWithRealHTTPDecoderAndHeaders(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(tinyFLACBase64)
	if err != nil {
		t.Fatal(err)
	}
	var gotAuth, gotUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "audio/flac")
		_, _ = w.Write(data)
	}))
	defer server.Close()

	e, _ := newTestEngine(t, nil)
	track := remoteTrack("flac", "FLAC remoto")
	info := source.StreamInfo{
		URL:       server.URL + "/stream",
		MIME:      "audio/flac",
		Codec:     "flac",
		ExpiresAt: time.Now().Add(time.Minute),
		Headers:   map[string]string{"Authorization": "Bearer token"},
	}
	if err := e.PlayStream(context.Background(), track, info); err != nil {
		t.Fatalf("PlayStream FLAC HTTP error = %v", err)
	}
	if gotAuth != "Bearer token" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotUA != "Takt/1.0" {
		t.Fatalf("User-Agent = %q", gotUA)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.ID != track.ID || snap.State != StatePlaying {
		t.Fatalf("estado tras FLAC remoto: %+v", snap)
	}
	if snap.Duration <= 0 {
		t.Fatalf("duración FLAC remota = %v", snap.Duration)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeHTTPStreamWAVOverLocalHTTP(t *testing.T) {
	var gotAuth, gotUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write(tinyWAVBytes(128))
	}))
	defer server.Close()

	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:     server.URL + "/stream",
		Headers: map[string]string{"Authorization": "Bearer wav", "User-Agent": "WAV-UA"},
	})
	if err != nil {
		t.Fatalf("WAV por HTTP error = %v", err)
	}
	defer stream.Close()
	if gotAuth != "Bearer wav" || gotUA != "WAV-UA" {
		t.Fatalf("cabeceras WAV no reenviadas: auth=%q ua=%q", gotAuth, gotUA)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 || format.Precision != 2 {
		t.Fatalf("formato WAV = %+v", format)
	}
	buf := make([][2]float64, 32)
	if n, ok := stream.Stream(buf); !ok || n == 0 {
		t.Fatalf("WAV no decodificó muestras: n=%d ok=%v", n, ok)
	}
}

func TestPlayStreamExpiredOrMissingFFmpegKeepsLocalAndSnapshotResponsive(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	track := remoteTrack("expired", "Caducada")
	if err := e.PlayStream(context.Background(), track, source.StreamInfo{
		URL:       "https://example.invalid/expired.mp3",
		ExpiresAt: time.Now().Add(-time.Second),
	}); !errors.Is(err, ErrStreamExpired) {
		t.Fatalf("PlayStream caducado = %v, quiero ErrStreamExpired", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamExpired) {
		t.Fatalf("Errors() = %v, quiero ErrStreamExpired", got)
	}

	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(string) (string, error) { return "", errors.New("ffmpeg ausente") }
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("sin ffmpeg no debe ejecutarse")
		return nil, nil
	}
	t.Cleanup(func() { lookPathFFmpeg, runFFmpeg = oldLook, oldRun })
	err := e.PlayStream(context.Background(), remoteTrack("hls", "HLS"), source.StreamInfo{
		URL:       "https://hls.invalid/live.m3u8",
		MIME:      "application/vnd.apple.mpegurl",
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("HLS sin ffmpeg = %v, quiero ErrStreamUnsupported claro", err)
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnsupported) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnsupported", got)
	}
	snapCh := make(chan Snapshot, 1)
	go func() { snapCh <- e.Snapshot() }()
	select {
	case snap := <-snapCh:
		if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
			t.Fatalf("pista local alterada: %+v", snap)
		}
		if len(snap.Bars) != DefaultBars {
			t.Fatalf("len(Bars) = %d, quiero %d", len(snap.Bars), DefaultBars)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Snapshot() bloqueado tras errores remotos")
	}
}

func TestDecodeHTTPStreamErrorsAndUnsupportedMIME(t *testing.T) {
	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusNotFound)
	}))
	defer notFound.Close()
	if _, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{URL: notFound.URL}); !errors.Is(err, ErrStreamUnavailable) {
		t.Fatalf("HTTP 404 = %v, quiero ErrStreamUnavailable", err)
	}

	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(string) (string, error) { return "", errors.New("ffmpeg ausente en test") }
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("sin ffmpeg no debe ejecutarse")
		return nil, nil
	}
	defer func() { lookPathFFmpeg, runFFmpeg = oldLook, oldRun }()
	webm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0x02})
	}))
	defer webm.Close()
	if _, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:  webm.URL,
		MIME: "audio/webm",
	}); !errors.Is(err, ErrStreamUnsupported) {
		t.Fatalf("WebM sin ffmpeg = %v, quiero ErrStreamUnsupported", err)
	}

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>no es audio</html>"))
	}))
	defer broken.Close()
	if _, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:  broken.URL,
		MIME: "text/html",
	}); !errors.Is(err, ErrStreamUnsupported) {
		t.Fatalf("HTML = %v, quiero ErrStreamUnsupported", err)
	}

	if _, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{URL: "://mal"}); !errors.Is(err, ErrStreamInvalid) {
		t.Fatalf("URL inválida = %v, quiero ErrStreamInvalid", err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := decodeHTTPStream(cancelCtx, source.StreamInfo{URL: notFound.URL}); err == nil ||
		!strings.Contains(err.Error(), "no disponible") {
		t.Fatalf("contexto cancelado = %v", err)
	}
}

func tinyWAVBytes(samples int) []byte {
	data := make([]byte, samples*4)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, []byte("RIFF"))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	_ = binary.Write(&buf, binary.LittleEndian, []byte("WAVEfmt "))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(44100))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(44100*4))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(4))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	_ = binary.Write(&buf, binary.LittleEndian, []byte("data"))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func installFakeFFmpeg(t *testing.T, run func(ctx context.Context, binary string, args ...string) ([]byte, error)) {
	t.Helper()
	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(file string) (string, error) {
		if file != "ffmpeg" {
			t.Fatalf("LookPath inesperado: %q", file)
		}
		return "ffmpeg-fake", nil
	}
	runFFmpeg = run
	t.Cleanup(func() { lookPathFFmpeg, runFFmpeg = oldLook, oldRun })
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

// init permite usar el propio binario de tests como ffmpeg falso cuando un
// test lo lanza mediante exec.CommandContext con TAKT_FAKE_FFMPEG_HELPER=1.
func helperArgsContain(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func init() {
	args := os.Args[1:]
	if os.Getenv("TAKT_FAKE_YTDLP_HELPER") == "1" &&
		helperArgsContain(args, "-f") && helperArgsContain(args, "-o") {
		if logPath := os.Getenv("TAKT_FAKE_YTDLP_LOG"); logPath != "" {
			if err := os.WriteFile(logPath, []byte(strings.Join(args, "\x00")), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if os.Getenv("TAKT_FAKE_YTDLP_FAIL") == "1" {
			fmt.Fprintln(os.Stderr, "fake yt-dlp: error simulado")
			os.Exit(1)
		}
		_, _ = os.Stdout.Write([]byte("fake-stream-bytes"))
		os.Exit(0)
	}
	if os.Getenv("TAKT_FAKE_FFMPEG_HELPER") != "1" {
		return
	}
	if os.Getenv("TAKT_FAKE_FFMPEG_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "fake ffmpeg: error simulado")
		os.Exit(1)
	}
	if logPath := os.Getenv("TAKT_FAKE_FFMPEG_LOG"); logPath != "" {
		if err := os.WriteFile(logPath, []byte(strings.Join(args, "\x00")), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if os.Getenv("TAKT_FAKE_FFMPEG_REQUIRE_STDIN") == "1" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil || string(data) != "fake-stream-bytes" {
			fmt.Fprintln(os.Stderr, "fake ffmpeg: stdin inesperado")
			os.Exit(1)
		}
	}
	if len(args) > 0 {
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(128), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func TestDecodeHTTPStreamDirectHTTPSFFmpegReceivesURLAndHeaders(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(file string) (string, error) {
		if file != "ffmpeg" {
			t.Fatalf("LookPath inesperado: %q", file)
		}
		return exe, nil
	}
	runFFmpeg = oldRun
	t.Cleanup(func() { lookPathFFmpeg, runFFmpeg = oldLook, oldRun })
	t.Setenv("TAKT_FAKE_FFMPEG_HELPER", "1")
	logPath := filepath.Join(t.TempDir(), "ffmpeg-args.txt")
	t.Setenv("TAKT_FAKE_FFMPEG_LOG", logPath)

	directURL := "https://media.example/140.m4a?token=directo"
	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:   directURL,
		MIME:  "audio/mp4",
		Codec: "aac",
		Headers: map[string]string{
			"User-Agent":    "Mozilla/5.0 TaktTest",
			"Authorization": "Bearer directo",
			"Referer":       "https://music.youtube.com/",
		},
	})
	if err != nil {
		t.Fatalf("fallback directo HTTPS error = %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("no se registraron argumentos de ffmpeg: %v", err)
	}
	args := strings.Split(string(raw), "\x00")
	input := argAfter(args, "-i")
	if input != directURL {
		t.Fatalf("-i = %q, quiero la URL HTTPS directa %q", input, directURL)
	}
	if strings.Contains(input, "m3u8") {
		t.Fatalf("ffmpeg no debe recibir m3u8: %q", input)
	}
	headers := argAfter(args, "-headers")
	for _, want := range []string{
		"User-Agent: Mozilla/5.0 TaktTest",
		"Authorization: Bearer directo",
		"Referer: https://music.youtube.com/",
	} {
		if !strings.Contains(headers, want) {
			t.Fatalf("-headers sin %q: %q", want, headers)
		}
	}
	if strings.Contains(headers, "Takt/1.0") {
		t.Fatalf("-headers no debe sobrescribir User-Agent con Takt/1.0: %q", headers)
	}
	if argAfter(args, "-acodec") != "pcm_s16le" || argAfter(args, "-ar") != "44100" || argAfter(args, "-ac") != "2" {
		t.Fatalf("argumentos WAV/PCM inesperados: %v", args)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 {
		t.Fatalf("formato WAV = %+v", format)
	}
	outPath := args[len(args)-1]
	if err := stream.Close(); err != nil {
		t.Fatalf("Close stream = %v", err)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("WAV temporal no borrado al cerrar: %v", statErr)
	}
}

func TestDecodeHTTPStreamWithFakeFFmpegExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(file string) (string, error) {
		if file != "ffmpeg" {
			t.Fatalf("LookPath inesperado: %q", file)
		}
		return exe, nil
	}
	runFFmpeg = oldRun // exec.CommandContext real contra el binario fake
	t.Cleanup(func() { lookPathFFmpeg, runFFmpeg = oldLook, oldRun })
	t.Setenv("TAKT_FAKE_FFMPEG_HELPER", "1")

	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:     "https://cdn.invalid/live/channel.m3u8",
		MIME:    "audio/webm",
		Codec:   "opus",
		Headers: map[string]string{"Authorization": "Bearer fake", "User-Agent": "FakeUA"},
	})
	if err != nil {
		t.Fatalf("fallback con binario fake error = %v", err)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 {
		t.Fatalf("formato del binario fake = %+v", format)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close stream fake = %v", err)
	}

	t.Setenv("TAKT_FAKE_FFMPEG_FAIL", "1")
	_, _, err = decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:  "https://cdn.invalid/live/channel.m3u8",
		MIME: "application/vnd.apple.mpegurl",
	})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "fake ffmpeg: error simulado") {
		t.Fatalf("fallo del binario fake = %v, quiero ErrStreamUnavailable con stderr", err)
	}
}

func TestDecodeHTTPStreamFFmpegFallbackM4AOpusWebM(t *testing.T) {
	cases := []struct {
		name string
		mime string
	}{
		{name: "m4a", mime: "audio/mp4"},
		{name: "opus-webm", mime: "audio/webm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpHits := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpHits++
				http.Error(w, "no debe hacerse GET previo", http.StatusForbidden)
			}))
			defer server.Close()

			var gotArgs []string
			installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
				gotArgs = append([]string(nil), args...)
				if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(64), 0o644); err != nil {
					t.Fatal(err)
				}
				return nil, nil
			})

			directURL := server.URL + "/media"
			stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
				URL:     directURL,
				MIME:    tc.mime,
				Codec:   map[string]string{"m4a": "aac", "opus-webm": "opus"}[tc.name],
				Headers: map[string]string{"Authorization": "Bearer tok", "User-Agent": "TaktUA"},
			})
			if err != nil {
				t.Fatalf("fallback %s error = %v", tc.name, err)
			}
			if httpHits != 0 {
				t.Fatalf("no debe haber GET previo al fallback ffmpeg: hits=%d", httpHits)
			}
			if argAfter(gotArgs, "-i") != directURL {
				t.Fatalf("ffmpeg debe recibir la URL directa: %v", gotArgs)
			}
			headers := argAfter(gotArgs, "-headers")
			for _, want := range []string{"Authorization: Bearer tok", "User-Agent: TaktUA"} {
				if !strings.Contains(headers, want) {
					t.Fatalf("-headers sin %q: %q", want, headers)
				}
			}
			outPath := gotArgs[len(gotArgs)-1]
			if format.SampleRate != 44100 || format.NumChannels != 2 {
				t.Fatalf("formato WAV de ffmpeg = %+v", format)
			}
			if argAfter(gotArgs, "-acodec") != "pcm_s16le" || argAfter(gotArgs, "-f") != "wav" {
				t.Fatalf("argumentos ffmpeg inesperados: %v", gotArgs)
			}
			_ = stream.Close()
			if _, err := os.Stat(outPath); !os.IsNotExist(err) {
				t.Fatalf("temporal no borrado al cerrar (%q): %v", outPath, err)
			}
		})
	}
}

func TestDecodeHTTPStreamHLSFallbackPassesHeadersAndCleansTemp(t *testing.T) {
	var gotArgs []string
	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		gotArgs = append([]string(nil), args...)
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(32), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil
	})
	hlsURL := "https://cdn.invalid/live/channel.m3u8?token=abc"
	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:  hlsURL,
		MIME: "application/vnd.apple.mpegurl",
		Headers: map[string]string{
			"Authorization": "Bearer hls",
			"User-Agent":    "HLS-UA",
			"Referer":       "https://music.youtube.com/",
		},
	})
	if err != nil {
		t.Fatalf("HLS fallback error = %v", err)
	}
	if argAfter(gotArgs, "-i") != hlsURL {
		t.Fatalf("ffmpeg debe leer la URL HLS: %v", gotArgs)
	}
	headers := argAfter(gotArgs, "-headers")
	for _, want := range []string{"Authorization: Bearer hls", "User-Agent: HLS-UA", "Referer: https://music.youtube.com/"} {
		if !strings.Contains(headers, want) {
			t.Fatalf("-headers sin %q: %q", want, headers)
		}
	}
	if format.SampleRate != 44100 {
		t.Fatalf("formato HLS = %+v", format)
	}
	outPath := gotArgs[len(gotArgs)-1]
	_ = stream.Close()
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("WAV temporal HLS no borrado: %v", err)
	}
}

func TestDecodeHTTPStreamHLSManifestDetectionAndFFmpegErrors(t *testing.T) {
	manifest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n"))
	}))
	defer manifest.Close()

	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(string) (string, error) { return "", errors.New("not found") }
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("sin ffmpeg no debe ejecutarse")
		return nil, nil
	}
	_, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{URL: manifest.URL + "/play", Headers: map[string]string{"User-Agent": "Atajo"}})
	if !errors.Is(err, ErrStreamUnsupported) {
		t.Fatalf("HLS detectado por manifiesto sin ffmpeg = %v", err)
	}
	lookPathFFmpeg, runFFmpeg = oldLook, oldRun

	var capturedInput string
	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		capturedInput = argAfter(args, "-i")
		if capturedInput != manifest.URL+"/play" {
			t.Fatalf("-i = %q", capturedInput)
		}
		return []byte("Error opening input\nHTTP error 403 Forbidden"), errors.New("exit status 1")
	})
	_, _, err = decodeHTTPStream(context.Background(), source.StreamInfo{URL: manifest.URL + "/play"})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "ffmpeg falló") ||
		!strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "Error opening input") {
		t.Fatalf("fallo ffmpeg = %v, quiero ErrStreamUnavailable claro", err)
	}
}

func TestDecodeHTTPStreamMissingFFmpegAndBadOutput(t *testing.T) {
	oldLook, oldRun := lookPathFFmpeg, runFFmpeg
	lookPathFFmpeg = func(string) (string, error) { return "", errors.New("not found") }
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("sin ffmpeg no debe ejecutarse")
		return nil, nil
	}
	_, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:  "https://cdn.invalid/live.m3u8",
		MIME: "application/vnd.apple.mpegurl",
	})
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("ffmpeg ausente = %v, quiero ErrStreamUnsupported claro", err)
	}
	lookPathFFmpeg, runFFmpeg = oldLook, oldRun

	httpHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits++
		_, _ = w.Write([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p'})
	}))
	defer server.Close()
	var inputURL, outPath string
	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		inputURL = argAfter(args, "-i")
		outPath = args[len(args)-1]
		if err := os.WriteFile(outPath, []byte("no es wav"), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil
	})
	_, _, err = decodeHTTPStream(context.Background(), source.StreamInfo{URL: server.URL + "/x", MIME: "audio/mp4"})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "WAV/PCM") {
		t.Fatalf("WAV inválido de ffmpeg = %v, quiero ErrStreamUnavailable claro", err)
	}
	if inputURL != server.URL+"/x" || httpHits != 0 {
		t.Fatalf("ffmpeg debe usar la URL directa sin GET previo: input=%q hits=%d", inputURL, httpHits)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("temporal no borrado tras fallo (%q): %v", outPath, statErr)
	}
}

func TestPlayStreamFFmpegFallbackDoesNotBlockSnapshotOrLocal(t *testing.T) {
	cfg := map[string]fakeStreamConfig{"local": {samples: 44100}}
	e, _ := newTestEngine(t, cfg)
	local := testTrack("local")
	if err := e.SetQueue([]library.Track{local}); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(context.Background(), local); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		close(started)
		<-release
		return []byte("codec not found"), errors.New("exit status 1")
	})
	track := remoteTrack("hls", "HLS")
	done := make(chan error, 1)
	go func() {
		done <- e.PlayStream(context.Background(), track, source.StreamInfo{
			URL:       "https://cdn.invalid/live.m3u8",
			MIME:      "application/vnd.apple.mpegurl",
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("ffmpeg no arrancó")
	}
	snapCh := make(chan Snapshot, 1)
	go func() { snapCh <- e.Snapshot() }()
	select {
	case snap := <-snapCh:
		if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
			t.Fatalf("Snapshot durante ffmpeg inesperado: %+v", snap)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Snapshot() se bloqueó durante el fallback ffmpeg")
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, ErrStreamUnavailable) {
			t.Fatalf("fallo ffmpeg = %v, quiero ErrStreamUnavailable", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayStream no terminó")
	}
	if got := receiveError(t, e); !errors.Is(got, ErrStreamUnavailable) {
		t.Fatalf("Errors() = %v, quiero ErrStreamUnavailable", got)
	}
	snap := e.Snapshot()
	if !snap.HasTrack || snap.Track.Path != "local" || snap.State != StatePlaying {
		t.Fatalf("fallback fallido no debe tumbar la pista local: %+v", snap)
	}
	if len(snap.Bars) != DefaultBars {
		t.Fatalf("len(Bars) = %d, quiero %d", len(snap.Bars), DefaultBars)
	}
}
