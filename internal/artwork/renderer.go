package artwork

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"image/color"
)

const (
	UpperHalfBlock = "▀"
	LowerHalfBlock = "▄"
)

var ErrNoArtwork = errors.New("artwork: pista sin portada")

// ArtworkRenderer pinta portadas por celdas usando half-blocks (▀/▄).
type ArtworkRenderer interface {
	// Render convierte img en filas de ANSI TrueColor (cols x rows celdas).
	Render(img image.Image, cols, rows int) []string
	// RenderKeyed igual que Render, cacheando por key + dimensiones.
	RenderKeyed(key string, img image.Image, cols, rows int) []string
	// RenderFile carga una portada desde disco y la renderiza.
	RenderFile(path string, cols, rows int) ([]string, error)
	// RenderBytes decodifica una portada embebida (tag) y la renderiza.
	RenderBytes(key string, data []byte, cols, rows int) ([]string, error)
	// Placeholder devuelve un marco ASCII limpio cuando no hay portada.
	Placeholder(cols, rows int) []string
}

type cacheKey struct {
	key  string
	cols int
	rows int
}

// Renderer implementa ArtworkRenderer con caché LRU pequeña y resize propio.
type Renderer struct {
	mu      sync.Mutex
	max     int
	entries map[cacheKey][]string
	order   []cacheKey
}

var _ ArtworkRenderer = (*Renderer)(nil)

func NewRenderer() *Renderer {
	return &Renderer{
		max:     16,
		entries: make(map[cacheKey][]string),
	}
}

func (r *Renderer) Render(img image.Image, cols, rows int) []string {
	return r.RenderKeyed("", img, cols, rows)
}

func (r *Renderer) RenderKeyed(key string, img image.Image, cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	if img == nil {
		return Placeholder(cols, rows)
	}
	cacheKeyName := ""
	if key != "" {
		cacheKeyName = "img:" + key
		if lines, ok := r.cacheGet(cacheKeyName, cols, rows); ok {
			return lines
		}
	}
	lines := renderImage(img, cols, rows)
	if cacheKeyName != "" {
		r.cachePut(cacheKeyName, cols, rows, lines)
	}
	return lines
}

func (r *Renderer) RenderFile(path string, cols, rows int) ([]string, error) {
	if cols <= 0 || rows <= 0 {
		return nil, nil
	}
	if path == "" {
		return Placeholder(cols, rows), nil
	}
	cacheKeyName := "file:" + filepath.Clean(path)
	if lines, ok := r.cacheGet(cacheKeyName, cols, rows); ok {
		return lines, nil
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			lines := Placeholder(cols, rows)
			r.cachePut(cacheKeyName, cols, rows, lines)
			return lines, nil
		}
		return Placeholder(cols, rows), fmt.Errorf("artwork: no se pudo abrir %q: %w", path, err)
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return Placeholder(cols, rows), fmt.Errorf("artwork: no se pudo decodificar %q: %w", path, err)
	}
	lines := renderImage(img, cols, rows)
	r.cachePut(cacheKeyName, cols, rows, lines)
	return lines, nil
}

func (r *Renderer) RenderBytes(key string, data []byte, cols, rows int) ([]string, error) {
	if cols <= 0 || rows <= 0 {
		return nil, nil
	}
	if len(data) == 0 {
		return Placeholder(cols, rows), nil
	}
	cacheKeyName := ""
	if key != "" {
		cacheKeyName = "bytes:" + key
		if lines, ok := r.cacheGet(cacheKeyName, cols, rows); ok {
			return lines, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Placeholder(cols, rows), fmt.Errorf("artwork: no se pudo decodificar la carátula embebida: %w", err)
	}
	lines := renderImage(img, cols, rows)
	if cacheKeyName != "" {
		r.cachePut(cacheKeyName, cols, rows, lines)
	}
	return lines, nil
}

// Placeholder devuelve rows líneas ASCII de exactamente cols caracteres.
func (r *Renderer) Placeholder(cols, rows int) []string {
	return Placeholder(cols, rows)
}

func Placeholder(cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	lines := make([]string, rows)
	if cols < 4 || rows < 3 {
		fill := strings.Repeat("-", cols)
		for i := range lines {
			lines[i] = fill
		}
		return lines
	}

	border := "+" + strings.Repeat("-", cols-2) + "+"
	lines[0] = border
	lines[rows-1] = border

	inner := cols - 2
	label := ""
	if inner >= len("SIN PORTADA") {
		label = "SIN PORTADA"
	} else if inner >= len("ART") {
		label = "ART"
	}
	labelRow := (rows - 1) / 2
	for row := 1; row < rows-1; row++ {
		content := strings.Repeat(" ", inner)
		if row == labelRow && label != "" {
			left := (inner - len(label)) / 2
			right := inner - len(label) - left
			content = strings.Repeat(" ", left) + label + strings.Repeat(" ", right)
		}
		lines[row] = "|" + content + "|"
	}
	return lines
}

func renderImage(img image.Image, cols, rows int) []string {
	if img == nil || img.Bounds().Empty() {
		return Placeholder(cols, rows)
	}
	pixels := resizeRGBA(img, cols, rows*2)
	return encodeHalfBlocks(pixels, cols, rows)
}

func encodeHalfBlocks(pixels []color.RGBA, cols, rows int) []string {
	lines := make([]string, rows)
	var b strings.Builder
	b.Grow(cols * 48)
	for row := 0; row < rows; row++ {
		b.Reset()
		topRow := (row * 2) * cols
		bottomRow := (row*2 + 1) * cols
		for col := 0; col < cols; col++ {
			top := pixels[topRow+col]
			bottom := pixels[bottomRow+col]
			writeTrueColor(&b, 38, top)
			writeTrueColor(&b, 48, bottom)
			b.WriteString(UpperHalfBlock)
		}
		b.WriteString("\x1b[0m")
		lines[row] = b.String()
	}
	return lines
}

func writeTrueColor(b *strings.Builder, layer int, c color.RGBA) {
	b.WriteString("\x1b[")
	b.WriteString(strconv.Itoa(layer))
	b.WriteString(";2;")
	b.WriteString(strconv.Itoa(int(c.R)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(c.G)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(c.B)))
	b.WriteByte('m')
}

// resizeRGBA redimensiona con interpolación bilineal propia (sin CGO).
// Las imágenes con alfa se componen sobre negro porque RGBA() es premultiplicado.
func resizeRGBA(img image.Image, width, height int) []color.RGBA {
	if width <= 0 || height <= 0 || img == nil {
		return nil
	}
	out := make([]color.RGBA, width*height)
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return out
	}

	type axisSample struct {
		i0, i1 int
		frac   float64
	}
	xs := make([]axisSample, width)
	for x := 0; x < width; x++ {
		i0, i1, f := destCoord(x, width, sw)
		xs[x] = axisSample{i0, i1, f}
	}

	for y := 0; y < height; y++ {
		y0, y1, fy := destCoord(y, height, sh)
		for x := 0; x < width; x++ {
			x0, x1, fx := xs[x].i0, xs[x].i1, xs[x].frac
			c00 := rgbaAt(img, bounds.Min.X+x0, bounds.Min.Y+y0)
			c10 := rgbaAt(img, bounds.Min.X+x1, bounds.Min.Y+y0)
			c01 := rgbaAt(img, bounds.Min.X+x0, bounds.Min.Y+y1)
			c11 := rgbaAt(img, bounds.Min.X+x1, bounds.Min.Y+y1)
			out[y*width+x] = bilinearRGBA(c00, c10, c01, c11, fx, fy)
		}
	}
	return out
}

func destCoord(dstIndex, dstLen, srcLen int) (i0, i1 int, frac float64) {
	if srcLen <= 1 || dstLen <= 0 {
		return 0, 0, 0
	}
	pos := (float64(dstIndex)+0.5)*float64(srcLen)/float64(dstLen) - 0.5
	if pos < 0 {
		pos = 0
	}
	maxPos := float64(srcLen - 1)
	if pos > maxPos {
		pos = maxPos
	}
	i0 = int(pos)
	i1 = i0 + 1
	if i1 >= srcLen {
		i1 = srcLen - 1
	}
	frac = pos - float64(i0)
	return i0, i1, frac
}

func rgbaAt(img image.Image, x, y int) color.RGBA {
	r, g, b, _ := img.At(x, y).RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
}

func bilinearRGBA(c00, c10, c01, c11 color.RGBA, fx, fy float64) color.RGBA {
	lerp := func(a, b, t float64) float64 { return a + (b-a)*t }
	return color.RGBA{
		R: clampByte(lerp(lerp(float64(c00.R), float64(c10.R), fx), lerp(float64(c01.R), float64(c11.R), fx), fy)),
		G: clampByte(lerp(lerp(float64(c00.G), float64(c10.G), fx), lerp(float64(c01.G), float64(c11.G), fx), fy)),
		B: clampByte(lerp(lerp(float64(c00.B), float64(c10.B), fx), lerp(float64(c01.B), float64(c11.B), fx), fy)),
		A: 255,
	}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// --- Caché LRU mínima ---

func (r *Renderer) cacheGet(key string, cols, rows int) ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[cacheKey][]string)
	}
	ck := cacheKey{key: key, cols: cols, rows: rows}
	lines, ok := r.entries[ck]
	if !ok {
		return nil, false
	}
	for i, k := range r.order {
		if k == ck {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	r.order = append(r.order, ck)
	return cloneLines(lines), true
}

func (r *Renderer) cachePut(key string, cols, rows int, lines []string) {
	if len(lines) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[cacheKey][]string)
	}
	maxEntries := r.max
	if maxEntries <= 0 {
		maxEntries = 16
	}
	ck := cacheKey{key: key, cols: cols, rows: rows}
	if _, exists := r.entries[ck]; !exists {
		for len(r.entries) >= maxEntries && len(r.order) > 0 {
			old := r.order[0]
			r.order = r.order[1:]
			delete(r.entries, old)
		}
		r.order = append(r.order, ck)
	}
	r.entries[ck] = cloneLines(lines)
}

func cloneLines(lines []string) []string {
	out := make([]string, len(lines))
	copy(out, lines)
	return out
}
