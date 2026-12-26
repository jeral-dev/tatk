package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dhowden/tag"
)

type metadata struct {
	title       string
	artist      string
	lyrics      string
	trackNumber int
	artwork     Artwork
}

func inspectTrack(ctx context.Context, root, path string, format Format) (Track, error) {
	if err := ctx.Err(); err != nil {
		return Track{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Track{}, fmt.Errorf("library: no se pudo leer %q: %w", path, err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return Track{}, fmt.Errorf("library: ruta %q fuera de la biblioteca: %w", path, err)
	}

	meta, duration, err := readFileMetadata(path, format, info.Size())
	if err != nil {
		return Track{}, err
	}

	album := AlbumUnknown
	if dir := filepath.Dir(rel); dir != "." && dir != string(filepath.Separator) {
		album = filepath.Base(dir)
	}
	title := meta.title
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if meta.artwork.Path == "" && len(meta.artwork.Data) == 0 {
		meta.artwork = resolveFolderCover(path)
	}

	return Track{
		ID:          filepath.ToSlash(rel),
		Path:        path,
		Title:       title,
		Artist:      meta.artist,
		Album:       album,
		Format:      format,
		Duration:    duration,
		Size:        info.Size(),
		TrackNumber: meta.trackNumber,
		Lyrics:      meta.lyrics,
		Artwork:     meta.artwork,
	}, nil
}

func readFileMetadata(path string, format Format, size int64) (metadata, time.Duration, error) {
	f, err := os.Open(path)
	if err != nil {
		return metadata{}, 0, fmt.Errorf("library: no se pudo abrir %q: %w", path, err)
	}
	defer f.Close()

	var meta metadata
	if m, err := tag.ReadFrom(f); err == nil && m != nil {
		meta.title = strings.TrimSpace(m.Title())
		meta.artist = strings.TrimSpace(m.Artist())
		meta.lyrics = strings.TrimSpace(m.Lyrics())
		if n, _ := m.Track(); n > 0 {
			meta.trackNumber = n
		}
		if pic := m.Picture(); pic != nil && len(pic.Data) > 0 {
			meta.artwork = Artwork{
				Data: pic.Data,
				MIME: pic.MIMEType,
			}
		}
	}

	var duration time.Duration
	switch format {
	case FormatMP3:
		duration = mp3Duration(f, size)
	case FormatOGG:
		duration = oggDuration(f, size)
	case FormatFLAC:
		duration = flacDuration(f, size)
	}
	return meta, duration, nil
}

var folderCoverNames = []struct {
	name string
	mime string
}{
	{"cover.jpg", "image/jpeg"},
	{"cover.jpeg", "image/jpeg"},
	{"cover.png", "image/png"},
}

// ResolveFolderCover busca cover.jpg, cover.jpeg o cover.png en la carpeta de
// la pista sin distinguir mayúsculas/minúsculas; devuelve la ruta real y MIME.
func ResolveFolderCover(trackPath string) Artwork {
	if strings.TrimSpace(trackPath) == "" {
		return Artwork{}
	}
	dir := filepath.Dir(trackPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Artwork{}
	}
	bestRank := len(folderCoverNames)
	best := Artwork{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		for rank, cover := range folderCoverNames {
			if lower == cover.name && rank < bestRank {
				bestRank = rank
				best = Artwork{Path: filepath.Join(dir, entry.Name()), MIME: cover.mime}
				break
			}
		}
	}
	return best
}

// CoverPath devuelve la ruta de la portada de carpeta de trackPath, o "".
func CoverPath(trackPath string) string {
	return ResolveFolderCover(trackPath).Path
}

func resolveFolderCover(trackPath string) Artwork {
	return ResolveFolderCover(trackPath)
}
