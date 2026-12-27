package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFavoritesPersistenceAtomicAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", FavoritesFileName)
	favorites := []Favorite{
		{
			ID:        " r1 ",
			Title:     " Remota Uno ",
			Artist:    " Banda R ",
			Duration:  3*time.Minute + 4*time.Second,
			Thumbnail: " https://example.invalid/r1.jpg ",
			URL:       " https://music.youtube.com/watch?v=r1 ",
		},
		{ID: "r1", Title: "Duplicada"},
		{ID: "", Title: "Sin id"},
		{ID: "r2", Title: "Remota Dos", Artist: "Banda R", Duration: -time.Second},
	}
	if err := SaveFavoritesFile(path, favorites); err != nil {
		t.Fatalf("SaveFavoritesFile: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, data)
	}
	if len(raw) != 2 {
		t.Fatalf("favoritas normalizadas = %d, quiero 2: %s", len(raw), data)
	}
	for _, key := range []string{"id", "title", "artist", "duration", "thumbnail", "url"} {
		if _, ok := raw[0][key]; !ok {
			t.Fatalf("falta el campo %q en favorites.json: %s", key, data)
		}
	}
	if strings.Contains(string(data), ".tmp") {
		t.Fatalf("no debe quedar temporal en el JSON: %s", data)
	}
	loaded, err := LoadFavoritesFile(path)
	if err != nil {
		t.Fatalf("LoadFavoritesFile: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("favoritas cargadas = %d, quiero 2", len(loaded))
	}
	if loaded[0].ID != "r1" || loaded[0].Title != "Remota Uno" ||
		loaded[0].Artist != "Banda R" || loaded[0].Duration != 3*time.Minute+4*time.Second ||
		loaded[0].Thumbnail != "https://example.invalid/r1.jpg" ||
		loaded[0].URL != "https://music.youtube.com/watch?v=r1" {
		t.Fatalf("favorita 0 = %+v", loaded[0])
	}
	if loaded[1].ID != "r2" || loaded[1].Duration != 0 {
		t.Fatalf("favorita 1 normalizada = %+v", loaded[1])
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != FavoritesFileName {
		t.Fatalf("archivos en el directorio = %v, quiero solo %s", entries, FavoritesFileName)
	}
}

func TestLoadFavoritesFileMissingAndInvalid(t *testing.T) {
	missing := filepath.Join(t.TempDir(), FavoritesFileName)
	got, err := LoadFavoritesFile(missing)
	if err != nil || len(got) != 0 {
		t.Fatalf("favoritas ausentes = %+v, err=%v", got, err)
	}
	invalid := filepath.Join(t.TempDir(), FavoritesFileName)
	if err := os.WriteFile(invalid, []byte(`{"no":"es array"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFavoritesFile(invalid); err == nil {
		t.Fatal("JSON inválido debe devolver error")
	}
}
