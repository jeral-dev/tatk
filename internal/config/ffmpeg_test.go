package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFFmpegPathLoadExpandAndRoundTripPreservesExistingFields(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TAKT_FFMPEG_TEST_DIR", root)
	src := filepath.Join(root, "config.json")
	raw := `{
  "volume": 0.55,
  "last_album": "Alpha",
  "last_track": "alpha/02.mp3",
  "shuffle": true,
  "repeat_one": true,
  "theme": "midnight",
  "library_dir": "C:\\Musica\\Takt",
  "yt_music_enabled": true,
  "yt_music_extractor": "%TAKT_FFMPEG_TEST_DIR%\\bin\\yt-dlp.exe",
  "ffmpeg_path": "$TAKT_FFMPEG_TEST_DIR/bin/ffmpeg.exe",
  "yt_music_cache_ttl_sec": 120,
  "discord_rpc_enabled": true
}`
	if err := os.WriteFile(src, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(src)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	wantFFmpeg := filepath.Join(root, "bin", "ffmpeg.exe")
	wantExtractor := filepath.Join(root, "bin", "yt-dlp.exe")
	if cfg.FFmpegPath != wantFFmpeg {
		t.Fatalf("FFmpegPath = %q, quiero %q", cfg.FFmpegPath, wantFFmpeg)
	}
	if cfg.YTMusicExtractor != wantExtractor {
		t.Fatalf("YTMusicExtractor = %q, quiero %q", cfg.YTMusicExtractor, wantExtractor)
	}

	out := filepath.Join(t.TempDir(), "config.json")
	if err := SaveFile(out, cfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	saved, err := LoadFile(out)
	if err != nil {
		t.Fatalf("LoadFile guardado: %v", err)
	}
	if saved.FFmpegPath != wantFFmpeg || saved.YTMusicExtractor != wantExtractor {
		t.Fatalf("roundtrip binarios = %q / %q", saved.FFmpegPath, saved.YTMusicExtractor)
	}
	if saved.Volume != cfg.Volume || saved.LastAlbum != "Alpha" || saved.LastTrack != "alpha/02.mp3" ||
		!saved.Shuffle || !saved.RepeatOne || saved.Theme != "midnight" || saved.LibraryDir != cfg.LibraryDir ||
		!saved.YTMusicEnabled || saved.YTMusicCacheTTLSec != 120 || !saved.DiscordRPCEnabled {
		t.Fatalf("roundtrip perdió campos existentes: %+v", saved)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"ffmpeg_path"`) {
		t.Fatalf("config guardada sin ffmpeg_path: %s", data)
	}
}

func TestFFmpegPathLegacyDefaultAndCleanNormalization(t *testing.T) {
	legacy := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(legacy, []byte(`{"volume":0.7,"theme":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FFmpegPath != "" {
		t.Fatalf("legacy FFmpegPath = %q, quiero vacío", cfg.FFmpegPath)
	}
	if cfg.YTMusicExtractor != DefaultYTMusicExtractor {
		t.Fatalf("legacy extractor = %q, quiero %q", cfg.YTMusicExtractor, DefaultYTMusicExtractor)
	}

	root := t.TempDir()
	t.Setenv("TAKT_FFMPEG_TEST_DIR", root)
	out := filepath.Join(t.TempDir(), "config.json")
	cfg.FFmpegPath = `  "%TAKT_FFMPEG_TEST_DIR%\tools\ffmpeg.exe"  `
	cfg.YTMusicExtractor = `  "$TAKT_FFMPEG_TEST_DIR/bin/yt-dlp.exe"  `
	if err := SaveFile(out, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if saved.FFmpegPath != filepath.Join(root, "tools", "ffmpeg.exe") {
		t.Fatalf("FFmpegPath normalizado = %q", saved.FFmpegPath)
	}
	if saved.YTMusicExtractor != filepath.Join(root, "bin", "yt-dlp.exe") {
		t.Fatalf("YTMusicExtractor normalizado = %q", saved.YTMusicExtractor)
	}

	// Por defecto ffmpeg_path se omite (omitempty) para no ensuciar config.json.
	blank := filepath.Join(t.TempDir(), "blank.json")
	if err := SaveFile(blank, Default()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(blank)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "ffmpeg_path") {
		t.Fatalf("Default no debe serializar ffmpeg_path: %s", data)
	}
}
