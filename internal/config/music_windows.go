//go:build windows

package config

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// MusicDir resuelve la carpeta de Música del usuario en Windows.
func MusicDir() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Music, 0)
	if err == nil && dir != "" {
		return dir, nil
	}
	home, herr := os.UserHomeDir()
	if herr != nil {
		return "", fmt.Errorf("config: no se pudo resolver la carpeta de Música: %w", err)
	}
	return filepath.Join(home, "Music"), nil
}
