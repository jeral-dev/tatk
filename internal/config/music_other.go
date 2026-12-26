//go:build !windows

package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// MusicDir resuelve la carpeta de Música del usuario.
func MusicDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("config: no se pudo resolver la carpeta de Música: %w", err)
	}
	return filepath.Join(home, "Music"), nil
}
