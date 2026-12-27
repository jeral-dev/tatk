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
	// Recorta barras negras obvias (habituales en miniaturas de YouTube)
	// antes de escalar al grid exacto de celdas: cols x (rows*2) píxeles.
	img = cropBlackBars(img)
	pixels := resizeRGBA(img, cols, rows*2)
	return encodeHalfBlocks(pixels, cols, rows)
}

const blackBarChannelThreshold = 24

// cropBlackBars elimina filas completamente negras (o casi negras) en los
// bordes superior e inferior, siempre que quede contenido visible. Los píxeles
// transparentes no se consideran barra negra para no recortar PNG con alfa.
func cropBlackBars(img image.Image) image.Image {
	if img == nil {
		return img
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	top := 0
	for top < h && isBlackBarRow(img, bounds.Min.X, bounds.Min.Y+top, w) {
		top++
	}
	if top >= h {
		return img
	}
	bottom := 0
	for bottom < h-top && isBlackBarRow(img, bounds.Min.X, bounds.Min.Y+h-1-bottom, w) {
		bottom++
	}
	if top == 0 && bottom == 0 {
		return img
	}
	rect := image.Rect(bounds.Min.X, bounds.Min.Y+top, bounds.Max.X, bounds.Max.Y-bottom)
	if rect.Dy() <= 0 {
		return img
	}
	return croppedImage{img: img, rect: rect}
}

type croppedImage struct {
	img  image.Image
	rect image.Rectangle
}

func (c croppedImage) ColorModel() color.Model { return c.img.ColorModel() }
func (c croppedImage) Bounds() image.Rectangle { return c.rect }
func (c croppedImage) At(x, y int) color.Color { return c.img.At(x, y) }

func isBlackBarRow(img image.Image, x0, y, width int) bool {
	if width <= 0 {
		return false
	}
	dark := 0
	for x := 0; x < width; x++ {
		r, g, b, a := img.At(x0+x, y).RGBA()
		if a < 0x8000 {
			continue
		}
		if uint8(r>>8) <= blackBarChannelThreshold &&
			uint8(g>>8) <= blackBarChannelThreshold &&
			uint8(b>>8) <= blackBarChannelThreshold {
			dark++
		}
	}
	if dark >= width {
		return true
	}
	allowed := width / 50
	if allowed < 1 {
		allowed = 1
	}
	return width > 2 && dark >= width-allowed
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

// resizeRGBA redimensiona al tamaño exacto usando interpolación bilineal
// propia (sin CGO). Al reducir, toma varias muestras bilineales dentro de la
// huella del píxel destino para evitar aliasing agresivo. Las imágenes con
// alfa se componen sobre negro porque RGBA() es premultiplicado.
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
	sxCount := resizeSampleCount(width, sw)
	syCount := resizeSampleCount(height, sh)
	xs := make([][]axisSample, width)
	for x := 0; x < width; x++ {
		taps := make([]axisSample, sxCount)
		for s := 0; s < sxCount; s++ {
			i0, i1, f := destCoordSub(x, s, sxCount, width, sw)
			taps[s] = axisSample{i0: i0, i1: i1, frac: f}
		}
		xs[x] = taps
	}
	ys := make([][]axisSample, height)
	for y := 0; y < height; y++ {
		taps := make([]axisSample, syCount)
		for s := 0; s < syCount; s++ {
			i0, i1, f := destCoordSub(y, s, syCount, height, sh)
			taps[s] = axisSample{i0: i0, i1: i1, frac: f}
		}
		ys[y] = taps
	}

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			var ar, ag, ab float64
			for _, yt := range ys[y] {
				for _, xt := range xs[x] {
					c00 := rgbaAt(img, bounds.Min.X+xt.i0, bounds.Min.Y+yt.i0)
					c10 := rgbaAt(img, bounds.Min.X+xt.i1, bounds.Min.Y+yt.i0)
					c01 := rgbaAt(img, bounds.Min.X+xt.i0, bounds.Min.Y+yt.i1)
					c11 := rgbaAt(img, bounds.Min.X+xt.i1, bounds.Min.Y+yt.i1)
					c := bilinearRGBA(c00, c10, c01, c11, xt.frac, yt.frac)
					ar += float64(c.R)
					ag += float64(c.G)
					ab += float64(c.B)
				}
			}
			n := float64(len(xs[x]) * len(ys[y]))
			out[y*width+x] = color.RGBA{
				R: clampByte(ar / n),
				G: clampByte(ag / n),
				B: clampByte(ab / n),
				A: 255,
			}
		}
	}
	return out
}

func resizeSampleCount(dstLen, srcLen int) int {
	if dstLen <= 0 || srcLen <= dstLen {
		return 1
	}
	ratio := float64(srcLen) / float64(dstLen)
	switch {
	case ratio > 4:
		return 4
	case ratio > 2:
		return 3
	case ratio > 1.2:
		return 2
	default:
		return 1
	}
}

func destCoord(dstIndex, dstLen, srcLen int) (i0, i1 int, frac float64) {
	return destCoordSub(dstIndex, 0, 1, dstLen, srcLen)
}

func destCoordSub(dstIndex, sub, samples, dstLen, srcLen int) (i0, i1 int, frac float64) {
	if srcLen <= 1 || dstLen <= 0 || samples <= 0 {
		return 0, 0, 0
	}
	u := (float64(dstIndex) + (float64(sub)+0.5)/float64(samples)) / float64(dstLen)
	pos := u*float64(srcLen) - 0.5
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
