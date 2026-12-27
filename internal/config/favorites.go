package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FavoritesFileName es el archivo local de canciones favoritas de YouTube Music.
const FavoritesFileName = "favorites.json"

// Favorite es una pista de YouTube Music guardada en favorites.json.
type Favorite struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Artist    string        `json:"artist"`
	Duration  time.Duration `json:"duration"`
	Thumbnail string        `json:"thumbnail"`
	URL       string        `json:"url"`
}

// FavoritesPath devuelve la ruta de favorites.json en el directorio de usuario,
// junto a config.json.
func FavoritesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: no se pudo resolver el directorio de configuración: %w", err)
	}
	return filepath.Join(dir, AppName, FavoritesFileName), nil
}

// LoadFavorites lee favorites.json del directorio de usuario.
func LoadFavorites() ([]Favorite, error) {
	path, err := FavoritesPath()
	if err != nil {
		return []Favorite{}, err
	}
	return LoadFavoritesFile(path)
}

// LoadFavoritesFile lee favorites.json desde path. Si no existe devuelve una
// lista vacía sin error.
func LoadFavoritesFile(path string) ([]Favorite, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []Favorite{}, nil
	}
	if err != nil {
		return []Favorite{}, fmt.Errorf("config: no se pudo leer %q: %w", path, err)
	}
	var favorites []Favorite
	if err := json.Unmarshal(data, &favorites); err != nil {
		return []Favorite{}, fmt.Errorf("config: JSON inválido en %q: %w", path, err)
	}
	return normalizeFavorites(favorites), nil
}

// SaveFavorites guarda las favoritas en el directorio de usuario.
func SaveFavorites(favorites []Favorite) error {
	path, err := FavoritesPath()
	if err != nil {
		return err
	}
	return SaveFavoritesFile(path, favorites)
}

// SaveFavoritesFile guarda las favoritas de forma atómica en path, creando el
// directorio padre si no existe.
func SaveFavoritesFile(path string, favorites []Favorite) error {
	favorites = normalizeFavorites(favorites)
	if favorites == nil {
		favorites = []Favorite{}
	}
	data, err := json.MarshalIndent(favorites, "", "  ")
	if err != nil {
		return fmt.Errorf("config: no se pudieron serializar las favoritas: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("config: no se pudo crear el directorio de favoritas: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "favorites-*.tmp")
	if err != nil {
		return fmt.Errorf("config: no se pudo crear el temporal de favoritas: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config: no se pudo escribir %q: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: no se pudo cerrar el temporal de favoritas: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("config: no se pudo guardar %q: %w", path, err)
	}
	return nil
}

func normalizeFavorites(favorites []Favorite) []Favorite {
	if len(favorites) == 0 {
		return []Favorite{}
	}
	out := make([]Favorite, 0, len(favorites))
	seen := make(map[string]bool, len(favorites))
	for _, fav := range favorites {
		fav.ID = strings.TrimSpace(fav.ID)
		if fav.ID == "" || seen[fav.ID] {
			continue
		}
		seen[fav.ID] = true
		fav.Title = strings.TrimSpace(fav.Title)
		fav.Artist = strings.TrimSpace(fav.Artist)
		fav.Thumbnail = strings.TrimSpace(fav.Thumbnail)
		fav.URL = strings.TrimSpace(fav.URL)
		if fav.Duration < 0 {
			fav.Duration = 0
		}
		out = append(out, fav)
	}
	return out
}
