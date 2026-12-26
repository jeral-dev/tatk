package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveLoadPersistsThemeAtomically(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt", ConfigFileName)

	if got := Default(); got.Theme != DefaultTheme || got.Volume != DefaultVolume {
		t.Fatalf("Default() = %+v", got)
	}

	cfg := Default()
	cfg.Theme = "midnight"
	cfg.Volume = 0.45
	cfg.LastAlbum = "Alpha"
	cfg.LastTrack = "alpha/01.mp3"
	cfg.Shuffle = true
	if err := SaveFile(path, cfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"theme": "midnight"`) {
		t.Fatalf("config.json sin campo theme: %s", raw)
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if loaded != cfg {
		t.Fatalf("LoadFile = %+v, quiero %+v", loaded, cfg)
	}

	cfg.Theme = "  "
	if err := SaveFile(path, cfg); err != nil {
		t.Fatalf("SaveFile sin tema: %v", err)
	}
	loaded, err = LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Theme != DefaultTheme {
		t.Fatalf("tema vacío normalizado = %q, quiero %q", loaded.Theme, DefaultTheme)
	}

	missing, err := LoadFile(filepath.Join(t.TempDir(), "no-existe.json"))
	if err != nil {
		t.Fatalf("LoadFile inexistente: %v", err)
	}
	if missing != Default() {
		t.Fatalf("config por defecto = %+v", missing)
	}
}

func TestLoadThemesValidatesColorsAndWarnsWithoutPanic(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("midnight.json", `{
		"name": " Midnight ",
		"author": " Jeral ",
		"bg": "#0B0D12",
		"fg": "#F2F3F7",
		"accent": "#FFAA33",
		"secondary": "#66CCFF",
		"border": "#445566"
	}`)
	write("roto.json", `{"name": "Roto"`)
	write("incompleto.json", `{"name":"Incompleto","author":"Alguien","bg":"#000000","fg":"#ffffff","accent":"#123456","secondary":"#abcdef"}`)
	write("color.json", `{"name":"Color","author":"Alguien","bg":"#000000","fg":"#ffffff","accent":"rojo","secondary":"#abcdef","border":"#334455"}`)
	write("default.json", `{"name":"Default file","author":"Alguien","bg":"#000000","fg":"#ffffff","accent":"#123456","secondary":"#abcdef","border":"#334455"}`)
	write("notas.txt", "no es un tema")

	themes, warnings, err := LoadThemesFrom(dir)
	if err != nil {
		t.Fatalf("LoadThemesFrom: %v", err)
	}
	if len(themes) != 2 {
		t.Fatalf("temas = %d, quiero builtin + 1 válido: %+v", len(themes), themes)
	}
	if themes[0].ID != DefaultTheme {
		t.Fatalf("primer tema = %q, quiero default", themes[0].ID)
	}
	got := themes[1]
	if got.ID != "midnight" || got.Name != "Midnight" || got.Author != "Jeral" {
		t.Fatalf("tema válido = %+v", got)
	}
	if got.BG != "#0b0d12" || got.FG != "#f2f3f7" || got.Accent != "#ffaa33" ||
		got.Secondary != "#66ccff" || got.Border != "#445566" {
		t.Fatalf("colores normalizados = %+v", got)
	}
	if len(warnings) != 4 {
		t.Fatalf("avisos = %d (%v), quiero 4", len(warnings), warnings)
	}
	for _, want := range []string{"roto.json", "incompleto.json", "color.json", "default.json"} {
		found := false
		for _, w := range warnings {
			if strings.Contains(w, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("falta aviso de %s en %v", want, warnings)
		}
	}
	if _, ok := FindTheme(themes, "roto"); ok {
		t.Fatal("el tema corrupto no debe cargarse")
	}
	if _, ok := FindTheme(themes, DefaultTheme); !ok {
		t.Fatal("default debe seguir disponible")
	}
}

func TestLoadThemesFromCreatesMissingFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nuevo", "addons")
	themes, warnings, err := LoadThemesFrom(dir)
	if err != nil {
		t.Fatalf("LoadThemesFrom: %v", err)
	}
	if len(themes) != 1 || themes[0].ID != DefaultTheme || len(warnings) != 0 {
		t.Fatalf("temas=%+v avisos=%v", themes, warnings)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("no se creó addons/: %v", err)
	}
}

func TestValidHexColor(t *testing.T) {
	for _, ok := range []string{"#000000", "#ffffff", "#9D7CFF", "#a1b2c3"} {
		if !ValidHexColor(ok) {
			t.Errorf("ValidHexColor(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "fff", "#fff", "#12345", "#1234567", "#12345g", "red", " #123456"} {
		if ValidHexColor(bad) {
			t.Errorf("ValidHexColor(%q) = true", bad)
		}
	}
}
