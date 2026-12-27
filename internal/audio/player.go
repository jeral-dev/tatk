package audio

import (
	"context"
	"errors"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

const (
	// DefaultBars es la cantidad de barras de la envolvente reactiva (16-32).
	DefaultBars = 24
	// outputSampleRate es la frecuencia fija de salida; las pistas se remuestrean.
	outputSampleRate = beep.SampleRate(44100)
)

type State uint8

const (
	StateStopped State = iota
	StatePlaying
	StatePaused
)

// Snapshot es una vista inmutable y segura del estado del reproductor.
type Snapshot struct {
	Track      library.Track
	HasTrack   bool
	State      State
	Position   time.Duration
	Duration   time.Duration
	Volume     float64
	Shuffle    bool
	RepeatOne  bool
	Queue      []library.Track
	QueueIndex int
	Bars       []float64
	Peak       float64
}

// Player es el contrato de reproducción de audio de alto nivel.
type Player interface {
	Play(ctx context.Context, track library.Track) error
	Pause() error
	Resume() error
	Toggle() error
	Next() error
	Prev() error
	Seek(delta time.Duration) error
	SetVolume(volume float64) error
	ToggleShuffle() error
	SetQueue(tracks []library.Track) error
	Stop() error

	Snapshot() Snapshot
	Errors() <-chan error
	Close() error
}

// StreamPlayer amplía Player con reproducción directa de streams remotos ya
// resueltos por una fuente (por ejemplo YouTube Music). Se mantiene separado
// de Player para no romper implementaciones existentes.
type StreamPlayer interface {
	Player
	PlayStream(ctx context.Context, track library.Track, info source.StreamInfo) error
}

// RepeatOnePlayer amplía Player con el modo de repetición de una sola pista.
// Se mantiene separado de Player para no romper implementaciones existentes.
type RepeatOnePlayer interface {
	Player
	ToggleRepeatOne() error
	SetRepeatOne(enabled bool) error
}

// Decoder es la costura de decodificación: mp3, vorbis y flac sobre beep/v2.
type Decoder func(path string) (beep.StreamSeekCloser, beep.Format, error)

// StreamDecoder abre y decodifica un StreamInfo remoto. Es inyectable para
// pruebas y para futuros decodificadores.
type StreamDecoder func(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error)

var (
	ErrClosed            = errors.New("audio: reproductor cerrado")
	ErrEmptyQueue        = errors.New("audio: cola vacía")
	ErrNoTrack           = errors.New("audio: no hay pista activa")
	ErrStreamInvalid     = errors.New("audio: stream remoto inválido")
	ErrStreamExpired     = errors.New("audio: stream remoto caducado")
	ErrStreamUnavailable = errors.New("audio: stream remoto no disponible")
	ErrStreamUnsupported = errors.New("audio: formato de stream remoto no soportado")
)
