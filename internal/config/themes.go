package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// maxThemeFileSize evita leer archivos desproporcionados en addons/.
const maxThemeFileSize = 512 * 1024

// Theme describe un tema cargado desde addons/*.json. El tema incorporado
// "default" conserva la paleta ANSI 256 definida en internal/ui/styles.go.
type Theme struct {
	ID        string `json:"-"`
	Name      string `json:"name"`
	Author    string `json:"author"`
	BG        string `json:"bg"`
	FG        string `json:"fg"`
	Accent    string `json:"accent"`
	Secondary string `json:"secondary"`
	Border    string `json:"border"`
	File      string `json:"-"`
}

// BuiltinTheme devuelve el tema por defecto, siempre disponible.
func BuiltinTheme() Theme {
	return Theme{ID: DefaultTheme, Name: DefaultTheme, Author: "Takt"}
}

// AddonsDir resuelve y crea addons/ junto a config.json. Si no se puede
// resolver la ruta de configuración, usa <LibraryDir>/addons como respaldo.
func AddonsDir() (string, error) {
	var dir string
	if path, err := ConfigPath(); err == nil && path != "" {
		dir = filepath.Join(filepath.Dir(path), AddonsFolderName)
	} else {
		lib, lerr := LibraryDir()
		if lerr != nil {
			if err != nil {
				return "", err
			}
			return "", lerr
		}
		dir = filepath.Join(lib, AddonsFolderName)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("config: no se pudo crear la carpeta de addons %q: %w", dir, err)
	}
	return dir, nil
}

// LoadThemes carga el tema incorporado y los temas válidos de addons/.
// Los archivos inválidos se omiten y se describen en warnings; nunca produce pánico.
func LoadThemes() ([]Theme, []string, error) {
	dir, err := AddonsDir()
	if err != nil {
		return []Theme{BuiltinTheme()}, []string{err.Error()}, err
	}
	return LoadThemesFrom(dir)
}

// LoadThemesFrom carga el tema incorporado y los temas válidos de dir.
func LoadThemesFrom(dir string) ([]Theme, []string, error) {
	themes := []Theme{BuiltinTheme()}
	var warnings []string
	if err := os.MkdirAll(dir, 0o755); err != nil {
		err = fmt.Errorf("config: no se pudo crear la carpeta de addons %q: %w", dir, err)
		return themes, []string{err.Error()}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		err = fmt.Errorf("config: no se pudo leer la carpeta de addons %q: %w", dir, err)
		return themes, []string{err.Error()}, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}
		theme, err := readThemeFile(dir, entry.Name())
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("tema %q ignorado: %v", entry.Name(), err))
			continue
		}
		themes = append(themes, theme)
	}
	return themes, warnings, nil
}

func readThemeFile(dir, name string) (Theme, error) {
	id := strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name)))
	if id == "" || strings.EqualFold(id, DefaultTheme) {
		return Theme{}, errors.New("id reservado o vacío (usa otro nombre de archivo)")
	}
	path := filepath.Join(dir, name)
	info, err := os.Stat(path)
	if err != nil {
		return Theme{}, err
	}
	if info.Size() > maxThemeFileSize {
		return Theme{}, fmt.Errorf("archivo demasiado grande (%d bytes)", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Theme{}, err
	}
	var raw Theme
	if err := json.Unmarshal(data, &raw); err != nil {
		return Theme{}, fmt.Errorf("JSON inválido: %w", err)
	}
	raw.ID = id
	raw.File = path
	if err := validateTheme(&raw); err != nil {
		return Theme{}, err
	}
	return raw, nil
}

func validateTheme(t *Theme) error {
	t.Name = strings.TrimSpace(t.Name)
	t.Author = strings.TrimSpace(t.Author)
	t.BG = strings.ToLower(strings.TrimSpace(t.BG))
	t.FG = strings.ToLower(strings.TrimSpace(t.FG))
	t.Accent = strings.ToLower(strings.TrimSpace(t.Accent))
	t.Secondary = strings.ToLower(strings.TrimSpace(t.Secondary))
	t.Border = strings.ToLower(strings.TrimSpace(t.Border))

	if t.Name == "" {
		return errors.New("falta name")
	}
	if t.Author == "" {
		return errors.New("falta author")
	}
	fields := []struct {
		name  string
		value string
	}{
		{"bg", t.BG},
		{"fg", t.FG},
		{"accent", t.Accent},
		{"secondary", t.Secondary},
		{"border", t.Border},
	}
	for _, field := range fields {
		if field.value == "" {
			return fmt.Errorf("falta %s", field.name)
		}
		if !ValidHexColor(field.value) {
			return fmt.Errorf("color inválido en %s: %q (formato #rrggbb)", field.name, field.value)
		}
	}
	return nil
}

// ValidHexColor comprueba el formato estricto #rrggbb.
func ValidHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

// FindTheme busca un tema por ID en una lista ya cargada.
func FindTheme(themes []Theme, id string) (Theme, bool) {
	for _, t := range themes {
		if t.ID == id {
			return t, true
		}
	}
	return Theme{}, false
}
