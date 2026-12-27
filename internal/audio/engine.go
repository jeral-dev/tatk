package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/vorbis"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

const errorBuffer = 32

type commandKind uint8

const (
	cmdPlay commandKind = iota
	cmdPlayStream
	cmdPlayStreamQueue
	cmdPrepareRemoteChange
	cmdPause
	cmdResume
	cmdToggle
	cmdNext
	cmdPrev
	cmdSeek
	cmdSetVolume
	cmdToggleShuffle
	cmdToggleRepeatOne
	cmdSetRepeatOne
	cmdSetQueue
	cmdStop
	cmdEnded
	cmdStreamError
	cmdClose
)

type command struct {
	kind       commandKind
	ctx        context.Context
	track      library.Track
	tracks     []library.Track
	index      int
	delta      time.Duration
	volume     float64
	enabled    bool
	gen        uint64
	err        error
	streamInfo source.StreamInfo
	decoded    beep.StreamSeekCloser
	format     beep.Format
	reply      chan error
}

// Engine implementa Player: todos los comandos se procesan en una goroutine
// dedicada sobre un canal; el estado se publica mediante Snapshot().
type Engine struct {
	cmdCh     chan command
	errCh     chan error
	doneCh    chan struct{}
	closeOnce sync.Once
	closing   atomic.Bool
	closeErr  error

	sink          audioSink
	decoder       Decoder
	streamDecoder StreamDecoder
	outRate       beep.SampleRate
	bars          int
	meter         *rmsMeter

	// decodeMu serializa las aperturas remotas: una nueva petición cancela y
	// espera a la anterior (incluido su ffmpeg) antes de empezar la suya.
	decodeMu     sync.Mutex
	decodeCancel context.CancelFunc
	decodeDone   chan struct{}

	mu           sync.RWMutex
	queue        []library.Track
	queueIndex   int
	current      library.Track
	hasCurrent   bool
	state        State
	volume       float64
	shuffle      bool
	repeatOne    bool
	shuffleOrder []int
	stream       *trackStream
	streams      map[string]source.StreamInfo
	gen          uint64
	duration     time.Duration
}

var (
	_ Player          = (*Engine)(nil)
	_ StreamPlayer    = (*Engine)(nil)
	_ RepeatOnePlayer = (*Engine)(nil)
)

// NewPlayer crea el reproductor real sobre beep/v2 + speaker.
func NewPlayer() *Engine {
	return newEngine(newSpeakerSink(outputSampleRate), beepDecoder, outputSampleRate, DefaultBars)
}

func newEngine(sink audioSink, decoder Decoder, outRate beep.SampleRate, bars int) *Engine {
	if bars <= 0 {
		bars = DefaultBars
	}
	if outRate <= 0 {
		outRate = outputSampleRate
	}
	e := &Engine{
		cmdCh:         make(chan command, 64),
		errCh:         make(chan error, errorBuffer),
		doneCh:        make(chan struct{}),
		sink:          sink,
		decoder:       decoder,
		streamDecoder: decodeHTTPStream,
		outRate:       outRate,
		bars:          bars,
		meter:         newRMSMeter(bars, float64(outRate)),
		streams:       make(map[string]source.StreamInfo),
		queueIndex:    -1,
		volume:        0.8,
	}
	go e.loop()
	return e
}

// beepDecoder abre .mp3/.ogg/.flac y los decodifica con beep/v2.
func beepDecoder(path string) (beep.StreamSeekCloser, beep.Format, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, beep.Format{}, err
	}
	var (
		streamer beep.StreamSeekCloser
		format   beep.Format
	)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		streamer, format, err = mp3.Decode(f)
	case ".ogg":
		streamer, format, err = vorbis.Decode(f)
	case ".flac":
		streamer, format, err = flac.Decode(f)
	default:
		f.Close()
		return nil, beep.Format{}, library.ErrUnsupportedFormat
	}
	if err != nil {
		f.Close()
		return nil, beep.Format{}, err
	}
	return streamer, format, nil
}

func (e *Engine) loop() {
	defer func() {
		close(e.errCh)
		close(e.doneCh)
	}()
	for {
		cmd := <-e.cmdCh
		if cmd.kind == cmdClose {
			err := e.shutdown()
			if cmd.reply != nil {
				cmd.reply <- err
			}
			return
		}
		err := e.apply(cmd)
		if cmd.reply != nil {
			cmd.reply <- err
		}
	}
}

func (e *Engine) shutdown() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopPlaybackLocked()
	err := e.sink.Close()
	if err != nil {
		err = fmt.Errorf("audio: error al cerrar la salida: %w", err)
	}
	e.closeErr = err
	return err
}

func (e *Engine) do(cmd command) error {
	if e.closing.Load() {
		return ErrClosed
	}
	reply := make(chan error, 1)
	cmd.reply = reply
	select {
	case e.cmdCh <- cmd:
	case <-e.doneCh:
		return ErrClosed
	}
	select {
	case err := <-reply:
		return err
	case <-e.doneCh:
		return ErrClosed
	}
}

func (e *Engine) enqueueInternal(cmd command) {
	select {
	case e.cmdCh <- cmd:
	case <-e.doneCh:
	}
}

func (e *Engine) emitError(err error) {
	if err == nil {
		return
	}
	select {
	case e.errCh <- err:
	default:
	}
}

// --- Comandos públicos (todos pasan por el canal) ---

// cancelPendingDecode cancela la petición remota en curso y espera a que su
// decodificador (y cualquier ffmpeg) termine antes de continuar.
func (e *Engine) cancelPendingDecode() {
	e.decodeMu.Lock()
	cancel := e.decodeCancel
	done := e.decodeDone
	e.decodeMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// beginDecode espera a que no haya otra apertura remota activa y registra un
// contexto cancelable propio para que la siguiente petición pueda cortarla.
func (e *Engine) beginDecode(parent context.Context) (context.Context, func()) {
	if parent == nil {
		parent = context.Background()
	}
	e.decodeMu.Lock()
	for e.decodeDone != nil {
		cancel := e.decodeCancel
		done := e.decodeDone
		e.decodeMu.Unlock()
		if cancel != nil {
			cancel()
		}
		<-done
		e.decodeMu.Lock()
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	e.decodeCancel = cancel
	e.decodeDone = done
	e.decodeMu.Unlock()

	var once sync.Once
	finish := func() {
		once.Do(func() {
			e.decodeMu.Lock()
			if e.decodeDone == done {
				e.decodeCancel = nil
				e.decodeDone = nil
			}
			e.decodeMu.Unlock()
			close(done)
		})
	}
	return ctx, finish
}

func streamCancelError(ctx context.Context, label string) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: tiempo de espera agotado al abrir stream remoto de %q", ErrStreamUnavailable, label)
	}
	return fmt.Errorf("audio: reproducción remota de %q cancelada: %w", label, context.Canceled)
}

func (e *Engine) Play(ctx context.Context, track library.Track) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if e.closing.Load() {
		return ErrClosed
	}
	e.cancelPendingDecode()
	return e.do(command{kind: cmdPlay, ctx: ctx, track: track})
}

// PlayStream reproduce una pista remota a partir de un StreamInfo ya resuelto.
// Rechaza streams vacíos o caducados antes de abrir la salida, cancela/espera
// cualquier apertura remota anterior, libera el stream remoto activo y
// descarga fuera del candado del motor para no bloquear Snapshot(); degrada con
// error claro sin pánico y sin tocar la reproducción local si falla.
func (e *Engine) PlayStream(ctx context.Context, track library.Track, info source.StreamInfo) error {
	if ctx == nil {
		ctx = context.Background()
	}
	label := trackLabel(track)
	if strings.TrimSpace(info.URL) == "" {
		err := fmt.Errorf("%w: %q sin URL", ErrStreamInvalid, label)
		e.emitError(err)
		return err
	}
	if !info.ExpiresAt.IsZero() && !time.Now().Before(info.ExpiresAt) {
		err := fmt.Errorf("%w: %q", ErrStreamExpired, label)
		e.emitError(err)
		return err
	}
	if e.closing.Load() {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return streamCancelError(ctx, label)
	}
	e.cancelPendingDecode()
	_ = e.do(command{kind: cmdPrepareRemoteChange})
	decodeCtx, finish := e.beginDecode(ctx)
	defer finish()

	decoder := e.streamDecoder
	if decoder == nil {
		decoder = decodeHTTPStream
	}
	decoded, format, err := decoder(decodeCtx, info)
	if err != nil {
		if decodeCtx.Err() != nil {
			cancelErr := streamCancelError(decodeCtx, label)
			if !errors.Is(cancelErr, context.Canceled) {
				e.emitError(cancelErr)
			}
			return cancelErr
		}
		wrapped := fmt.Errorf("audio: no se pudo abrir stream remoto de %q: %w", label, NormalizeStreamError(err))
		e.emitError(wrapped)
		return wrapped
	}
	if decoded == nil {
		wrapped := fmt.Errorf("audio: decodificador remoto vacío para %q", label)
		e.emitError(wrapped)
		return wrapped
	}
	if format.SampleRate <= 0 {
		_ = decoded.Close()
		wrapped := fmt.Errorf("audio: formato remoto inválido para %q", label)
		e.emitError(wrapped)
		return wrapped
	}
	safe := &onceCloseStream{StreamSeekCloser: decoded}
	if decodeCtx.Err() != nil {
		_ = safe.Close()
		cancelErr := streamCancelError(decodeCtx, label)
		if !errors.Is(cancelErr, context.Canceled) {
			e.emitError(cancelErr)
		}
		return cancelErr
	}
	if !info.ExpiresAt.IsZero() && !time.Now().Before(info.ExpiresAt) {
		_ = safe.Close()
		wrapped := fmt.Errorf("%w: %q", ErrStreamExpired, label)
		e.emitError(wrapped)
		return wrapped
	}
	err = e.do(command{
		kind:       cmdPlayStream,
		ctx:        decodeCtx,
		track:      track,
		streamInfo: info,
		decoded:    safe,
		format:     format,
	})
	if err != nil {
		_ = safe.Close()
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("audio: reproducción remota de %q cancelada: %w", label, context.Canceled)
		}
	}
	return err
}

func (e *Engine) Pause() error  { return e.do(command{kind: cmdPause}) }
func (e *Engine) Resume() error { return e.do(command{kind: cmdResume}) }

func (e *Engine) Toggle() error {
	if e.closing.Load() {
		return ErrClosed
	}
	e.cancelPendingDecode()
	return e.do(command{kind: cmdToggle})
}

func (e *Engine) Next() error {
	if e.closing.Load() {
		return ErrClosed
	}
	e.cancelPendingDecode()
	return e.do(command{kind: cmdNext})
}

func (e *Engine) Prev() error {
	if e.closing.Load() {
		return ErrClosed
	}
	e.cancelPendingDecode()
	return e.do(command{kind: cmdPrev})
}

func (e *Engine) Seek(delta time.Duration) error {
	return e.do(command{kind: cmdSeek, delta: delta})
}

func (e *Engine) SetVolume(volume float64) error {
	if math.IsNaN(volume) {
		volume = 0
	}
	return e.do(command{kind: cmdSetVolume, volume: clampVolume(volume)})
}

func (e *Engine) ToggleShuffle() error {
	return e.do(command{kind: cmdToggleShuffle})
}

func (e *Engine) ToggleRepeatOne() error {
	return e.do(command{kind: cmdToggleRepeatOne})
}

func (e *Engine) SetRepeatOne(enabled bool) error {
	return e.do(command{kind: cmdSetRepeatOne, enabled: enabled})
}

func (e *Engine) SetQueue(tracks []library.Track) error {
	cp := make([]library.Track, len(tracks))
	copy(cp, tracks)
	return e.do(command{kind: cmdSetQueue, tracks: cp})
}

func (e *Engine) Stop() error {
	if e.closing.Load() {
		return ErrClosed
	}
	e.cancelPendingDecode()
	return e.do(command{kind: cmdStop})
}

func (e *Engine) Errors() <-chan error { return e.errCh }

func (e *Engine) Close() error {
	e.closeOnce.Do(func() {
		e.closing.Store(true)
		e.cancelPendingDecode()
		select {
		case e.cmdCh <- command{kind: cmdClose}:
		case <-e.doneCh:
		}
	})
	<-e.doneCh
	return e.closeErr
}

// Snapshot devuelve una copia inmutable del estado actual.
func (e *Engine) Snapshot() Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()

	snap := Snapshot{
		Track:      e.current,
		HasTrack:   e.hasCurrent,
		State:      e.state,
		Duration:   e.duration,
		Volume:     e.volume,
		Shuffle:    e.shuffle,
		RepeatOne:  e.repeatOne,
		Queue:      append([]library.Track(nil), e.queue...),
		QueueIndex: e.queueIndex,
	}
	if e.stream != nil {
		snap.Position = e.stream.position()
	}
	bars, peak := e.meter.snapshot()
	if len(bars) != e.bars {
		padded := make([]float64, e.bars)
		copy(padded, bars)
		bars = padded
	}
	snap.Bars = bars
	snap.Peak = peak
	return snap
}

// --- Bucle de comandos ---

func (e *Engine) apply(cmd command) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	switch cmd.kind {
	case cmdPlay:
		return e.applyPlayLocked(cmd)
	case cmdPlayStream:
		return e.applyPlayStreamLocked(cmd)
	case cmdPlayStreamQueue:
		return e.applyPlayStreamQueueLocked(cmd)
	case cmdPrepareRemoteChange:
		return e.applyPrepareRemoteChangeLocked()
	case cmdPause:
		if e.state == StatePlaying && e.stream != nil {
			e.stream.setPaused(true)
			e.state = StatePaused
		}
		return nil
	case cmdResume:
		if e.state == StatePaused && e.stream != nil {
			e.stream.setPaused(false)
			e.state = StatePlaying
		}
		return nil
	case cmdToggle:
		return e.applyToggleLocked()
	case cmdNext:
		return e.applyStepLocked(1, true, cmd.ctx)
	case cmdPrev:
		return e.applyStepLocked(-1, true, cmd.ctx)
	case cmdSeek:
		if e.stream == nil || e.state == StateStopped {
			return ErrNoTrack
		}
		return e.stream.seekDelta(cmd.delta)
	case cmdSetVolume:
		v := clampVolume(cmd.volume)
		e.volume = v
		if e.stream != nil {
			e.stream.setVolume(v)
		}
		return nil
	case cmdToggleShuffle:
		e.shuffle = !e.shuffle
		e.rebuildShuffleOrderLocked()
		return nil
	case cmdToggleRepeatOne:
		e.repeatOne = !e.repeatOne
		return nil
	case cmdSetRepeatOne:
		e.repeatOne = cmd.enabled
		return nil
	case cmdSetQueue:
		return e.applySetQueueLocked(cmd.tracks)
	case cmdStop:
		e.stopPlaybackLocked()
		return nil
	case cmdEnded:
		return e.applyEndedLocked(cmd.gen)
	case cmdStreamError:
		return e.applyStreamErrorLocked(cmd.gen, cmd.err)
	default:
		return nil
	}
}

func (e *Engine) applyPrepareRemoteChangeLocked() error {
	// Antes de abrir otro stream remoto se libera el remoto activo; un fallo
	// posterior no toca la pista local, que sigue sonando hasta el cambio.
	if e.hasCurrent && e.stream != nil && e.currentIsRemoteLocked() {
		e.stopPlaybackLocked()
	}
	return nil
}

func (e *Engine) currentIsRemoteLocked() bool {
	if !e.hasCurrent || len(e.streams) == 0 {
		return false
	}
	_, ok := e.streams[streamKey(e.current)]
	return ok
}

func (e *Engine) applyPlayLocked(cmd command) error {
	if cmd.ctx != nil {
		select {
		case <-cmd.ctx.Done():
			return cmd.ctx.Err()
		default:
		}
	}

	// Cambio limpio de pista: se detiene y libera la reproducción actual antes
	// de abrir la nueva pista local.
	e.stopPlaybackLocked()

	idx := e.indexOfTrackLocked(cmd.track)
	if idx < 0 {
		// La pista no está en la cola: se reproduce como cola de una sola pista.
		e.stopPlaybackLocked()
		e.hasCurrent = false
		e.current = library.Track{}
		e.duration = 0
		e.queue = []library.Track{cmd.track}
		e.queueIndex = 0
		e.rebuildShuffleOrderLocked()
		idx = 0
	}
	e.queueIndex = idx

	order := e.playbackOrderLocked()
	pos := indexOfInt(order, idx)
	if pos < 0 {
		pos = 0
	}
	return e.attemptCandidatesLocked(cmd.ctx, rotateOrder(order, pos, len(order)))
}

func (e *Engine) applyPlayStreamLocked(cmd command) error {
	if cmd.ctx != nil {
		select {
		case <-cmd.ctx.Done():
			return cmd.ctx.Err()
		default:
		}
	}
	if cmd.decoded == nil || strings.TrimSpace(cmd.streamInfo.URL) == "" {
		return ErrStreamInvalid
	}
	label := trackLabel(cmd.track)
	if !cmd.streamInfo.ExpiresAt.IsZero() && !time.Now().Before(cmd.streamInfo.ExpiresAt) {
		return fmt.Errorf("%w: %q", ErrStreamExpired, label)
	}

	idx := e.indexOfTrackLocked(cmd.track)
	if idx < 0 {
		e.stopPlaybackLocked()
		e.hasCurrent = false
		e.current = library.Track{}
		e.duration = 0
		e.queue = []library.Track{cmd.track}
		e.queueIndex = 0
		e.rebuildShuffleOrderLocked()
		idx = 0
	}
	e.queueIndex = idx
	key := streamKey(cmd.track)
	if e.streams == nil {
		e.streams = make(map[string]source.StreamInfo)
	}
	e.streams[key] = cmd.streamInfo
	if err := e.startDecodedLocked(idx, cmd.decoded, cmd.format); err != nil {
		delete(e.streams, key)
		e.emitError(err)
		e.state = StateStopped
		e.hasCurrent = false
		e.current = library.Track{}
		e.duration = 0
		return err
	}
	return nil
}

func (e *Engine) applyPlayStreamQueueLocked(cmd command) error {
	if cmd.ctx != nil {
		select {
		case <-cmd.ctx.Done():
			return cmd.ctx.Err()
		default:
		}
	}
	if cmd.decoded == nil || strings.TrimSpace(cmd.streamInfo.URL) == "" {
		return ErrStreamInvalid
	}
	label := "playlist remota"
	if len(cmd.tracks) > 0 {
		idx := cmd.index
		if idx < 0 || idx >= len(cmd.tracks) {
			idx = 0
		}
		label = trackLabel(cmd.tracks[idx])
	}
	if !cmd.streamInfo.ExpiresAt.IsZero() && !time.Now().Before(cmd.streamInfo.ExpiresAt) {
		return fmt.Errorf("%w: %q", ErrStreamExpired, label)
	}
	if len(cmd.tracks) == 0 {
		return ErrEmptyQueue
	}
	idx := cmd.index
	if idx < 0 || idx >= len(cmd.tracks) {
		idx = 0
	}
	// La cola nueva se aplica junto con el stream ya decodificado: un fallo
	// previo de resolución/decodificación nunca toca la pista/cola actual.
	e.queue = append([]library.Track(nil), cmd.tracks...)
	e.queueIndex = idx
	e.rebuildShuffleOrderLocked()
	track := e.queue[idx]
	key := streamKey(track)
	if e.streams == nil {
		e.streams = make(map[string]source.StreamInfo)
	}
	e.streams[key] = cmd.streamInfo
	if err := e.startDecodedLocked(idx, cmd.decoded, cmd.format); err != nil {
		delete(e.streams, key)
		e.emitError(err)
		e.state = StateStopped
		e.hasCurrent = false
		e.current = library.Track{}
		e.duration = 0
		return err
	}
	return nil
}

func (e *Engine) applyToggleLocked() error {
	switch e.state {
	case StatePlaying:
		if e.stream != nil {
			e.stream.setPaused(true)
		}
		e.state = StatePaused
		return nil
	case StatePaused:
		if e.stream != nil {
			e.stream.setPaused(false)
		}
		e.state = StatePlaying
		return nil
	default:
		if len(e.queue) == 0 {
			return ErrEmptyQueue
		}
		order := e.playbackOrderLocked()
		idx := e.queueIndex
		if idx < 0 || idx >= len(e.queue) {
			idx = order[0]
		}
		pos := indexOfInt(order, idx)
		if pos < 0 {
			pos = 0
		}
		e.queueIndex = idx
		return e.attemptCandidatesLocked(context.Background(), rotateOrder(order, pos, len(order)))
	}
}

func (e *Engine) applyStepLocked(direction int, wrap bool, ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(e.queue) == 0 {
		return ErrEmptyQueue
	}
	order := e.playbackOrderLocked()
	n := len(order)
	pos := indexOfInt(order, e.queueIndex)

	if wrap {
		if pos < 0 {
			if direction > 0 {
				pos = -1
			} else {
				pos = n
			}
		}
		candidates := make([]int, 0, n)
		for i := 1; i <= n; i++ {
			idx := ((pos+direction*i)%n + n) % n
			candidates = append(candidates, order[idx])
		}
		return e.attemptCandidatesLocked(ctx, candidates)
	}

	// Fin de cola sin loop: detener conservando la pista actual.
	if direction > 0 {
		if pos < 0 || pos+1 >= n {
			e.stopPlaybackLocked()
			return nil
		}
		candidates := append([]int(nil), order[pos+1:]...)
		return e.attemptCandidatesLocked(ctx, candidates)
	}
	if pos <= 0 {
		e.stopPlaybackLocked()
		return nil
	}
	candidates := make([]int, 0, pos)
	for i := pos - 1; i >= 0; i-- {
		candidates = append(candidates, order[i])
	}
	return e.attemptCandidatesLocked(ctx, candidates)
}

func (e *Engine) applyEndedLocked(gen uint64) error {
	if gen != e.gen || e.stream == nil || e.state != StatePlaying {
		return nil
	}
	if e.repeatOne {
		if idx := e.currentQueueIndexLocked(); idx >= 0 {
			if err := e.attemptCandidatesLocked(context.Background(), []int{idx}); err == nil {
				return nil
			}
		}
	}
	return e.applyStepLocked(1, false, context.Background())
}

// currentQueueIndexLocked devuelve el índice de la pista sonando en la cola,
// prefiriendo queueIndex si sigue apuntando a la pista actual.
func (e *Engine) currentQueueIndexLocked() int {
	if !e.hasCurrent {
		return -1
	}
	if e.queueIndex >= 0 && e.queueIndex < len(e.queue) && sameTrack(e.queue[e.queueIndex], e.current) {
		return e.queueIndex
	}
	return e.indexOfTrackLocked(e.current)
}

func (e *Engine) applyStreamErrorLocked(gen uint64, streamErr error) error {
	if gen != e.gen || e.stream == nil {
		return nil
	}
	if streamErr != nil {
		e.emitError(fmt.Errorf("audio: error al decodificar %q: %w", trackLabel(e.current), streamErr))
	}
	return e.applyStepLocked(1, false, context.Background())
}

func (e *Engine) applySetQueueLocked(tracks []library.Track) error {
	cp := make([]library.Track, len(tracks))
	copy(cp, tracks)
	e.queue = cp

	if e.hasCurrent {
		found := -1
		for i := range cp {
			if sameTrack(cp[i], e.current) {
				found = i
				break
			}
		}
		if found >= 0 {
			e.queueIndex = found
		} else {
			e.stopPlaybackLocked()
			e.hasCurrent = false
			e.current = library.Track{}
			e.duration = 0
			if len(cp) > 0 {
				e.queueIndex = 0
			} else {
				e.queueIndex = -1
			}
		}
	} else {
		if len(cp) > 0 {
			e.queueIndex = 0
		} else {
			e.queueIndex = -1
		}
	}
	e.rebuildShuffleOrderLocked()
	return nil
}

// attemptCandidatesLocked intenta iniciar las pistas en orden; ante fallos de
// decodificación las reporta y continúa con la siguiente (degradación elegante).
func (e *Engine) attemptCandidatesLocked(ctx context.Context, candidates []int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(candidates) == 0 {
		return ErrEmptyQueue
	}
	// La pista anterior se suelta antes de decodificar la siguiente.
	e.stopPlaybackLocked()
	var failures []error
	for _, idx := range candidates {
		if idx < 0 || idx >= len(e.queue) {
			continue
		}
		err := e.tryStartLocked(ctx, idx)
		if err == nil {
			for _, f := range failures {
				e.emitError(f)
			}
			return nil
		}
		failures = append(failures, err)
	}
	if len(failures) == 0 {
		return ErrEmptyQueue
	}
	for _, f := range failures {
		e.emitError(f)
	}
	e.stopPlaybackLocked()
	e.hasCurrent = false
	e.current = library.Track{}
	e.duration = 0
	return failures[len(failures)-1]
}

func (e *Engine) tryStartLocked(ctx context.Context, idx int) error {
	track := e.queue[idx]
	var (
		decoded beep.StreamSeekCloser
		format  beep.Format
		err     error
	)
	if info, ok := e.streams[streamKey(track)]; ok {
		if !info.ExpiresAt.IsZero() && !time.Now().Before(info.ExpiresAt) {
			return fmt.Errorf("audio: stream remoto caducado %q: %w", trackLabel(track), ErrStreamExpired)
		}
		dec := e.streamDecoder
		if dec == nil {
			dec = decodeHTTPStream
		}
		decoded, format, err = dec(ctx, info)
		if err != nil {
			return fmt.Errorf("audio: no se pudo abrir stream remoto %q: %w", trackLabel(track), NormalizeStreamError(err))
		}
	} else {
		decoded, format, err = e.decoder(track.Path)
		if err != nil {
			return fmt.Errorf("audio: no se pudo decodificar %q: %w", track.Path, err)
		}
	}
	if decoded == nil {
		return fmt.Errorf("audio: decodificador vacío para %q", trackLabel(track))
	}
	if format.SampleRate <= 0 {
		_ = decoded.Close()
		return fmt.Errorf("audio: formato inválido para %q", trackLabel(track))
	}
	return e.startDecodedLocked(idx, decoded, format)
}

func (e *Engine) startDecodedLocked(idx int, decoded beep.StreamSeekCloser, format beep.Format) error {
	track := e.queue[idx]
	duration := track.Duration
	if decoded.Len() > 0 {
		duration = samplesToDuration(int64(decoded.Len()), format.SampleRate)
	}
	if duration < 0 {
		duration = 0
	}

	// Detener la pista anterior solo cuando la nueva ya decodificó.
	e.stopPlaybackLocked()
	gen := e.gen
	st := newTrackStream(
		decoded,
		format,
		e.outRate,
		e.meter,
		e.volume,
		duration,
		gen,
		func(g uint64) {
			e.enqueueInternal(command{kind: cmdEnded, gen: g})
		},
		func(g uint64, streamErr error) {
			e.enqueueInternal(command{kind: cmdStreamError, gen: g, err: streamErr})
		},
	)
	if err := e.sink.Play(st); err != nil {
		_ = st.Close()
		e.state = StateStopped
		return fmt.Errorf("audio: no se pudo iniciar la salida para %q: %w", trackLabel(track), err)
	}

	e.stream = st
	e.current = track
	e.hasCurrent = true
	e.queueIndex = idx
	e.duration = duration
	e.state = StatePlaying
	return nil
}

func (e *Engine) stopPlaybackLocked() {
	e.gen++ // invalida callbacks de streams anteriores
	e.sink.Stop()
	if e.stream != nil {
		_ = e.stream.Close()
		e.stream = nil
	}
	e.state = StateStopped
	e.meter.reset()
}

// --- Utilidades internas ---

func (e *Engine) playbackOrderLocked() []int {
	n := len(e.queue)
	if n == 0 {
		return nil
	}
	if e.shuffle && len(e.shuffleOrder) == n {
		order := make([]int, n)
		copy(order, e.shuffleOrder)
		return order
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	return order
}

func (e *Engine) rebuildShuffleOrderLocked() {
	n := len(e.queue)
	if !e.shuffle || n == 0 {
		e.shuffleOrder = nil
		return
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := rand.IntN(i + 1)
		order[i], order[j] = order[j], order[i]
	}
	e.shuffleOrder = order
}

func streamKey(track library.Track) string {
	if track.ID != "" {
		return "id:" + track.ID
	}
	if track.Path != "" {
		return "path:" + track.Path
	}
	return "title:" + track.Title + "|" + track.Artist
}

func trackLabel(track library.Track) string {
	if p := strings.TrimSpace(track.Path); p != "" {
		return p
	}
	if t := strings.TrimSpace(track.Title); t != "" {
		return t
	}
	if id := strings.TrimSpace(track.ID); id != "" {
		return id
	}
	return "pista"
}

func (e *Engine) indexOfTrackLocked(track library.Track) int {
	for i := range e.queue {
		if sameTrack(e.queue[i], track) {
			return i
		}
	}
	return -1
}

func sameTrack(a, b library.Track) bool {
	if a.Path != "" && b.Path != "" {
		return a.Path == b.Path
	}
	if a.ID != "" && b.ID != "" {
		return a.ID == b.ID
	}
	return a.Path == b.Path && a.Title == b.Title && a.Album == b.Album
}

func indexOfInt(order []int, value int) int {
	for i, v := range order {
		if v == value {
			return i
		}
	}
	return -1
}

func rotateOrder(order []int, start, count int) []int {
	n := len(order)
	if n == 0 || count <= 0 {
		return nil
	}
	if count > n {
		count = n
	}
	out := make([]int, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, order[(start+i)%n])
	}
	return out
}

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
