package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeral-dev/takt/internal/config"
)

// AlbumUnknown es el álbum asignado a los archivos sueltos en la raíz.
const AlbumUnknown = "Sin álbum"

type Format string

const (
	FormatMP3  Format = "mp3"
	FormatOGG  Format = "ogg"
	FormatFLAC Format = "flac"
)

// Artwork resuelve la carátula: bytes si viene embebida en el tag, o ruta si
// se encontró cover.jpg/cover.png junto al archivo.
type Artwork struct {
	Path string
	Data []byte
	MIME string
}

// Track representa una pista indexada de la biblioteca.
type Track struct {
	ID          string
	Path        string
	Title       string
	Artist      string
	Album       string
	Format      Format
	Duration    time.Duration
	Size        int64
	TrackNumber int
	Artwork     Artwork
}

func (t Track) HasArtwork() bool {
	return len(t.Artwork.Data) > 0 || t.Artwork.Path != ""
}

// LibraryScanner recorre la biblioteca y devuelve las pistas encontradas.
type LibraryScanner interface {
	Scan(ctx context.Context) ([]Track, error)
}

var (
	ErrTrackNotFound     = errors.New("library: pista no encontrada")
	ErrUnsupportedFormat = errors.New("library: formato no soportado (solo .mp3, .ogg y .flac)")
)

// Scanner implementa LibraryScanner sobre un directorio raíz y raíces
// adicionales (por ejemplo <Música>/Downloads). Cada raíz se escanea de forma
// independiente: sus archivos sueltos son «Sin álbum» y sus subcarpetas álbumes.
type Scanner struct {
	Root       string
	ExtraRoots []string
}

func NewScanner(root string) *Scanner {
	return &Scanner{Root: root}
}

// NewScannerWithExtraRoots crea un escáner que añade raíces adicionales a la
// principal. Las raíces inexistentes o que solapan con otra raíz se ignoran
// para no duplicar pistas.
func NewScannerWithExtraRoots(root string, extraRoots ...string) *Scanner {
	s := &Scanner{Root: root}
	for _, extra := range extraRoots {
		extra = strings.TrimSpace(extra)
		if extra != "" {
			s.ExtraRoots = append(s.ExtraRoots, extra)
		}
	}
	return s
}

// Scan recorre Root (y ExtraRoots): archivos en la raíz -> AlbumUnknown;
// cada subcarpeta -> un álbum.
func (s *Scanner) Scan(ctx context.Context) ([]Track, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	root := s.Root
	if root == "" {
		dir, err := config.LibraryDir()
		if err != nil {
			return nil, err
		}
		root = dir
	}
	roots := resolveScanRoots(root, s.ExtraRoots)

	tracks := make([]Track, 0)
	seenIDs := make(map[string]bool)
	for _, scanRoot := range roots {
		rootTracks, err := scanDirectory(ctx, scanRoot)
		if err != nil {
			return nil, err
		}
		for i := range rootTracks {
			prefix := filepath.Base(scanRoot)
			rootTracks[i].ID = uniqueTrackID(rootTracks[i].ID, prefix, seenIDs)
		}
		tracks = append(tracks, rootTracks...)
	}

	sort.SliceStable(tracks, func(i, j int) bool {
		a, b := tracks[i], tracks[j]
		if a.Album != b.Album {
			return a.Album < b.Album
		}
		if a.TrackNumber != b.TrackNumber {
			if a.TrackNumber == 0 {
				return false
			}
			if b.TrackNumber == 0 {
				return true
			}
			return a.TrackNumber < b.TrackNumber
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.Path < b.Path
	})
	return tracks, nil
}

func resolveScanRoots(primary string, extras []string) []string {
	roots := []string{primary}
	primaryAbs := cleanComparePath(primary)
	for _, extra := range extras {
		extra = strings.TrimSpace(extra)
		if extra == "" {
			continue
		}
		info, err := os.Stat(extra)
		if err != nil || !info.IsDir() {
			continue
		}
		extraAbs := cleanComparePath(extra)
		if pathsOverlap(primaryAbs, extraAbs) {
			continue
		}
		overlaps := false
		for _, existing := range roots[1:] {
			if pathsOverlap(cleanComparePath(existing), extraAbs) {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}
		roots = append(roots, extra)
	}
	return roots
}

func cleanComparePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

func pathsOverlap(a, b string) bool {
	return pathWithin(a, b) || pathWithin(b, a)
}

func pathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func uniqueTrackID(id, prefix string, seen map[string]bool) string {
	if !seen[id] {
		seen[id] = true
		return id
	}
	base := strings.TrimSpace(filepath.ToSlash(prefix))
	if base == "" {
		base = "extra"
	}
	candidate := base + "/" + id
	for n := 2; seen[candidate]; n++ {
		candidate = fmt.Sprintf("%s-%d/%s", base, n, id)
	}
	seen[candidate] = true
	return candidate
}

func scanDirectory(ctx context.Context, root string) ([]Track, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("library: no se pudo abrir la biblioteca %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("library: %q no es un directorio", root)
	}

	tracks := make([]Track, 0)
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		format, ok := formatFor(path)
		if !ok {
			return nil
		}
		track, err := inspectTrack(ctx, root, path, format)
		if err != nil {
			return err
		}
		tracks = append(tracks, track)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tracks, nil
}

func formatFor(path string) (Format, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return FormatMP3, true
	case ".ogg":
		return FormatOGG, true
	case ".flac":
		return FormatFLAC, true
	default:
		return "", false
	}
}
