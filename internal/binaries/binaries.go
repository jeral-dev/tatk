// Package binaries centraliza la localización de binarios externos de Takt
// (yt-dlp y ffmpeg) con un orden estable y compatible con Windows.
package binaries

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	executableFunc = os.Executable
	lookPathFunc   = exec.LookPath
	localAppDataFn = func() string {
		if v, ok := os.LookupEnv("LocalAppData"); ok && strings.TrimSpace(v) != "" {
			return v
		}
		return os.Getenv("LOCALAPPDATA")
	}
)

// ResolveBinary busca name usando, en orden:
//  1. configuredPath (con variables de entorno expandidas) si existe como archivo.
//  2. %LocalAppData%\Takt\bin\<name>.exe
//  3. <dir del ejecutable>\bin\<name>.exe
//  4. exec.LookPath(name)
//
// Si todo falla devuelve un error que envuelve exec.ErrNotFound.
func ResolveBinary(name, configuredPath string) (string, error) {
	return resolveBinary(name, configuredPath)
}

// IsNotFound informa si err corresponde a un binario ausente o a una ruta
// configurada inválida, en lugar de un error de ejecución del proceso.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"executable file not found",
		"cannot find the file",
		"no such file",
		"no puede encontrar el archivo",
		"no se encuentra el archivo",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func resolveBinary(name, configuredPath string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("binaries: nombre de binario vacío")
	}
	configured := cleanConfiguredPath(configuredPath)
	if configured != "" && isRegularFile(configured) {
		return configured, nil
	}

	base := strings.TrimSuffix(name, filepath.Ext(name))
	if base == "" {
		base = name
	}
	if dir := strings.TrimSpace(localAppDataFn()); dir != "" {
		candidate := filepath.Join(dir, "Takt", "bin", base+".exe")
		if isRegularFile(candidate) {
			return candidate, nil
		}
	}
	if exe, err := executableFunc(); err == nil && strings.TrimSpace(exe) != "" {
		candidate := filepath.Join(filepath.Dir(exe), "bin", base+".exe")
		if isRegularFile(candidate) {
			return candidate, nil
		}
	}
	if path, err := lookPathFunc(name); err == nil && strings.TrimSpace(path) != "" {
		return path, nil
	}
	// Compatibilidad con extractores personalizados configurados por nombre de
	// comando (p. ej. "yt-dlp-custom") en lugar de ruta absoluta.
	if configured != "" && !strings.EqualFold(configured, name) && !looksLikePath(configured) {
		if path, err := lookPathFunc(configured); err == nil && strings.TrimSpace(path) != "" {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s no encontrado: %w", name, exec.ErrNotFound)
}

// cleanConfiguredPath limpia comillas/espacios y expande $VAR, ${VAR} y
// %VAR% (estilo Windows).
func cleanConfiguredPath(raw string) string {
	p := strings.TrimSpace(raw)
	p = strings.TrimSpace(strings.Trim(p, `"`))
	if p == "" {
		return ""
	}
	p = strings.TrimSpace(expandEnv(p))
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func expandEnv(s string) string {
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

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func looksLikePath(p string) bool {
	return strings.ContainsAny(p, `/\:`) || strings.HasPrefix(p, ".")
}
