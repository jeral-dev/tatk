package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeral-dev/takt/internal/source"
)

func writeFakeBinaryAudio(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecodeHTTPStreamUsesConfiguredFFmpegPath(t *testing.T) {
	root := t.TempDir()
	ffmpegPath := writeFakeBinaryAudio(t, filepath.Join(root, "tools", "ffmpeg.exe"))
	oldRun := runFFmpeg
	gotBinary := ""
	runFFmpeg = func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		gotBinary = binary
		if len(args) == 0 {
			t.Fatal("ffmpeg sin args")
		}
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(128), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil
	}
	t.Cleanup(func() { runFFmpeg = oldRun })

	stream, format, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:        "https://media.example/140.m4a",
		MIME:       "audio/mp4",
		Codec:      "aac",
		FFmpegPath: ffmpegPath,
	})
	if err != nil {
		t.Fatalf("decodeHTTPStream con FFmpegPath configurado: %v", err)
	}
	if gotBinary != ffmpegPath {
		t.Fatalf("ffmpeg binario = %q, quiero %q", gotBinary, ffmpegPath)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 {
		t.Fatalf("formato WAV = %+v", format)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close stream: %v", err)
	}
}

func TestDecodeExtractorPipeUsesConfiguredPaths(t *testing.T) {
	root := t.TempDir()
	ffmpegPath := writeFakeBinaryAudio(t, filepath.Join(root, "tools", "ffmpeg.exe"))
	extractorPath := writeFakeBinaryAudio(t, filepath.Join(root, "tools", "yt-dlp.exe"))
	oldPipe := runFFmpegPipe
	gotExtractor, gotFFmpeg := "", ""
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		gotExtractor, gotFFmpeg = extractorBin, ffmpegBin
		if len(args) == 0 {
			t.Fatal("ffmpeg pipe sin args")
		}
		if err := os.WriteFile(args[len(args)-1], tinyWAVBytes(128), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, nil, nil, nil
	}
	t.Cleanup(func() { runFFmpegPipe = oldPipe })

	stream, format, err := decodeWithExtractorPipe(context.Background(), source.StreamInfo{
		FallbackURL: "https://music.youtube.com/watch?v=abc",
		Extractor:   extractorPath,
		FFmpegPath:  ffmpegPath,
	})
	if err != nil {
		t.Fatalf("decodeWithExtractorPipe: %v", err)
	}
	if gotExtractor != extractorPath || gotFFmpeg != ffmpegPath {
		t.Fatalf("binarios = %q / %q, quiero %q / %q", gotExtractor, gotFFmpeg, extractorPath, ffmpegPath)
	}
	if format.SampleRate != 44100 || format.NumChannels != 2 {
		t.Fatalf("formato WAV = %+v", format)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close stream: %v", err)
	}
}

func TestDecodeErrorsDistinguishMissingBinaryFromExecution(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())

	missingPath := filepath.Join(t.TempDir(), "no-existe", "ffmpeg.exe")
	_, _, err := decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:        "https://media.example/140.m4a",
		MIME:       "audio/mp4",
		Codec:      "aac",
		FFmpegPath: missingPath,
	})
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "ffmpeg") ||
		!strings.Contains(err.Error(), "no se encontró") || !strings.Contains(err.Error(), "ruta configurada") {
		t.Fatalf("ffmpeg ausente/inválido = %v", err)
	}
	if strings.Contains(err.Error(), "falló al convertir") {
		t.Fatalf("ffmpeg ausente no debe reportarse como fallo de conversión: %v", err)
	}

	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		return []byte("codec not found"), errors.New("exit status 1")
	})
	_, _, err = decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:   "https://media.example/140.m4a",
		MIME:  "audio/mp4",
		Codec: "aac",
	})
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "ffmpeg falló al convertir") ||
		strings.Contains(err.Error(), "no se encontró") {
		t.Fatalf("fallo de ejecución de ffmpeg = %v", err)
	}

	installFakeFFmpeg(t, func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("start falló: %w", os.ErrNotExist)
	})
	_, _, err = decodeHTTPStream(context.Background(), source.StreamInfo{
		URL:   "https://media.example/140.m4a",
		MIME:  "audio/mp4",
		Codec: "aac",
	})
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "no se encontró") {
		t.Fatalf("ffmpeg ausente al iniciar proceso = %v", err)
	}
}

func TestExtractorPipeErrorsDistinguishMissingBinaryFromExecution(t *testing.T) {
	forbidden := &source.StreamInfo{
		FallbackURL: "https://music.youtube.com/watch?v=abc",
		Extractor:   "yt-dlp-falta",
	}
	oldLookFF, oldLookExt, oldPipe := lookPathFFmpeg, lookPathExtractor, runFFmpegPipe
	lookPathFFmpeg = func(string) (string, error) { return "ffmpeg-fake", nil }
	lookPathExtractor = func(string) (string, error) {
		return "", fmt.Errorf("no encontrado: %w", exec.ErrNotFound)
	}
	t.Cleanup(func() {
		lookPathFFmpeg, lookPathExtractor, runFFmpegPipe = oldLookFF, oldLookExt, oldPipe
	})

	_, _, err := decodeWithExtractorPipe(context.Background(), *forbidden)
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "no se encontró") ||
		!strings.Contains(err.Error(), "yt-dlp-falta") {
		t.Fatalf("extractor ausente en tubería = %v", err)
	}

	lookPathExtractor = func(string) (string, error) { return "yt-dlp-fake", nil }
	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		return nil, nil, fmt.Errorf("start falló: %w", os.ErrNotExist), nil
	}
	_, _, err = decodeWithExtractorPipe(context.Background(), *forbidden)
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "ffmpeg") ||
		!strings.Contains(err.Error(), "no se encontró") {
		t.Fatalf("ffmpeg ausente al iniciar tubería = %v", err)
	}

	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		missing := fmt.Errorf("start falló: %w", os.ErrNotExist)
		return nil, nil, missing, missing
	}
	_, _, err = decodeWithExtractorPipe(context.Background(), *forbidden)
	if !errors.Is(err, ErrStreamUnsupported) || !strings.Contains(err.Error(), "extractor") ||
		!strings.Contains(err.Error(), "no se encontró") {
		t.Fatalf("extractor ausente al iniciar tubería = %v", err)
	}

	runFFmpegPipe = func(ctx context.Context, extractorBin, target, ffmpegBin string, args ...string) ([]byte, []byte, error, error) {
		return []byte("error de conversión"), []byte("extractor falló"), errors.New("exit status 1"), nil
	}
	_, _, err = decodeWithExtractorPipe(context.Background(), *forbidden)
	if !errors.Is(err, ErrStreamUnavailable) || !strings.Contains(err.Error(), "la tubería") ||
		!strings.Contains(err.Error(), "exit status 1") || strings.Contains(err.Error(), "no se encontró") {
		t.Fatalf("fallo de ejecución de la tubería = %v", err)
	}
}
