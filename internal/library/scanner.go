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
	Lyrics      string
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

// Scanner implementa LibraryScanner sobre un directorio raíz.
type Scanner struct {
	Root string
}

func NewScanner(root string) *Scanner {
	return &Scanner{Root: root}
}

// Scan recorre Root: archivos en la raíz -> AlbumUnknown; cada subcarpeta -> un álbum.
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
