package audio

import (
	"math"
	"sync"
)

// rmsMeter calcula una envolvente ligera sin FFT: un banco de biquads
// bandpass (espaciado logarítmico) y RMS/pico por ventana PCM.
type rmsMeter struct {
	mu         sync.Mutex
	bands      []biquad
	energies   []float64
	bars       []float64
	peak       float64
	sampleRate float64
}

type biquad struct {
	b0, b1, b2 float64
	a1, a2     float64
	x1, x2     float64
	y1, y2     float64
}

func (b *biquad) step(x float64) float64 {
	y := b.b0*x + b.b1*b.x1 + b.b2*b.x2 - b.a1*b.y1 - b.a2*b.y2
	b.x2, b.x1 = b.x1, x
	b.y2, b.y1 = b.y1, y
	return y
}

func newRMSMeter(bars int, sampleRate float64) *rmsMeter {
	if bars < 1 {
		bars = DefaultBars
	}
	if sampleRate <= 0 {
		sampleRate = float64(outputSampleRate)
	}
	const (
		minFreq = 60.0
		maxFreq = 12000.0
		q       = 1.4
	)
	m := &rmsMeter{
		bands:      make([]biquad, bars),
		energies:   make([]float64, bars),
		bars:       make([]float64, bars),
		sampleRate: sampleRate,
	}
	nyquistLimit := sampleRate * 0.45
	for i := 0; i < bars; i++ {
		frac := 0.0
		if bars > 1 {
			frac = float64(i) / float64(bars-1)
		}
		freq := minFreq * math.Pow(maxFreq/minFreq, frac)
		if freq > nyquistLimit {
			freq = nyquistLimit
		}
		w0 := 2 * math.Pi * freq / sampleRate
		sin := math.Sin(w0)
		cos := math.Cos(w0)
		alpha := sin / (2 * q)
		a0 := 1 + alpha
		m.bands[i] = biquad{
			b0: alpha / a0,
			b1: 0,
			b2: -alpha / a0,
			a1: (-2 * cos) / a0,
			a2: (1 - alpha) / a0,
		}
	}
	return m
}

// process actualiza las barras RMS y el pico con los samples ya leídos.
func (m *rmsMeter) process(samples [][2]float64) {
	if len(samples) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	clear(m.energies)
	peak := 0.0
	for i := range samples {
		x := (samples[i][0] + samples[i][1]) * 0.5
		if ax := math.Abs(x); ax > peak {
			peak = ax
		}
		for b := range m.bands {
			y := m.bands[b].step(x)
			m.energies[b] += y * y
		}
	}

	invN := 1.0 / float64(len(samples))
	for b := range m.bars {
		raw := math.Sqrt(m.energies[b] * invN)
		if raw > 1 {
			raw = 1
		}
		prev := m.bars[b]
		factor := 0.65 // ataque rápido
		if raw < prev {
			factor = 0.12 // liberación suave
		}
		m.bars[b] = prev + (raw-prev)*factor
		if m.bars[b] < 0 {
			m.bars[b] = 0
		}
	}
	if peak > 1 {
		peak = 1
	}
	if peak > m.peak {
		m.peak = peak
	} else {
		m.peak *= 0.88
	}
}

// decay hace caer la envolvente durante pausas sin PCM nuevo.
func (m *rmsMeter) decay() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.bars {
		m.bars[i] *= 0.90
	}
	m.peak *= 0.88
}

func (m *rmsMeter) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.energies)
	clear(m.bars)
	for i := range m.bands {
		m.bands[i].x1, m.bands[i].x2 = 0, 0
		m.bands[i].y1, m.bands[i].y2 = 0, 0
	}
	m.peak = 0
}

func (m *rmsMeter) snapshot() ([]float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bars := make([]float64, len(m.bars))
	copy(bars, m.bars)
	return bars, m.peak
}
