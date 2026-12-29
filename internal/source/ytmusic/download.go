package ytmusic

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/jeral-dev/takt/internal/binaries"
	"github.com/jeral-dev/takt/internal/source"
)

const defaultDownloadTimeout = 10 * time.Minute

// Download descarga la pista remota como MP3 a destDir usando el extractor
// configurado (yt-dlp) y ffmpeg. Devuelve la ruta final del archivo.
func (s *Source) Download(ctx context.Context, ref source.TrackRef, destDir string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return "", fmt.Errorf("%w: carpeta de descargas vacía", source.ErrUnavailable)
	}
	if strings.TrimSpace(ref.ID) == "" {
		return "", fmt.Errorf("%w: pista remota sin id", source.ErrNotFound)
	}
	ctx, cancel := context.WithTimeout(ctx, defaultDownloadTimeout)
	defer cancel()

	target := strings.TrimSpace(ref.WebURL)
	if target == "" || !strings.HasPrefix(target, "http") {
		if strings.HasPrefix(strings.TrimSpace(ref.ID), "http") {
			target = strings.TrimSpace(ref.ID)
		} else {
			target = "https://music.youtube.com/watch?v=" + strings.TrimSpace(ref.ID)
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("%w: no se pudo crear la carpeta de descargas %q: %v", source.ErrUnavailable, destDir, err)
	}
	tmpDir, err := os.MkdirTemp("", "takt-download-*")
	if err != nil {
		return "", fmt.Errorf("%w: no se pudo crear el temporal de descarga: %v", source.ErrUnavailable, err)
	}
	defer os.RemoveAll(tmpDir)

	template := filepath.Join(tmpDir, "audio.%(ext)s")
	runner := s.downloadRunner
	if runner == nil {
		runner = runCommand
	}
	extractorBin, err := s.extractorCommand(s.downloadRunnerInjected)
	if err != nil {
		return "", extractorError("descarga", s.extractor, err)
	}
	args := []string{
		"--no-warnings",
		"--no-playlist",
		"-f", "bestaudio/best",
		"-o", template,
	}
	args = appendFFmpegLocationArgs(args, s.ffmpegLocation())
	args = append(args, target)
	output, err := runner(ctx, extractorBin, args...)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: descarga cancelada: %v", source.ErrUnavailable, ctx.Err())
		}
		return "", downloadExtractorError("descarga", s.extractor, err, output)
	}
	input, err := downloadedFile(tmpDir)
	if err != nil {
		return "", err
	}
	finalName := DownloadFilename(ref)
	finalPath := filepath.Join(destDir, finalName)
	ffmpeg := s.ffmpegRunner
	if ffmpeg == nil {
		ffmpeg = runCommand
	}
	ffmpegBin, err := s.ffmpegCommand()
	if err != nil {
		return "", ffmpegMissingError()
	}
	ffArgs := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-i", input,
		"-vn", "-codec:a", "libmp3lame", "-q:a", "2",
		finalPath,
	}
	ffOutput, err := ffmpeg(ctx, ffmpegBin, ffArgs...)
	if err != nil {
		_ = os.Remove(finalPath)
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: descarga con ffmpeg cancelada: %v", source.ErrUnavailable, ctx.Err())
		}
		if binaries.IsNotFound(err) {
			return "", ffmpegMissingError()
		}
		if detail := summarizeDownloadOutput(ffOutput); detail != "" {
			return "", fmt.Errorf("%w: falló la ejecución de ffmpeg al convertir la descarga: %v (%s)", source.ErrUnavailable, err, detail)
		}
		return "", fmt.Errorf("%w: falló la ejecución de ffmpeg al convertir la descarga: %v", source.ErrUnavailable, err)
	}
	info, err := os.Stat(finalPath)
	if err != nil || info.IsDir() || info.Size() == 0 {
		_ = os.Remove(finalPath)
		return "", fmt.Errorf("%w: ffmpeg no generó el MP3 final", source.ErrUnavailable)
	}
	return finalPath, nil
}

func downloadExtractorError(action, extractor string, err error, output []byte) error {
	if binaries.IsNotFound(err) {
		return fmt.Errorf("%w: %s: extractor %q no encontrado o ruta inválida; instálalo o configura su ruta en Ajustes", source.ErrUnavailable, action, extractor)
	}
	detail := summarizeDownloadOutput(output)
	if detail != "" {
		return fmt.Errorf("%w: falló la ejecución del extractor %q durante %s: %v (%s)", source.ErrUnavailable, extractor, action, err, detail)
	}
	return fmt.Errorf("%w: falló la ejecución del extractor %q durante %s: %v", source.ErrUnavailable, extractor, action, err)
}

func ffmpegMissingError() error {
	return fmt.Errorf("%w: ffmpeg no encontrado o ruta inválida; instálalo en PATH, colócalo en %%LocalAppData%%\\Takt\\bin o configura su ruta en Ajustes", source.ErrUnavailable)
}

func summarizeDownloadOutput(out []byte) string {
	s := strings.Join(strings.Fields(string(out)), " ")
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > 240 {
		s = string(runes[:240]) + "…"
	}
	return s
}

func downloadedFile(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("%w: no se pudo leer la descarga temporal: %v", source.ErrUnavailable, err)
	}
	var fallback string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".ytdl") || strings.HasSuffix(lower, ".temp") {
			continue
		}
		full := filepath.Join(dir, name)
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.Size() > 0 {
			return full, nil
		}
		if fallback == "" {
			fallback = full
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", fmt.Errorf("%w: el extractor no generó ningún archivo de audio", source.ErrUnavailable)
}

// DownloadFilename devuelve el nombre final sanitizado (con extensión .mp3)
// para una pista remota.
func DownloadFilename(ref source.TrackRef) string {
	title := strings.TrimSpace(ref.Title)
	artist := strings.TrimSpace(ref.Artist)
	base := title
	if artist != "" {
		if base != "" {
			base += " - " + artist
		} else {
			base = artist
		}
	}
	if base == "" {
		base = strings.TrimSpace(ref.ID)
	}
	return SanitizeFilename(base) + ".mp3"
}

// SanitizeFilename convierte un nombre arbitrario en un nombre de archivo
// seguro para Windows y evita traversal, caracteres prohibidos, nombres
// reservados y puntos/espacios finales.
func SanitizeFilename(name string) string {
	var b strings.Builder
	lastSpace := false
	for _, r := range name {
		switch {
		case r == '<' || r == '>' || r == ':' || r == '"' || r == '/' || r == '\\' || r == '|' || r == '?' || r == '*':
			b.WriteRune('_')
			lastSpace = false
		case r == 0 || r == 0x7f || (r < 0x20):
			b.WriteRune('_')
			lastSpace = false
		case unicode.IsSpace(r):
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), " .")
	if out == "" || out == "." || out == ".." {
		out = "track"
	}
	if isWindowsReservedName(out) {
		out = "_" + out
	}
	runes := []rune(out)
	const maxRunes = 120
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
		out = strings.Trim(strings.TrimSpace(string(runes)), " .")
		if out == "" {
			out = "track"
		}
	}
	return out
}

func isWindowsReservedName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(strings.TrimSpace(base))
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 {
		prefix := base[:3]
		digit := base[3]
		if (prefix == "COM" || prefix == "LPT") && digit >= '1' && digit <= '9' {
			return true
		}
	}
	return false
}
