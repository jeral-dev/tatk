package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/vorbis"
	"github.com/gopxl/beep/v2/wav"

	"github.com/jeral-dev/takt/internal/binaries"
	"github.com/jeral-dev/takt/internal/source"
)

const (
	defaultStreamClientTimeout = 90 * time.Second
	maxRemoteStreamBytes       = 256 << 20
	defaultExtractor           = "yt-dlp"
	extractorPipeFormat        = "140/251/bestaudio"
)

type onceCloseStream struct {
	beep.StreamSeekCloser
	once sync.Once
	err  error
}

func (s *onceCloseStream) Close() error {
	s.once.Do(func() {
		if s.StreamSeekCloser != nil {
			s.err = s.StreamSeekCloser.Close()
		}
	})
	return s.err
}

type tempFileDecoder struct {
	beep.StreamSeekCloser
	cleanup func()
	once    sync.Once
}

func (d *tempFileDecoder) Close() error {
	var err error
	d.once.Do(func() {
		if d.StreamSeekCloser != nil {
			err = d.StreamSeekCloser.Close()
		}
		if d.cleanup != nil {
			d.cleanup()
		}
	})
	return err
}

var (
	// lookPathFFmpeg/lookPathExtractor se conservan como puntos de inyección
	// para tests; por defecto delegan en el resolver central de binarios.
	lookPathFFmpeg    = func(file string) (string, error) { return binaries.ResolveBinary(file, "") }
	lookPathExtractor = func(file string) (string, error) { return binaries.ResolveBinary("yt-dlp", file) }
	resolveFFmpegPath = func(configured string) (string, error) {
		if strings.TrimSpace(configured) != "" {
			return binaries.ResolveBinary("ffmpeg", configured)
		}
		return lookPathFFmpeg("ffmpeg")
	}
	runFFmpeg = func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.WaitDelay = 2 * time.Second
		return cmd.CombinedOutput()
	}
	runFFmpegPipe = runFFmpegPipeProcess
)

// runFFmpegPipeProcess conecta la salida de yt-dlp con la entrada de ffmpeg
// para convertir a WAV/PCM sin descargar la URL directa que devolvió 403.
// Ambos procesos se cancelan con ctx y WaitDelay evita bloqueos al esperarlos.
func runFFmpegPipeProcess(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
	ext := exec.CommandContext(ctx, extractorBin, extractorPipeArgs(target, ffmpegBin)...)
	ext.WaitDelay = 2 * time.Second
	stdout, err := ext.StdoutPipe()
	if err != nil {
		return nil, nil, err, nil
	}
	var extErrBuf, ffErrBuf bytes.Buffer
	ext.Stderr = &extErrBuf

	ff := exec.CommandContext(ctx, ffmpegBin, args...)
	ff.WaitDelay = 2 * time.Second
	ff.Stdin = stdout
	ff.Stderr = &ffErrBuf

	if err := ext.Start(); err != nil {
		return nil, extErrBuf.Bytes(), err, err
	}
	if err := ff.Start(); err != nil {
		_ = ext.Process.Kill()
		_ = ext.Wait()
		return nil, extErrBuf.Bytes(), err, nil
	}
	ffErr := ff.Wait()
	extErr := ext.Wait()
	return ffErrBuf.Bytes(), extErrBuf.Bytes(), ffErr, extErr
}

// decodeHTTPStream descarga un StreamInfo a un temporal para poder reproducir
// y buscar con los decodificadores de beep/v2. El archivo temporal se elimina
// al cerrar el stream, incluso si la decodificación o la salida fallan.
func decodeHTTPStream(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
	rawURL := strings.TrimSpace(info.URL)
	if rawURL == "" {
		return nil, beep.Format{}, ErrStreamInvalid
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: URL inválida: %v", ErrStreamInvalid, err)
	}
	if isHLSStream(info) || needsFFmpegFallback(info, nil) {
		return decodeWithFFmpeg(ctx, info, "")
	}
	for k, v := range info.Headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "Takt/1.0")
	}

	client := &http.Client{Timeout: defaultStreamClientTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: %v", ErrStreamUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusForbidden {
			if hasExtractorFallback(info) {
				resp.Body.Close()
				decoded, format, fallbackErr := decodeWithExtractorPipe(ctx, info)
				if fallbackErr == nil {
					return decoded, format, nil
				}
				return nil, beep.Format{}, fmt.Errorf("respaldo tras HTTP 403: %w", fallbackErr)
			}
			return nil, beep.Format{}, fmt.Errorf("%w: acceso denegado (HTTP 403): la URL del stream rechazó la petición; puede haber caducado o requerir otras cabeceras", ErrStreamUnavailable)
		}
		return nil, beep.Format{}, fmt.Errorf("%w: HTTP %d", ErrStreamUnavailable, resp.StatusCode)
	}

	tmp, err := os.CreateTemp("", "takt-stream-*")
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: temporal: %v", ErrStreamUnavailable, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	written, err := io.Copy(tmp, io.LimitReader(resp.Body, maxRemoteStreamBytes+1))
	if err != nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: descarga: %v", ErrStreamUnavailable, err)
	}
	if written > maxRemoteStreamBytes {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: el stream supera el límite de %d MiB", ErrStreamUnavailable, maxRemoteStreamBytes>>20)
	}
	if written == 0 {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: el stream remoto está vacío", ErrStreamUnavailable)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: no se pudo leer el temporal: %v", ErrStreamUnavailable, err)
	}

	head := make([]byte, 64)
	n, _ := io.ReadFull(tmp, head)
	head = head[:n]
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: no se pudo leer el temporal: %v", ErrStreamUnavailable, err)
	}
	if bytes.HasPrefix(bytes.TrimSpace(head), []byte("#EXTM3U")) {
		cleanup()
		return decodeWithFFmpeg(ctx, info, "")
	}
	if needsFFmpegFallback(info, head) {
		if err := tmp.Close(); err != nil {
			cleanup()
			return nil, beep.Format{}, fmt.Errorf("%w: temporal: %v", ErrStreamUnavailable, err)
		}
		decoded, format, err := decodeWithFFmpeg(ctx, info, tmpName)
		if err != nil {
			cleanup()
			return nil, beep.Format{}, err
		}
		return decoded, format, nil
	}

	var (
		decoded beep.StreamSeekCloser
		format  beep.Format
	)
	switch {
	case bytes.HasPrefix(head, []byte("OggS")):
		decoded, format, err = vorbis.Decode(tmp)
	case bytes.HasPrefix(head, []byte("fLaC")):
		decoded, format, err = flac.Decode(tmp)
	case bytes.HasPrefix(head, []byte("RIFF")) && len(head) >= 12 && bytes.Equal(head[8:12], []byte("WAVE")):
		decoded, format, err = wav.Decode(tmp)
	case looksLikeMP3(head):
		decoded, format, err = mp3.Decode(tmp)
	default:
		decoded, format, err = decodeByMIME(tmp, info)
	}
	if err != nil {
		cleanup()
		if decoded != nil {
			_ = decoded.Close()
		}
		return nil, beep.Format{}, err
	}
	if decoded == nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: %s (requiere ffmpeg o un extractor que entregue MP3/OGG/FLAC)", ErrStreamUnsupported, streamFormatLabel(info, head))
	}
	if format.SampleRate <= 0 {
		_ = decoded.Close()
		_ = os.Remove(tmpName)
		return nil, beep.Format{}, fmt.Errorf("%w: formato remoto inválido", ErrStreamUnavailable)
	}
	return &tempFileDecoder{
		StreamSeekCloser: decoded,
		cleanup:          func() { _ = os.Remove(tmpName) },
	}, format, nil
}

func isHLSStream(info source.StreamInfo) bool {
	mime := strings.ToLower(strings.TrimSpace(info.MIME))
	codec := strings.ToLower(strings.TrimSpace(info.Codec))
	if strings.Contains(mime, "mpegurl") || strings.Contains(mime, "m3u8") ||
		strings.Contains(codec, "m3u8") || strings.Contains(codec, "hls") {
		return true
	}
	rawURL := strings.TrimSpace(info.URL)
	if rawURL == "" {
		return false
	}
	if parsed, err := url.Parse(rawURL); err == nil {
		lower := strings.ToLower(parsed.Path)
		return strings.HasSuffix(lower, ".m3u8") || strings.HasSuffix(lower, ".m3u")
	}
	lower := strings.ToLower(rawURL)
	return strings.Contains(lower, ".m3u8") || strings.Contains(lower, ".m3u")
}

func needsFFmpegFallback(info source.StreamInfo, head []byte) bool {
	if looksLikeHTML(head) {
		return false
	}
	if bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}) ||
		(len(head) >= 8 && bytes.Equal(head[4:8], []byte("ftyp"))) ||
		looksLikeADTS(head) ||
		bytes.Contains(head, []byte("OpusHead")) ||
		bytes.Contains(head, []byte("OpusTags")) {
		return true
	}
	mime := strings.ToLower(strings.TrimSpace(info.MIME))
	codec := strings.ToLower(strings.TrimSpace(info.Codec))
	for _, hint := range []string{"webm", "matroska", "mp4", "m4a", "aac", "opus", "mpegurl", "m3u8"} {
		if strings.Contains(mime, hint) {
			return true
		}
	}
	for _, hint := range []string{"opus", "aac", "mp4a", "alac", "m4a", "webm", "hls", "m3u8"} {
		if strings.Contains(codec, hint) {
			return true
		}
	}
	rawURL := strings.TrimSpace(info.URL)
	if rawURL != "" {
		path := rawURL
		if parsed, err := url.Parse(rawURL); err == nil {
			path = parsed.Path
		}
		lower := strings.ToLower(path)
		for _, ext := range []string{".m4a", ".mp4", ".m4b", ".aac", ".webm", ".weba", ".opus", ".m3u8", ".m3u"} {
			if strings.HasSuffix(lower, ext) {
				return true
			}
		}
	}
	return false
}

func looksLikeHTML(head []byte) bool {
	trimmed := strings.ToLower(strings.TrimSpace(string(head)))
	return strings.HasPrefix(trimmed, "<html") ||
		strings.HasPrefix(trimmed, "<!doctype") ||
		strings.HasPrefix(trimmed, "<head") ||
		strings.HasPrefix(trimmed, "<body")
}

func looksLikeADTS(head []byte) bool {
	return len(head) >= 2 && head[0] == 0xFF && head[1]&0xF6 == 0xF0
}

func decodeWithFFmpeg(ctx context.Context, info source.StreamInfo, extraTemp string) (beep.StreamSeekCloser, beep.Format, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	removeExtra := func() {
		if extraTemp != "" {
			_ = os.Remove(extraTemp)
		}
	}
	binary, err := resolveFFmpegPath(info.FFmpegPath)
	if err != nil {
		removeExtra()
		return nil, beep.Format{}, ffmpegMissingError(info)
	}
	out, err := os.CreateTemp("", "takt-ffmpeg-*.wav")
	if err != nil {
		removeExtra()
		return nil, beep.Format{}, fmt.Errorf("%w: no se pudo crear temporal para ffmpeg: %v", ErrStreamUnavailable, err)
	}
	outName := out.Name()
	_ = out.Close()
	cleanup := func() {
		_ = os.Remove(outName)
		removeExtra()
	}

	args := ffmpegArgs(info, outName)
	output, err := runFFmpeg(ctx, binary, args...)
	if err != nil {
		cleanup()
		if ctx != nil && ctx.Err() != nil {
			return nil, beep.Format{}, fmt.Errorf("%w: conversión con ffmpeg cancelada: %v", ErrStreamUnavailable, ctx.Err())
		}
		if binaries.IsNotFound(err) {
			return nil, beep.Format{}, ffmpegMissingError(info)
		}
		if looksLikeForbiddenOutput(output) && hasExtractorFallback(info) {
			decoded, format, fallbackErr := decodeWithExtractorPipe(ctx, info)
			if fallbackErr == nil {
				return decoded, format, nil
			}
			return nil, beep.Format{}, fmt.Errorf("respaldo tras HTTP 403: %w", fallbackErr)
		}
		label := detectUnsupportedLabel(info)
		if detail := summarizeFFmpegOutput(output); detail != "" {
			return nil, beep.Format{}, fmt.Errorf("%w: ffmpeg falló al convertir %s: %v (%s)", ErrStreamUnavailable, label, err, detail)
		}
		return nil, beep.Format{}, fmt.Errorf("%w: ffmpeg falló al convertir %s: %v", ErrStreamUnavailable, label, err)
	}

	return openWAVDecoder(outName, cleanup, "WAV temporal de ffmpeg", "ffmpeg")
}

func ffmpegMissingError(info source.StreamInfo) error {
	return fmt.Errorf("%w: %s requiere ffmpeg para convertir a WAV/PCM y no se encontró en PATH ni en la ruta configurada (ruta inválida o archivo ausente; instálalo, colócalo en %%LocalAppData%%\\Takt\\bin o ajusta su ubicación en Ajustes; también puedes usar un extractor que entregue MP3/OGG/FLAC)", ErrStreamUnsupported, detectUnsupportedLabel(info))
}

func extractorPipeArgs(target, ffmpegBin string) []string {
	args := []string{"--no-warnings"}
	if loc := strings.TrimSpace(ffmpegBin); loc != "" {
		args = append(args, "--ffmpeg-location", loc)
	}
	return append(args, "-f", extractorPipeFormat, "-o", "-", target)
}

func openWAVDecoder(outName string, cleanup func(), tempLabel, producer string) (beep.StreamSeekCloser, beep.Format, error) {
	f, err := os.Open(outName)
	if err != nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: %s no disponible: %v", ErrStreamUnavailable, tempLabel, err)
	}
	decoded, format, err := wav.Decode(f)
	if err != nil {
		_ = f.Close()
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: %s no generó un WAV/PCM válido: %v", ErrStreamUnavailable, producer, err)
	}
	if format.SampleRate <= 0 {
		_ = decoded.Close()
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: WAV/PCM de %s inválido", ErrStreamUnavailable, producer)
	}
	return &tempFileDecoder{StreamSeekCloser: decoded, cleanup: cleanup}, format, nil
}

func hasExtractorFallback(info source.StreamInfo) bool {
	return strings.TrimSpace(info.FallbackURL) != "" || strings.TrimSpace(info.Extractor) != ""
}

func looksLikeForbiddenOutput(out []byte) bool {
	lower := strings.ToLower(string(out))
	return strings.Contains(lower, "403") || strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "acceso denegado")
}

func ffmpegPipeArgs(outName string) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-i", "-", "-vn", "-f", "wav", "-acodec", "pcm_s16le", "-ar", "44100", "-ac", "2", outName,
	}
}

// decodeWithExtractorPipe reintenta el audio tras un HTTP 403 ejecutando el
// extractor en modo tubería hacia ffmpeg (WAV/PCM 44100 Hz estéreo).
func decodeWithExtractorPipe(ctx context.Context, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := strings.TrimSpace(info.FallbackURL)
	if target == "" {
		return nil, beep.Format{}, fmt.Errorf("%w: respaldo sin pista para el extractor", ErrStreamInvalid)
	}
	extractor := strings.TrimSpace(info.Extractor)
	if extractor == "" {
		extractor = defaultExtractor
	}
	ffmpegBin, err := resolveFFmpegPath(info.FFmpegPath)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: el respaldo tras HTTP 403 requiere ffmpeg para convertir a WAV/PCM y no se encontró en PATH ni en la ruta configurada (ruta inválida o archivo ausente)", ErrStreamUnsupported)
	}
	extractorBin, err := lookPathExtractor(extractor)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: el respaldo tras HTTP 403 requiere el extractor %q y no se encontró en PATH ni en la ruta configurada (ruta inválida o archivo ausente)", ErrStreamUnsupported, extractor)
	}
	out, err := os.CreateTemp("", "takt-pipe-*.wav")
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%w: no se pudo crear temporal para la tubería: %v", ErrStreamUnavailable, err)
	}
	outName := out.Name()
	_ = out.Close()
	cleanup := func() { _ = os.Remove(outName) }

	ffmpegOutput, extractorOutput, ffmpegErr, extractorErr := runFFmpegPipe(ctx, extractorBin, target, ffmpegBin, ffmpegPipeArgs(outName)...)
	if ctx.Err() != nil {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: tubería %s -> ffmpeg cancelada: %w", ErrStreamUnavailable, extractor, ctx.Err())
	}
	if extractorErr != nil && binaries.IsNotFound(extractorErr) {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: el respaldo tras HTTP 403 requiere el extractor %q y no se encontró en PATH ni en la ruta configurada (ruta inválida o archivo ausente)", ErrStreamUnsupported, extractor)
	}
	if ffmpegErr != nil && binaries.IsNotFound(ffmpegErr) {
		cleanup()
		return nil, beep.Format{}, fmt.Errorf("%w: el respaldo tras HTTP 403 requiere ffmpeg para convertir a WAV/PCM y no se encontró en PATH ni en la ruta configurada (ruta inválida o archivo ausente)", ErrStreamUnsupported)
	}
	if ffmpegErr != nil {
		cleanup()
		detail := summarizeFFmpegOutput(ffmpegOutput)
		if detail == "" {
			detail = summarizeFFmpegOutput(extractorOutput)
		}
		if detail != "" {
			return nil, beep.Format{}, fmt.Errorf("%w: la tubería %s -> ffmpeg falló: %v (%s)", ErrStreamUnavailable, extractor, ffmpegErr, detail)
		}
		return nil, beep.Format{}, fmt.Errorf("%w: la tubería %s -> ffmpeg falló: %v", ErrStreamUnavailable, extractor, ffmpegErr)
	}
	return openWAVDecoder(outName, cleanup, "WAV temporal de la tubería", "la tubería "+extractor+" -> ffmpeg")
}

func ffmpegArgs(info source.StreamInfo, outName string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	if headers := ffmpegHeadersArg(info.Headers); headers != "" {
		args = append(args, "-headers", headers)
	}
	input := strings.TrimSpace(info.URL)
	args = append(args, "-i", input, "-vn", "-f", "wav", "-acodec", "pcm_s16le", "-ar", "44100", "-ac", "2", outName)
	return args
}

func ffmpegHeadersArg(headers map[string]string) string {
	values := make(map[string]string, len(headers))
	for k, v := range headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		values[key] = strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' {
				return ' '
			}
			return r
		}, v)
	}
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(values[k])
		b.WriteString("\r\n")
	}
	return b.String()
}

func summarizeFFmpegOutput(out []byte) string {
	s := strings.Join(strings.Fields(string(out)), " ")
	if s == "" {
		return ""
	}
	runes := []rune(s)
	const maxRunes = 240
	if len(runes) > maxRunes {
		s = string(runes[:maxRunes]) + "…"
	}
	return s
}

func looksLikeMP3(head []byte) bool {
	if bytes.HasPrefix(head, []byte("ID3")) {
		return true
	}
	if len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 && head[1]&0x06 != 0 {
		return true
	}
	return false
}

func decodeByMIME(tmp *os.File, info source.StreamInfo) (beep.StreamSeekCloser, beep.Format, error) {
	mime := strings.ToLower(strings.TrimSpace(info.MIME))
	codec := strings.ToLower(strings.TrimSpace(info.Codec))
	switch {
	case strings.Contains(mime, "audio/flac") || codec == "flac":
		return flac.Decode(tmp)
	case strings.Contains(mime, "audio/ogg") || strings.Contains(codec, "vorbis"):
		return vorbis.Decode(tmp)
	case strings.Contains(mime, "audio/wav") || strings.Contains(mime, "audio/x-wav"):
		return wav.Decode(tmp)
	case strings.Contains(mime, "audio/mpeg") || strings.Contains(mime, "audio/mp3") || codec == "mp3":
		return mp3.Decode(tmp)
	case strings.Contains(mime, "webm") || strings.Contains(mime, "mp4") ||
		strings.Contains(mime, "aac") || strings.Contains(codec, "opus") || strings.Contains(codec, "aac"):
		label := detectUnsupportedLabel(info)
		return nil, beep.Format{}, fmt.Errorf("%w: %s (M4A/AAC/Opus/WebM/HLS requieren ffmpeg; o usa un extractor que entregue MP3/OGG/FLAC)", ErrStreamUnsupported, label)
	default:
		return nil, beep.Format{}, fmt.Errorf("%w: %s (usa un extractor que entregue MP3/OGG/FLAC o instala ffmpeg)", ErrStreamUnsupported, streamFormatLabel(info, nil))
	}
}

// NormalizeStreamError adapta errores de la fuente remota al dominio de audio.
// source.ErrUnsupported (por ejemplo, un extractor que solo ofrece WebM, M4A o
// HLS) se expone como ErrStreamUnsupported conservando la causa original.
func NormalizeStreamError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrStreamUnsupported) {
		return err
	}
	if errors.Is(err, source.ErrUnsupported) {
		return fmt.Errorf("%w: el extractor solo entregó formatos no compatibles (WebM/M4A/HLS); usa uno que entregue MP3/OGG/FLAC (%w)", ErrStreamUnsupported, err)
	}
	return err
}

func detectUnsupportedLabel(info source.StreamInfo) string {
	mime := strings.TrimSpace(info.MIME)
	codec := strings.TrimSpace(info.Codec)
	if mime != "" && codec != "" {
		return mime + "/" + codec
	}
	if mime != "" {
		return mime
	}
	if codec != "" {
		return "códec " + codec
	}
	return "contenido remoto"
}

func streamFormatLabel(info source.StreamInfo, head []byte) string {
	if bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return "audio/webm (contenedor WebM/Matroska)"
	}
	if len(head) >= 8 && bytes.Equal(head[4:8], []byte("ftyp")) {
		return "audio/mp4 (contenedor MP4/M4A)"
	}
	return detectUnsupportedLabel(info)
}
