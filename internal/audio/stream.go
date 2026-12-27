package audio

import (
	"fmt"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
)

// samplesToDuration convierte samples a duración sin usar int de 32 bits.
func samplesToDuration(samples int64, rate beep.SampleRate) time.Duration {
	if rate <= 0 || samples <= 0 {
		return 0
	}
	return time.Duration(samples) * time.Second / time.Duration(rate)
}

func durationToSamples(d time.Duration, rate beep.SampleRate) int64 {
	if rate <= 0 || d <= 0 {
		return 0
	}
	return int64(d) * int64(rate) / int64(time.Second)
}

// trackStream envuelve el decodificador: remuestrea a la frecuencia de salida,
// aplica volumen, respeta pausa, expone posición/duración y alimenta el medidor
// RMS sobre el PCM efectivamente leído.
type trackStream struct {
	mu            sync.Mutex
	decoded       beep.StreamSeekCloser
	format        beep.Format
	outRate       beep.SampleRate
	source        beep.Streamer
	meter         *rmsMeter
	volume        float64
	paused        bool
	closed        bool
	drained       bool
	endedReported bool
	errorReported bool
	posSamples    int64
	duration      time.Duration
	gen           uint64
	onEnded       func(gen uint64)
	onError       func(gen uint64, err error)
}

func newTrackStream(
	decoded beep.StreamSeekCloser,
	format beep.Format,
	outRate beep.SampleRate,
	meter *rmsMeter,
	volume float64,
	duration time.Duration,
	gen uint64,
	onEnded func(gen uint64),
	onError func(gen uint64, err error),
) *trackStream {
	t := &trackStream{
		decoded:    decoded,
		format:     format,
		outRate:    outRate,
		meter:      meter,
		volume:     volume,
		duration:   duration,
		gen:        gen,
		onEnded:    onEnded,
		onError:    onError,
		posSamples: 0,
	}
	t.source = t.wrapSource()
	return t
}

func (t *trackStream) wrapSource() beep.Streamer {
	if t.format.SampleRate == t.outRate {
		return t.decoded
	}
	return beep.Resample(4, t.format.SampleRate, t.outRate, t.decoded)
}

func (t *trackStream) Stream(samples [][2]float64) (n int, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed || t.drained {
		return 0, false
	}
	if t.paused {
		clear(samples)
		if t.meter != nil {
			t.meter.decay()
		}
		return len(samples), true
	}

	n, ok = t.source.Stream(samples)
	if n > 0 {
		if t.volume != 1 {
			for i := 0; i < n; i++ {
				samples[i][0] *= t.volume
				samples[i][1] *= t.volume
			}
		}
		t.posSamples += int64(n)
		if t.meter != nil {
			t.meter.process(samples[:n])
		}
	}
	// beep.Mixer retira el streamer en cuanto una lectura devuelve menos
	// muestras de las pedidas, aunque ok siga siendo true (mp3, flac y el
	// resampler devuelven un último bloque parcial). Detectamos el final aquí
	// para no depender de una lectura posterior que el mixer ya no hará.
	if !ok || n < len(samples) {
		t.drained = true
		if err := t.source.Err(); err != nil {
			if !t.errorReported {
				t.errorReported = true
				if t.onError != nil {
					t.onError(t.gen, err)
				}
			}
		} else if !t.endedReported {
			t.endedReported = true
			if t.onEnded != nil {
				t.onEnded(t.gen)
			}
		}
	}
	return n, ok
}

// Err se mantiene nil deliberadamente: los errores se reportan por callback para
// no romper el hilo de salida del speaker; el streamer simplemente se drena.
func (t *trackStream) Err() error {
	return nil
}

func (t *trackStream) setPaused(paused bool) {
	t.mu.Lock()
	t.paused = paused
	t.mu.Unlock()
}

func (t *trackStream) setVolume(volume float64) {
	t.mu.Lock()
	t.volume = volume
	t.mu.Unlock()
}

func (t *trackStream) position() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return samplesToDuration(t.posSamples, t.outRate)
}

func (t *trackStream) seekDelta(delta time.Duration) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrClosed
	}
	if t.duration <= 0 || t.decoded == nil {
		return nil
	}

	current := samplesToDuration(t.posSamples, t.outRate)
	target := current + delta
	if target < 0 {
		target = 0
	}
	if target > t.duration {
		target = t.duration
	}

	srcLen := int64(t.decoded.Len())
	srcPos := durationToSamples(target, t.format.SampleRate)
	if srcPos < 0 {
		srcPos = 0
	}
	if srcLen > 0 && srcPos > srcLen {
		srcPos = srcLen
	}
	if err := t.decoded.Seek(int(srcPos)); err != nil {
		// Algunos decodificadores no aceptan seek exactamente a Len().
		if srcLen > 0 && srcPos >= srcLen {
			if err2 := t.decoded.Seek(int(srcLen - 1)); err2 != nil {
				return fmt.Errorf("audio: seek: %w", err)
			}
		} else {
			return fmt.Errorf("audio: seek: %w", err)
		}
	}

	t.posSamples = durationToSamples(target, t.outRate)
	t.source = t.wrapSource()
	t.drained = false
	t.endedReported = false
	t.errorReported = false
	if t.meter != nil {
		t.meter.reset()
	}
	return nil
}

func (t *trackStream) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	if t.decoded != nil {
		return t.decoded.Close()
	}
	return nil
}
