package audio

import (
	"fmt"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/speaker"
)

// audioSink abstrae la salida física para poder usar un sink falso en tests.
type audioSink interface {
	Play(streamer beep.Streamer) error
	Stop()
	Close() error
}

type speakerSink struct {
	mu          sync.Mutex
	sampleRate  beep.SampleRate
	bufferSize  int
	initialized bool
	initErr     error
}

func newSpeakerSink(rate beep.SampleRate) *speakerSink {
	buffer := int(rate.N(time.Second / 10))
	if buffer < 512 {
		buffer = 512
	}
	return &speakerSink{
		sampleRate: rate,
		bufferSize: buffer,
	}
}

func (s *speakerSink) ensureInit() error {
	if s.initialized {
		return nil
	}
	if s.initErr != nil {
		return s.initErr
	}
	if err := speaker.Init(s.sampleRate, s.bufferSize); err != nil {
		s.initErr = fmt.Errorf("audio: no se pudo inicializar la salida: %w", err)
		return s.initErr
	}
	s.initialized = true
	return nil
}

func (s *speakerSink) Play(streamer beep.Streamer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureInit(); err != nil {
		return err
	}
	// speaker.Clear y speaker.Play ya bloquean su propio mixer internamente.
	speaker.Clear()
	speaker.Play(streamer)
	return nil
}

func (s *speakerSink) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		speaker.Clear()
	}
}

func (s *speakerSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		speaker.Clear()
		speaker.Close()
		s.initialized = false
	}
	return nil
}
