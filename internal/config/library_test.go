package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveLibraryDirValidatesExistingFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Música Personal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveLibraryDir(dir)
	if err != nil {
		t.Fatalf("ResolveLibraryDir existente: %v", err)
	}
	if got != filepath.Clean(dir) {
		t.Fatalf("ruta resuelta = %q, quiero %q", got, filepath.Clean(dir))
	}

	quoted, err := ResolveLibraryDir(`"` + dir + `"`)
	if err != nil || !strings.EqualFold(quoted, filepath.Clean(dir)) {
		t.Fatalf("ruta entre comillas = %q, err=%v", quoted, err)
	}

	t.Setenv("TAKT_TEST_LIBRARY", dir)
	expanded, err := ResolveLibraryDir("%TAKT_TEST_LIBRARY%")
	if err != nil {
		t.Fatalf("ResolveLibraryDir con variable de entorno: %v", err)
	}
	if expanded != filepath.Clean(dir) {
		t.Fatalf("ruta expandida = %q, quiero %q", expanded, filepath.Clean(dir))
	}

	missing := filepath.Join(t.TempDir(), "no-existe")
	if _, err := ResolveLibraryDir(missing); err == nil {
		t.Fatal("una carpeta inexistente debe devolver error")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("ResolveLibraryDir no debe crear rutas inexistentes: %v", err)
	}

	file := filepath.Join(t.TempDir(), "archivo.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveLibraryDir(file); err == nil {
		t.Fatal("un archivo no debe aceptarse como biblioteca")
	}
}

func TestSaveLoadPersistsLibraryDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	cfg.LibraryDir = filepath.Join(t.TempDir(), "Mi Música")
	if err := SaveFile(path, cfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if loaded.LibraryDir != filepath.Clean(cfg.LibraryDir) {
		t.Fatalf("LibraryDir cargado = %q, quiero %q", loaded.LibraryDir, filepath.Clean(cfg.LibraryDir))
	}
}
