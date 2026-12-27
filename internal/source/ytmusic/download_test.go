package ytmusic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeral-dev/takt/internal/source"
)

func TestSanitizeFilenameAndDownloadFilename(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`A/B:C*D?E"F<G>H|I\J`, "A_B_C_D_E_F_G_H_I_J"},
		{"  Muchos   espacios  ", "Muchos espacios"},
		{"CON", "_CON"},
		{"con.mp3", "_con.mp3"},
		{"PRN", "_PRN"},
		{"AUX", "_AUX"},
		{"NUL", "_NUL"},
		{"COM1", "_COM1"},
		{"LPT9", "_LPT9"},
		{"COM0", "COM0"},
		{"...", "track"},
		{"", "track"},
		{"   ", "track"},
		{"a\nb\tc\x00d", "a_b_c_d"},
		{"../..", "_"},
	}
	for _, tc := range cases {
		if got := SanitizeFilename(tc.in); got != tc.want {
			t.Errorf("SanitizeFilename(%q) = %q, quiero %q", tc.in, got, tc.want)
		}
	}
	long := strings.Repeat("á", 160)
	got := SanitizeFilename(long)
	if n := utf8.RuneCountInString(got); n > 120 {
		t.Errorf("nombre largo tiene %d runas, quiero <= 120", n)
	}
	traversal := SanitizeFilename(`..\..\Windows\evil`)
	if strings.ContainsAny(traversal, `/\`) {
		t.Errorf("nombre con traversal conserva separadores: %q", traversal)
	}

	ref := source.TrackRef{
		Source: source.KindYouTubeMusic,
		ID:     "abc",
		Title:  "Canción: Uno?",
		Artist: "Art*ista",
	}
	if name := DownloadFilename(ref); name != "Canción_ Uno_ - Art_ista.mp3" {
		t.Errorf("DownloadFilename = %q", name)
	}
	if name := DownloadFilename(source.TrackRef{ID: "x/y"}); name != "x_y.mp3" {
		t.Errorf("DownloadFilename fallback = %q", name)
	}
}

func TestDownloadUsesExtractorAndFFmpeg(t *testing.T) {
	dest := t.TempDir()
	var downloadArgs, ffArgs []string
	src := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			downloadArgs = append([]string{name}, args...)
			template := ""
			for i := 0; i+1 < len(args); i++ {
				if args[i] == "-o" {
					template = args[i+1]
				}
			}
			if template == "" {
				return nil, errors.New("sin plantilla -o")
			}
			file := strings.Replace(template, "%(ext)s", "webm", 1)
			if err := os.WriteFile(file, []byte("audio"), 0o644); err != nil {
				return nil, err
			}
			// Los temporales parciales no deben elegirse como audio final.
			_ = os.WriteFile(file+".part", []byte("parcial"), 0o644)
			return []byte("ok"), nil
		},
		FFmpegRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			ffArgs = append([]string{name}, args...)
			final := args[len(args)-1]
			if err := os.WriteFile(final, []byte("mp3"), 0o644); err != nil {
				return nil, err
			}
			return nil, nil
		},
	})
	ref := source.TrackRef{
		Source: source.KindYouTubeMusic,
		ID:     "vid1",
		Title:  "Tema: Uno",
		Artist: "Banda*Rara",
		WebURL: "https://music.youtube.com/watch?v=vid1",
	}
	path, err := src.Download(context.Background(), ref, dest)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	wantName := "Tema_ Uno - Banda_Rara.mp3"
	if filepath.Base(path) != wantName || filepath.Dir(path) != dest {
		t.Fatalf("ruta descargada = %q, quiero %q en %q", path, wantName, dest)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "mp3" {
		t.Fatalf("archivo final = %q, err=%v", data, err)
	}
	joined := strings.Join(downloadArgs, " ")
	for _, want := range []string{
		"yt-dlp-test",
		"--no-warnings --no-playlist -f bestaudio/best -o",
		"https://music.youtube.com/watch?v=vid1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args yt-dlp = %q, falta %q", joined, want)
		}
	}
	if downloadArgs[0] != "yt-dlp-test" {
		t.Errorf("extractor usado = %q", downloadArgs[0])
	}
	ffJoined := strings.Join(ffArgs, " ")
	for _, want := range []string{
		"ffmpeg -hide_banner -loglevel error -nostdin -y -i",
		"-vn -codec:a libmp3lame -q:a 2",
	} {
		if !strings.Contains(ffJoined, want) {
			t.Errorf("args ffmpeg = %q, falta %q", ffJoined, want)
		}
	}
}

func TestDownloadErrorsAndCleanup(t *testing.T) {
	ref := source.TrackRef{ID: "x", Title: "Uno"}
	if _, err := New(Options{}).Download(context.Background(), ref, ""); !errors.Is(err, source.ErrUnavailable) {
		t.Errorf("destino vacío error = %v", err)
	}
	if _, err := New(Options{}).Download(context.Background(), source.TrackRef{}, t.TempDir()); !errors.Is(err, source.ErrNotFound) {
		t.Errorf("sin id error = %v", err)
	}

	dest := t.TempDir()
	failExtractor := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("ERROR: video no disponible"), errors.New("exit status 1")
		},
	})
	if _, err := failExtractor.Download(context.Background(), ref, dest); !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "video no disponible") {
		t.Errorf("fallo extractor error = %v", err)
	}

	noFile := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, nil
		},
	})
	if _, err := noFile.Download(context.Background(), ref, dest); !errors.Is(err, source.ErrUnavailable) {
		t.Errorf("sin archivo error = %v", err)
	}

	canceled := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, ctx.Err()
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := canceled.Download(ctx, ref, dest); !errors.Is(err, source.ErrUnavailable) {
		t.Errorf("descarga cancelada error = %v", err)
	}

	ffFail := New(Options{
		Extractor: "yt-dlp-test",
		DownloadRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			template := args[5]
			file := strings.Replace(template, "%(ext)s", "webm", 1)
			if err := os.WriteFile(file, []byte("audio"), 0o644); err != nil {
				return nil, err
			}
			return nil, nil
		},
		FFmpegRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			_ = os.WriteFile(args[len(args)-1], []byte("parcial"), 0o644)
			return []byte("conversion falló"), errors.New("exit status 1")
		},
	})
	if _, err := ffFail.Download(context.Background(), ref, dest); !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "conversion falló") {
		t.Errorf("fallo ffmpeg error = %v", err)
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Errorf("destino debe quedar limpio tras fallo ffmpeg: %v, err=%v", entries, err)
	}
}
