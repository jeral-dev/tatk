package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	AppName           = "takt"
	LibraryFolderName = "Takt"
	ConfigFileName    = "config.json"
	AddonsFolderName  = "addons"
	DefaultTheme      = "default"
	DefaultVolume     = 0.8
	DefaultBars       = 16
	DefaultArtCols    = 32
	DefaultArtRows    = 16

	DefaultYTMusicExtractor   = "yt-dlp"
	DefaultYTMusicCacheTTLSec = 900
)

// Config es el contenido persistido en config.json.
type Config struct {
	Volume             float64 `json:"volume"`
	LastAlbum          string  `json:"last_album"`
	LastTrack          string  `json:"last_track"`
	Shuffle            bool    `json:"shuffle"`
	RepeatOne          bool    `json:"repeat_one,omitempty"`
	Theme              string  `json:"theme"`
	LibraryDir         string  `json:"library_dir,omitempty"`
	YTMusicEnabled     bool    `json:"yt_music_enabled,omitempty"`
	YTMusicExtractor   string  `json:"yt_music_extractor,omitempty"`
	FFmpegPath         string  `json:"ffmpeg_path,omitempty"`
	YTMusicCacheTTLSec int     `json:"yt_music_cache_ttl_sec,omitempty"`
	DiscordRPCEnabled  bool    `json:"discord_rpc_enabled"`
}

func Default() Config {
	return Config{
		Volume:             DefaultVolume,
		Theme:              DefaultTheme,
		YTMusicExtractor:   DefaultYTMusicExtractor,
		YTMusicCacheTTLSec: DefaultYTMusicCacheTTLSec,
	}
}

// LibraryDir resuelve <Música>\Takt y crea la carpeta si no existe.
func LibraryDir() (string, error) {
	music, err := MusicDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(music, LibraryFolderName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("config: no se pudo crear la biblioteca %q: %w", dir, err)
	}
	return dir, nil
}

// DefaultLibraryDir mantiene el nombre de la Fase 1; crea la carpeta.
func DefaultLibraryDir() (string, error) {
	return LibraryDir()
}

// DownloadsDir resuelve <Música>\Downloads sin crearla.
func DownloadsDir() (string, error) {
	music, err := MusicDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(music, "Downloads"), nil
}

// ResolveLibraryDir resuelve la carpeta de biblioteca configurada por el
// usuario. Vacía usa <Música>\Takt; si es otra ruta la limpia, expande
// variables de entorno, la hace absoluta y comprueba que sea una carpeta
// existente (no crea rutas arbitrarias por error).
func ResolveLibraryDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	dir = strings.TrimSpace(strings.Trim(dir, `"`))
	if dir == "" {
		return LibraryDir()
	}
	dir = expandLibraryEnv(dir)
	if !filepath.IsAbs(dir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("config: ruta de biblioteca inválida %q: %w", dir, err)
		}
		dir = abs
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("config: la carpeta de biblioteca %q no existe", dir)
		}
		return "", fmt.Errorf("config: no se pudo abrir la biblioteca %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("config: %q no es un directorio", dir)
	}
	return dir, nil
}

func expandLibraryEnv(s string) string {
	s = os.ExpandEnv(s)
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '%' {
			if end := strings.IndexByte(s[i+1:], '%'); end >= 0 {
				name := s[i+1 : i+1+end]
				if name != "" {
					if val, ok := os.LookupEnv(name); ok {
						b.WriteString(val)
						i += end + 2
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// ConfigPath devuelve la ruta de config.json en el directorio de usuario.
func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: no se pudo resolver el directorio de configuración: %w", err)
	}
	return filepath.Join(dir, AppName, ConfigFileName), nil
}

// Load lee la configuración del usuario; si no existe, devuelve Default().
func Load() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Default(), err
	}
	return LoadFile(path)
}

// Save escribe la configuración en la ruta de usuario.
func Save(cfg Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return SaveFile(path, cfg)
}

// LoadFile lee config.json desde path. Si no existe devuelve Default().
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), fmt.Errorf("config: no se pudo leer %q: %w", path, err)
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("config: JSON inválido en %q: %w", path, err)
	}
	return normalize(cfg), nil
}

// SaveFile guarda cfg de forma atómica en path, creando el directorio padre.
func SaveFile(path string, cfg Config) error {
	cfg = normalize(cfg)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("config: no se pudo serializar: %w", err)
	}
	data = append(data, '\n')

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("config: no se pudo crear el directorio de configuración: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return fmt.Errorf("config: no se pudo crear el temporal: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config: no se pudo escribir %q: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: no se pudo cerrar el temporal: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("config: no se pudo guardar %q: %w", path, err)
	}
	return nil
}

func normalize(cfg Config) Config {
	cfg.Volume = clampVolume(cfg.Volume)
	cfg.Theme = strings.TrimSpace(cfg.Theme)
	if cfg.Theme == "" {
		cfg.Theme = DefaultTheme
	}
	cfg.LibraryDir = strings.TrimSpace(cfg.LibraryDir)
	if cfg.LibraryDir != "" {
		cfg.LibraryDir = filepath.Clean(strings.Trim(cfg.LibraryDir, `"`))
	}
	cfg.YTMusicExtractor = normalizeBinarySetting(cfg.YTMusicExtractor)
	if cfg.YTMusicExtractor == "" {
		cfg.YTMusicExtractor = DefaultYTMusicExtractor
	}
	cfg.FFmpegPath = normalizeBinarySetting(cfg.FFmpegPath)
	if cfg.YTMusicCacheTTLSec <= 0 {
		cfg.YTMusicCacheTTLSec = DefaultYTMusicCacheTTLSec
	}
	return cfg
}

// NormalizeBinarySetting limpia espacios/comillas y expande variables de
// entorno ($VAR, ${VAR} y %VAR%) en rutas o comandos de binarios.
func NormalizeBinarySetting(raw string) string {
	v := strings.TrimSpace(raw)
	v = strings.TrimSpace(strings.Trim(v, `"`))
	if v == "" {
		return ""
	}
	v = strings.TrimSpace(expandLibraryEnv(v))
	if v == "" {
		return ""
	}
	return filepath.Clean(v)
}

func normalizeBinarySetting(raw string) string {
	return NormalizeBinarySetting(raw)
}

func clampVolume(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
