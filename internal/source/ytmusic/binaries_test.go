package ytmusic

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

func flagValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func writeFakeBinary(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDownloadUsesConfiguredExtractorAndFFmpegPaths(t *testing.T) {
	root := t.TempDir()
	extractorPath := writeFakeBinary(t, filepath.Join(root, "tools", "yt-dlp.exe"))
	ffmpegPath := writeFakeBinary(t, filepath.Join(root, "tools", "ffmpeg.exe"))

	src := New(Options{
		Extractor:  extractorPath,
		FFmpegPath: ffmpegPath,
		CacheDir:   t.TempDir(),
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name != extractorPath {
				t.Fatalf("extractor binario = %q, quiero %q", name, extractorPath)
			}
			if got := flagValue(args, "--ffmpeg-location"); got != ffmpegPath {
				t.Fatalf("--ffmpeg-location = %q, quiero %q (args=%v)", got, ffmpegPath, args)
			}
			template := ""
			for i := 0; i+1 < len(args); i++ {
				if args[i] == "-o" {
					template = args[i+1]
				}
			}
			if template == "" {
				t.Fatalf("args sin -o: %v", args)
			}
			out := filepath.Join(filepath.Dir(template), "audio.webm")
			if err := os.WriteFile(out, []byte("webm"), 0o644); err != nil {
				return nil, err
			}
			return nil, nil
		},
		FFmpegRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name != ffmpegPath {
				t.Fatalf("ffmpeg binario = %q, quiero %q", name, ffmpegPath)
			}
			if len(args) == 0 {
				t.Fatal("ffmpeg sin args")
			}
			if err := os.WriteFile(args[len(args)-1], []byte("mp3-data"), 0o644); err != nil {
				return nil, err
			}
			return nil, nil
		},
	})
	dest := t.TempDir()
	got, err := src.Download(context.Background(), source.TrackRef{
		Source: source.KindYouTubeMusic,
		ID:     "abc123",
		Title:  "Pista",
	}, dest)
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if filepath.Dir(got) != dest {
		t.Fatalf("Download ruta = %q, quiero en %q", got, dest)
	}
}

func TestFFmpegCommandResolutionAndMissingBinary(t *testing.T) {
	ffmpegPath := writeFakeBinary(t, filepath.Join(t.TempDir(), "ffmpeg.exe"))
	src := New(Options{FFmpegPath: ffmpegPath, CacheDir: t.TempDir()})
	got, err := src.ffmpegCommand()
	if err != nil || got != ffmpegPath {
		t.Fatalf("ffmpegCommand configurado = %q, %v; quiero %q", got, err, ffmpegPath)
	}

	injected := New(Options{CacheDir: t.TempDir(), FFmpegRunner: func(context.Context, string, ...string) ([]byte, error) {
		return nil, nil
	}})
	if got, err := injected.ffmpegCommand(); err != nil || got != "ffmpeg" {
		t.Fatalf("ffmpegCommand con runner inyectado y vacío = %q, %v; quiero ffmpeg", got, err)
	}

	missingPath := filepath.Join(t.TempDir(), "no-existe", "ffmpeg.exe")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	missing := New(Options{FFmpegPath: missingPath, CacheDir: t.TempDir()})
	if _, err := missing.ffmpegCommand(); err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("ffmpeg ausente debe devolver error claro: %v", err)
	}
}

func TestResolvePropagatesConfiguredFFmpegPath(t *testing.T) {
	ffmpegPath := writeFakeBinary(t, filepath.Join(t.TempDir(), "custom-ffmpeg.exe"))
	src := New(Options{
		Extractor:  "yt-dlp-test",
		FFmpegPath: ffmpegPath,
		CacheDir:   t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte(`{"url":"https://stream.example/140.m4a","ext":"m4a","acodec":"aac"}`), nil
		},
	})
	info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "abc"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if info.FFmpegPath != ffmpegPath {
		t.Fatalf("StreamInfo.FFmpegPath = %q, quiero %q", info.FFmpegPath, ffmpegPath)
	}
}

func TestSearchAndResolvePassFFmpegLocation(t *testing.T) {
	root := t.TempDir()
	extractorPath := writeFakeBinary(t, filepath.Join(root, "tools", "yt-dlp.exe"))
	ffmpegPath := writeFakeBinary(t, filepath.Join(root, "tools", "ffmpeg.exe"))
	var seen [][]string
	src := New(Options{
		Extractor:  extractorPath,
		FFmpegPath: ffmpegPath,
		CacheDir:   t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name != extractorPath {
				t.Fatalf("extractor binario = %q, quiero %q", name, extractorPath)
			}
			seen = append(seen, append([]string(nil), args...))
			if containsArg(args, "--flat-playlist") {
				return []byte(`{"entries":[{"id":"abc","title":"Uno"}]}`), nil
			}
			return []byte(`{"url":"https://stream.example/audio.mp3","ext":"mp3","acodec":"mp3"}`), nil
		},
	})
	if _, err := src.Search(context.Background(), source.SearchQuery{Text: "hola"}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if _, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "abc"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("llamadas al extractor = %d, quiero 2", len(seen))
	}
	for i, args := range seen {
		if got := flagValue(args, "--ffmpeg-location"); got != ffmpegPath {
			t.Fatalf("llamada %d: --ffmpeg-location = %q, quiero %q (args=%v)", i, got, ffmpegPath, args)
		}
	}
}

func TestSearchAndResolveWithoutFFmpegOmitLocationFlag(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	missing := filepath.Join(t.TempDir(), "no-existe", "ffmpeg.exe")
	var seen [][]string
	src := New(Options{
		Extractor:  "yt-dlp-test",
		FFmpegPath: missing,
		CacheDir:   t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			seen = append(seen, append([]string(nil), args...))
			if containsArg(args, "--flat-playlist") {
				return []byte(`{"entries":[{"id":"abc","title":"Uno"}]}`), nil
			}
			return []byte(`{"url":"https://stream.example/audio.mp3","ext":"mp3","acodec":"mp3"}`), nil
		},
	})
	if _, err := src.Search(context.Background(), source.SearchQuery{Text: "hola"}); err != nil {
		t.Fatalf("Search sin ffmpeg debe seguir funcionando: %v", err)
	}
	if _, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "abc"}); err != nil {
		t.Fatalf("Resolve sin ffmpeg debe seguir funcionando: %v", err)
	}
	for i, args := range seen {
		if containsArg(args, "--ffmpeg-location") {
			t.Fatalf("llamada %d no debe incluir --ffmpeg-location si ffmpeg falta: %v", i, args)
		}
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestBinaryErrorsDistinguishMissingFromExecution(t *testing.T) {
	ctx := context.Background()
	ref := source.TrackRef{Source: source.KindYouTubeMusic, ID: "abc"}

	missingExtractor := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, fmt.Errorf("start falló: %w", exec.ErrNotFound)
		},
	})
	_, err := missingExtractor.Download(ctx, ref, t.TempDir())
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "no encontrado") ||
		!strings.Contains(err.Error(), "yt-dlp-test") {
		t.Fatalf("extractor ausente en Download = %v", err)
	}
	if strings.Contains(err.Error(), "falló la ejecución") {
		t.Fatalf("extractor ausente no debe reportarse como error de ejecución: %v", err)
	}

	invalidExtractorPath := filepath.Join(t.TempDir(), "no-existe", "yt-dlp.exe")
	badPath := New(Options{
		Extractor: invalidExtractorPath,
		CacheDir:  t.TempDir(),
	})
	// El fallback de PATH/LocalAppData debe estar vacío para que la ruta
	// configurada inválida no se resuelva por accidente.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	_, err = badPath.Search(ctx, source.SearchQuery{Text: "x"})
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "no encontrado o ruta inválida") {
		t.Fatalf("ruta de extractor inválida = %v", err)
	}

	execFailing := New(Options{
		Extractor: "yt-dlp-test",
		CacheDir:  t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, errors.New("exit status 1")
		},
	})
	_, err = execFailing.Search(ctx, source.SearchQuery{Text: "x"})
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "falló la ejecución") ||
		strings.Contains(err.Error(), "no encontrado") {
		t.Fatalf("error de ejecución del extractor = %v", err)
	}

	downloadFailing := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("ERROR: red caída"), errors.New("exit status 1")
		},
	})
	_, err = downloadFailing.Download(ctx, ref, t.TempDir())
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "falló la ejecución") ||
		!strings.Contains(err.Error(), "red caída") || strings.Contains(err.Error(), "no encontrado") {
		t.Fatalf("error de ejecución en Download = %v", err)
	}

	noFFmpeg := New(Options{
		Extractor:  "yt-dlp-test",
		FFmpegPath: filepath.Join(t.TempDir(), "no-existe", "ffmpeg.exe"),
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			template := flagValue(args, "-o")
			if template == "" {
				t.Fatalf("args sin -o: %v", args)
			}
			if err := os.WriteFile(strings.Replace(template, "%(ext)s", "webm", 1), []byte("audio"), 0o644); err != nil {
				return nil, err
			}
			return nil, nil
		},
	})
	_, err = noFFmpeg.Download(ctx, ref, t.TempDir())
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "ffmpeg") ||
		!strings.Contains(err.Error(), "no encontrado o ruta inválida") {
		t.Fatalf("ffmpeg ausente/inválido en Download = %v", err)
	}
}
