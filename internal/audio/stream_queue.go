package audio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

// StreamQueuePlayer amplía StreamPlayer con el encolado atómico de listas
// remotas: la cola y el StreamInfo de la primera pista solo se aplican cuando
// el stream decodificó, para no alterar la reproducción local si falla.
type StreamQueuePlayer interface {
	StreamPlayer
	PlayStreamQueue(ctx context.Context, queue []library.Track, index int, info source.StreamInfo) error
	RegisterStream(track library.Track, info source.StreamInfo) error
}

var _ StreamQueuePlayer = (*Engine)(nil)

// RegisterStream guarda el StreamInfo resuelto de una pista remota para que la
// auto-avanzada de la cola pueda abrirla sin volver a resolver.
func (e *Engine) RegisterStream(track library.Track, info source.StreamInfo) error {
	if strings.TrimSpace(info.URL) == "" {
		return ErrStreamInvalid
	}
	if !info.ExpiresAt.IsZero() && !time.Now().Before(info.ExpiresAt) {
		return fmt.Errorf("%w: %q", ErrStreamExpired, trackLabel(track))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.streams == nil {
		e.streams = make(map[string]source.StreamInfo)
	}
	e.streams[streamKey(track)] = info
	return nil
}

// PlayStreamQueue reproduce index de queue usando info para la primera pista.
// La decodificación ocurre fuera del candado del motor para que Snapshot()
// siga respondiendo; si falla, la reproducción actual queda intacta.
func (e *Engine) PlayStreamQueue(ctx context.Context, queue []library.Track, index int, info source.StreamInfo) error {
	if ctx == nil {
		ctx = context.Background()
	}
	label := "playlist remota"
	if index >= 0 && index < len(queue) {
		label = trackLabel(queue[index])
	}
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
	if len(queue) == 0 {
		return ErrEmptyQueue
	}
	if index < 0 || index >= len(queue) {
		index = 0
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
	cp := make([]library.Track, len(queue))
	copy(cp, queue)
	err = e.do(command{
		kind:       cmdPlayStreamQueue,
		ctx:        decodeCtx,
		tracks:     cp,
		index:      index,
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
