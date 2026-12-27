package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestYTMusicDefaultsAndLegacyCompatibility(t *testing.T) {
	cfg := Default()
	if cfg.YTMusicEnabled {
		t.Fatal("YouTube Music debe iniciar desactivado")
	}
	if cfg.YTMusicExtractor != DefaultYTMusicExtractor {
		t.Fatalf("extractor por defecto = %q", cfg.YTMusicExtractor)
	}
	if DefaultYTMusicExtractor != "yt-dlp" {
		t.Fatalf("constante extractor por defecto = %q", DefaultYTMusicExtractor)
	}
	if cfg.YTMusicCacheTTLSec != DefaultYTMusicCacheTTLSec {
		t.Fatalf("TTL por defecto = %d", cfg.YTMusicCacheTTLSec)
	}
	if DefaultYTMusicCacheTTLSec != 900 {
		t.Fatalf("constante TTL por defecto = %d", DefaultYTMusicCacheTTLSec)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"volume":0.4,"theme":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.YTMusicEnabled || loaded.YTMusicExtractor != "yt-dlp" || loaded.YTMusicCacheTTLSec != 900 {
		t.Fatalf("config legacy no recibió defaults YT: %+v", loaded)
	}
}

func TestYTMusicConfigAtomicRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := Default()
	cfg.Volume = 0.65
	cfg.YTMusicEnabled = true
	cfg.YTMusicExtractor = `C:\tools\yt-dlp.exe`
	cfg.YTMusicCacheTTLSec = 120
	if err := SaveFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"yt_music_enabled", "yt_music_extractor", "yt_music_cache_ttl_sec"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("falta %q en config.json: %s", key, data)
		}
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.YTMusicEnabled || loaded.YTMusicExtractor != cfg.YTMusicExtractor || loaded.YTMusicCacheTTLSec != 120 {
		t.Fatalf("roundtrip YT incompleto: %+v", loaded)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("quedó temporal sin renombrar: %s", e.Name())
		}
	}

	// Un extractor vacío o TTL inválido se normaliza antes de guardar.
	broken := cfg
	broken.YTMusicExtractor = "   "
	broken.YTMusicCacheTTLSec = 0
	if err := SaveFile(path, broken); err != nil {
		t.Fatal(err)
	}
	norm, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if norm.YTMusicExtractor != "yt-dlp" || norm.YTMusicCacheTTLSec != 900 {
		t.Fatalf("normalización YT = %+v", norm)
	}
}
