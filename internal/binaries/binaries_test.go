package binaries

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake-bin"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func stubResolveEnv(t *testing.T, exePath, localAppData string, lookPath func(string) (string, error)) {
	t.Helper()
	oldExe, oldLook, oldLocal := executableFunc, lookPathFunc, localAppDataFn
	executableFunc = func() (string, error) { return exePath, nil }
	localAppDataFn = func() string { return localAppData }
	lookPathFunc = lookPath
	t.Cleanup(func() {
		executableFunc, lookPathFunc, localAppDataFn = oldExe, oldLook, oldLocal
	})
}

func TestResolveBinaryOrderConfiguredLocalExePath(t *testing.T) {
	root := t.TempDir()
	exeDir := filepath.Join(root, "app")
	localDir := filepath.Join(root, "local")
	exeBin := writeTestFile(t, filepath.Join(exeDir, "bin", "ffmpeg.exe"))
	localBin := writeTestFile(t, filepath.Join(localDir, "Takt", "bin", "ffmpeg.exe"))
	configured := writeTestFile(t, filepath.Join(root, "custom", "ffmpeg.exe"))
	pathBin := writeTestFile(t, filepath.Join(root, "path", "ffmpeg.exe"))

	cases := []struct {
		name       string
		configured string
		local      string
		exeBin     bool
		pathHit    bool
		want       string
		lookCalls  int
	}{
		{name: "configurado gana", configured: configured, local: localDir, exeBin: true, pathHit: true, want: configured},
		{name: "localappdata antes que exe y path", configured: filepath.Join(root, "dir-configurado"), local: localDir, exeBin: true, pathHit: true, want: localBin},
		{name: "exe/bin antes que path", local: filepath.Join(root, "local-vacio"), exeBin: true, pathHit: true, want: exeBin},
		{name: "path al final", local: filepath.Join(root, "local-vacio"), pathHit: true, want: pathBin},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exePath := filepath.Join(exeDir, "takt.exe")
			exeCandidate := filepath.Join(exeDir, "bin", "ffmpeg.exe")
			if !tc.exeBin {
				_ = os.Remove(exeCandidate)
			} else {
				_ = os.Remove(exeCandidate)
				writeTestFile(t, exeCandidate)
			}
			lookCalls := 0
			stubResolveEnv(t, exePath, tc.local, func(file string) (string, error) {
				lookCalls++
				if file != "ffmpeg" {
					t.Errorf("LookPath inesperado: %q", file)
				}
				if tc.pathHit {
					return pathBin, nil
				}
				return "", exec.ErrNotFound
			})
			got, err := ResolveBinary("ffmpeg", tc.configured)
			if err != nil {
				t.Fatalf("ResolveBinary error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolveBinary = %q, quiero %q", got, tc.want)
			}
			if tc.want != pathBin && lookCalls != 0 {
				t.Fatalf("no debe consultar LookPath si ya se encontró antes: calls=%d", lookCalls)
			}
			if tc.want == pathBin && lookCalls != 1 {
				t.Fatalf("LookPath calls = %d, quiero 1", lookCalls)
			}
		})
	}
}

func TestResolveBinaryExpandsEnvironmentInConfiguredPath(t *testing.T) {
	root := t.TempDir()
	custom := writeTestFile(t, filepath.Join(root, "tools", "ffmpeg.exe"))
	t.Setenv("TAKT_BINARIES_TEST_DIR", root)
	stubResolveEnv(t, filepath.Join(root, "takt.exe"), filepath.Join(root, "local"), func(string) (string, error) {
		return "", exec.ErrNotFound
	})
	configured := "%TAKT_BINARIES_TEST_DIR%" + string(filepath.Separator) + filepath.Join("tools", "ffmpeg.exe")
	got, err := ResolveBinary("ffmpeg", configured)
	if err != nil {
		t.Fatalf("ResolveBinary con %%VAR%% error = %v", err)
	}
	if got != custom {
		t.Fatalf("ResolveBinary %%VAR%% = %q, quiero %q", got, custom)
	}
	got, err = ResolveBinary("ffmpeg", "$TAKT_BINARIES_TEST_DIR/"+filepath.Join("tools", "ffmpeg.exe"))
	if err != nil {
		t.Fatalf("ResolveBinary con $VAR error = %v", err)
	}
	if got != custom {
		t.Fatalf("ResolveBinary $VAR = %q, quiero %q", got, custom)
	}
}

func TestResolveBinaryNotFoundAndEmptyName(t *testing.T) {
	root := t.TempDir()
	stubResolveEnv(t, filepath.Join(root, "takt.exe"), filepath.Join(root, "local"), func(string) (string, error) {
		return "", exec.ErrNotFound
	})
	if _, err := ResolveBinary("", ""); err == nil {
		t.Fatal("nombre vacío debe devolver error")
	}
	_, err := ResolveBinary("ffmpeg", filepath.Join(root, "no-existe", "ffmpeg.exe"))
	if err == nil {
		t.Fatal("binario ausente debe devolver error")
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("error debe envolver exec.ErrNotFound: %v", err)
	}
	if !strings.Contains(err.Error(), "ffmpeg") || !strings.Contains(err.Error(), "no encontrado") {
		t.Fatalf("error poco claro: %v", err)
	}
}

func TestResolveBinaryConfiguredCommandFallback(t *testing.T) {
	root := t.TempDir()
	customPath := writeTestFile(t, filepath.Join(root, "bin", "yt-dlp-custom.exe"))
	stubResolveEnv(t, filepath.Join(root, "takt.exe"), filepath.Join(root, "local"), func(file string) (string, error) {
		if file == "yt-dlp-custom" {
			return customPath, nil
		}
		return "", exec.ErrNotFound
	})
	got, err := ResolveBinary("yt-dlp", "yt-dlp-custom")
	if err != nil {
		t.Fatalf("comando configurado en PATH error = %v", err)
	}
	if got != customPath {
		t.Fatalf("comando configurado = %q, quiero %q", got, customPath)
	}
}

func TestIsNotFoundDistinguishesMissingBinaryFromExecutionError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "exec.ErrNotFound", err: fmt.Errorf("start: %w", exec.ErrNotFound), want: true},
		{name: "os.ErrNotExist", err: fmt.Errorf("start: %w", os.ErrNotExist), want: true},
		{name: "executable file not found", err: errors.New("exec: \"ffmpeg\": executable file not found in $PATH"), want: true},
		{name: "cannot find the file", err: errors.New("Cannot find the file specified"), want: true},
		{name: "exit status", err: errors.New("exit status 1"), want: false},
		{name: "execution error", err: errors.New("fork/exec: access denied"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNotFound(tc.err); got != tc.want {
				t.Fatalf("IsNotFound(%v) = %v, quiero %v", tc.err, got, tc.want)
			}
		})
	}
}
