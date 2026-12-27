package artwork

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResizeRGBASolidAndIdentity(t *testing.T) {
	solid := image.NewRGBA(image.Rect(0, 0, 6, 4))
	want := color.RGBA{R: 10, G: 120, B: 240, A: 255}
	for y := 0; y < 4; y++ {
		for x := 0; x < 6; x++ {
			solid.SetRGBA(x, y, want)
		}
	}
	out := resizeRGBA(solid, 3, 5)
	if len(out) != 15 {
		t.Fatalf("len(resizeRGBA) = %d, quiero 15", len(out))
	}
	for i, c := range out {
		if c != want {
			t.Fatalf("pixel %d = %+v, quiero %+v", i, c, want)
		}
	}

	// Mismo tamaño: la identidad debe conservar los 4 colores exactos.
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	c00 := color.RGBA{255, 0, 0, 255}
	c10 := color.RGBA{0, 255, 0, 255}
	c01 := color.RGBA{0, 0, 255, 255}
	c11 := color.RGBA{255, 255, 0, 255}
	src.SetRGBA(0, 0, c00)
	src.SetRGBA(1, 0, c10)
	src.SetRGBA(0, 1, c01)
	src.SetRGBA(1, 1, c11)
	ident := resizeRGBA(src, 2, 2)
	if ident[0] != c00 || ident[1] != c10 || ident[2] != c01 || ident[3] != c11 {
		t.Fatalf("identidad alterada: %+v", ident)
	}

	if got := resizeRGBA(solid, 0, 4); len(got) != 0 {
		t.Errorf("dimensión 0 debió devolver vacío")
	}
	if got := resizeRGBA(nil, 2, 2); got != nil {
		t.Errorf("imagen nil debió devolver nil")
	}
}

func TestResizeRGBAExactGridAndSmoothBilinear(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	src.SetRGBA(1, 0, color.RGBA{0, 255, 0, 255})
	src.SetRGBA(0, 1, color.RGBA{0, 0, 255, 255})
	src.SetRGBA(1, 1, color.RGBA{255, 255, 0, 255})

	const cols, rows = 3, 2
	out := resizeRGBA(src, cols, rows*2)
	if len(out) != cols*rows*2 {
		t.Fatalf("len(resizeRGBA) = %d, quiero %d (cols x rows*2)", len(out), cols*rows*2)
	}
	// El píxel central debe ser una mezcla suave, no un copia exacta de un
	// vecino (nearest-neighbor).
	center := out[1*cols+1]
	if center == (color.RGBA{255, 0, 0, 255}) || center == (color.RGBA{0, 255, 0, 255}) ||
		center == (color.RGBA{0, 0, 255, 255}) || center == (color.RGBA{255, 255, 0, 255}) {
		t.Fatalf("el escalado devolvió un color fuente sin interpolar: %+v", center)
	}
	if center.R == 0 || center.R == 255 || center.G == 0 || center.G == 255 ||
		center.B == 0 || center.B == 255 {
		t.Fatalf("canales sin mezcla bilineal: %+v", center)
	}
	if resizeSampleCount(8, 64) <= 1 {
		t.Fatal("la reducción fuerte debe usar supermuestreo bilineal")
	}
	if resizeSampleCount(64, 8) != 1 {
		t.Fatal("la ampliación debe usar una muestra bilineal")
	}
}

func TestCropBlackBarsAndRenderExactHalfBlocks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 18))
	// Barras negras obvias arriba (3 filas) y abajo (3 filas).
	for y := 0; y < 18; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
		}
	}
	content := color.RGBA{20, 90, 190, 255}
	for y := 3; y < 15; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, content)
		}
	}
	cropped := cropBlackBars(img)
	b := cropped.Bounds()
	if b.Dx() != 16 || b.Dy() != 12 {
		t.Fatalf("bounds tras recortar barras = %v, quiero 16x12", b)
	}
	if got := rgbaAt(cropped, b.Min.X, b.Min.Y); got != content {
		t.Fatalf("primera fila tras recorte = %+v, quiero %+v", got, content)
	}

	lines := renderImage(img, 8, 4)
	if len(lines) != 4 {
		t.Fatalf("len(renderImage) = %d, quiero 4", len(lines))
	}
	for i, line := range lines {
		if got := strings.Count(line, UpperHalfBlock); got != 8 {
			t.Errorf("fila %d: %d half-blocks, quiero 8 (cols exactas)", i, got)
		}
		if strings.Contains(line, "38;2;0;0;0") || strings.Contains(line, "48;2;0;0;0") {
			t.Errorf("fila %d conserva barras negras: %q", i, line)
		}
	}

	// Una imagen totalmente negra o con transparencia no debe recortarse.
	allBlack := solidImage(4, 4, color.RGBA{0, 0, 0, 255})
	if got := cropBlackBars(allBlack).Bounds(); got.Dx() != 4 || got.Dy() != 4 {
		t.Fatalf("imagen toda negra recortada a %v", got)
	}
	withAlpha := image.NewRGBA(image.Rect(0, 0, 4, 6))
	for y := 2; y < 4; y++ {
		for x := 0; x < 4; x++ {
			withAlpha.SetRGBA(x, y, color.RGBA{200, 10, 10, 255})
		}
	}
	if got := cropBlackBars(withAlpha).Bounds(); got.Dx() != 4 || got.Dy() != 6 {
		t.Fatalf("PNG con transparencia recortado a %v", got)
	}
}

func TestPlaceholderASCII(t *testing.T) {
	for _, tc := range []struct{ cols, rows int }{{30, 8}, {12, 5}, {4, 3}, {3, 3}, {1, 1}, {10, 2}} {
		lines := Placeholder(tc.cols, tc.rows)
		if len(lines) != tc.rows {
			t.Fatalf("Placeholder(%d,%d) devolvió %d filas", tc.cols, tc.rows, len(lines))
		}
		for i, line := range lines {
			if len(line) != tc.cols {
				t.Errorf("Placeholder(%d,%d) fila %d ancho = %d, quiero %d", tc.cols, tc.rows, i, len(line), tc.cols)
			}
			for _, r := range line {
				if r > 127 {
					t.Errorf("Placeholder contiene carácter no ASCII: %q", line)
				}
			}
		}
	}
	big := Placeholder(30, 8)
	joined := strings.Join(big, "\n")
	if !strings.Contains(joined, "SIN PORTADA") {
		t.Errorf("placeholder grande sin etiqueta:\n%s", joined)
	}
	if big[0] != "+"+strings.Repeat("-", 28)+"+" {
		t.Errorf("borde superior inesperado: %q", big[0])
	}
	if Placeholder(0, 0) != nil {
		t.Error("Placeholder(0,0) debió ser nil")
	}
}

func TestRenderHalfBlocksTrueColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetRGBA(x, y, red)
		}
	}
	r := NewRenderer()
	lines := r.Render(img, 4, 2)
	if len(lines) != 2 {
		t.Fatalf("len(lines) = %d, quiero 2", len(lines))
	}
	for row, line := range lines {
		if got := strings.Count(line, UpperHalfBlock); got != 4 {
			t.Errorf("fila %d contiene %d half-blocks, quiero 4", row, got)
		}
		if !strings.Contains(line, "\x1b[38;2;255;0;0m\x1b[48;2;255;0;0m") {
			t.Errorf("fila %d sin secuencia TrueColor esperada: %q", row, line)
		}
		if !strings.HasSuffix(line, "\x1b[0m") {
			t.Errorf("fila %d sin reset ANSI", row)
		}
	}

	if lines := r.Render(nil, 10, 3); len(lines) != 3 {
		t.Errorf("Render(nil) debió devolver placeholder de 3 filas")
	}
	if lines := r.Render(img, 0, 2); lines != nil {
		t.Errorf("Render con ancho 0 debió devolver nil")
	}
}

func TestRenderFilePNGJPEGAndCache(t *testing.T) {
	dir := t.TempDir()
	r := NewRenderer()

	red := solidImage(6, 6, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	pngPath := filepath.Join(dir, "cover.png")
	writePNG(t, pngPath, red)

	lines, err := r.RenderFile(pngPath, 3, 2)
	if err != nil {
		t.Fatalf("RenderFile(png) error = %v", err)
	}
	if len(lines) != 2 || strings.Count(lines[0], UpperHalfBlock) != 3 {
		t.Fatalf("render PNG inesperado: %d líneas", len(lines))
	}
	if !strings.Contains(lines[0], "38;2;255;0;0") {
		t.Errorf("PNG rojo no produjo color esperado: %q", lines[0])
	}

	// Misma ruta+tamaño: debe devolver la caché aunque el archivo cambie.
	blue := solidImage(6, 6, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	writePNG(t, pngPath, blue)
	cached, err := r.RenderFile(pngPath, 3, 2)
	if err != nil {
		t.Fatalf("RenderFile cache error = %v", err)
	}
	if !strings.Contains(cached[0], "38;2;255;0;0") || strings.Contains(cached[0], "38;2;0;0;255") {
		t.Errorf("la caché no se respetó: %q", cached[0])
	}
	// La copia devuelta es inmutable respecto de la caché.
	cached[0] = "modificado"
	again, _ := r.RenderFile(pngPath, 3, 2)
	if again[0] == "modificado" {
		t.Error("RenderFile devolvió la misma slice interna de la caché")
	}

	// Distinto tamaño: cache miss y lee el azul nuevo.
	resized, err := r.RenderFile(pngPath, 2, 2)
	if err != nil {
		t.Fatalf("RenderFile nuevo tamaño error = %v", err)
	}
	if !strings.Contains(resized[0], "38;2;0;0;255") {
		t.Errorf("cache miss no leyó el nuevo PNG: %q", resized[0])
	}

	// JPEG también debe decodificarse.
	green := solidImage(8, 8, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	jpgPath := filepath.Join(dir, "cover.jpg")
	writeJPEG(t, jpgPath, green)
	jpgLines, err := r.RenderFile(jpgPath, 4, 2)
	if err != nil {
		t.Fatalf("RenderFile(jpg) error = %v", err)
	}
	if len(jpgLines) != 2 || strings.Count(jpgLines[0], UpperHalfBlock) != 4 {
		t.Errorf("render JPEG inesperado")
	}

	// Sin ruta o archivo inexistente -> placeholder limpio sin error.
	for _, missing := range []string{"", filepath.Join(dir, "no-existe.png")} {
		ph, err := r.RenderFile(missing, 12, 4)
		if err != nil {
			t.Errorf("RenderFile(%q) error = %v", missing, err)
		}
		if len(ph) != 4 {
			t.Errorf("RenderFile(%q) no devolvió placeholder", missing)
		}
	}

	// Archivo corrupto -> placeholder + error.
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("no es imagen"), 0o644); err != nil {
		t.Fatal(err)
	}
	ph, err := r.RenderFile(bad, 8, 3)
	if err == nil {
		t.Error("RenderFile(corrupto) debió devolver error")
	}
	if len(ph) != 3 {
		t.Error("RenderFile(corrupto) debió devolver placeholder")
	}
}

func TestRenderBytesAndKeyedCache(t *testing.T) {
	r := NewRenderer()
	img := solidImage(4, 4, color.RGBA{R: 20, G: 40, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	lines, err := r.RenderBytes("track-1", buf.Bytes(), 2, 2)
	if err != nil {
		t.Fatalf("RenderBytes() error = %v", err)
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "38;2;20;40;200") {
		t.Errorf("RenderBytes inesperado")
	}

	// Misma key + tamaño usa caché aunque cambien los bytes.
	other := solidImage(4, 4, color.RGBA{R: 200, G: 10, B: 10, A: 255})
	var otherBuf bytes.Buffer
	if err := png.Encode(&otherBuf, other); err != nil {
		t.Fatal(err)
	}
	cached, err := r.RenderBytes("track-1", otherBuf.Bytes(), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cached[0], "38;2;20;40;200") {
		t.Errorf("RenderBytes no usó caché por key")
	}
	if _, err := r.RenderBytes("bad", []byte("basura"), 2, 2); err == nil {
		t.Error("RenderBytes con datos inválidos debió fallar")
	}
	empty, err := r.RenderBytes("", nil, 10, 3)
	if err != nil || len(empty) != 3 {
		t.Errorf("RenderBytes vacío debió devolver placeholder: %v", err)
	}
}

func solidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeJPEG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
