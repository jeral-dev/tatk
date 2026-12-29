// Package source define el contrato base y desacoplado para fuentes de música.
//
// El modo local 100 % offline (MP3/OGG/FLAC) sigue siendo el camino principal.
// Este paquete no implementa todavía ningún proveedor remoto: deja preparadas
// las interfaces y structs para una futura integración con YouTube Music sin
// acoplar internal/audio ni añadir dependencias externas o CGO.
package source

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound indica que una pista o recurso no existe en la fuente.
	ErrNotFound = errors.New("source: pista no encontrada")
	// ErrUnavailable indica que la fuente no está disponible temporalmente.
	ErrUnavailable = errors.New("source: fuente no disponible")
	// ErrUnsupported indica que la fuente no soporta la operación solicitada.
	ErrUnsupported = errors.New("source: operación no soportada")
)

// Kind identifica el tipo de fuente.
type Kind string

const (
	KindLocal        Kind = "local"
	KindYouTubeMusic Kind = "youtube_music"
)

// Capabilities declara las operaciones que una fuente puede ofrecer.
type Capabilities struct {
	Search       bool
	Streaming    bool
	Playlists    bool
	Artwork      bool
	OfflineCache bool
}

// TrackRef identifica una pista dentro de una fuente sin depender del
// reproductor local ni de una URL de streaming resuelta.
type TrackRef struct {
	Source     Kind          `json:"source"`
	ID         string        `json:"id"`
	Title      string        `json:"title,omitempty"`
	Artist     string        `json:"artist,omitempty"`
	Album      string        `json:"album,omitempty"`
	Duration   time.Duration `json:"duration,omitempty"`
	ArtworkURL string        `json:"artwork_url,omitempty"`
	WebURL     string        `json:"web_url,omitempty"`
	Explicit   bool          `json:"explicit,omitempty"`
}

// Key devuelve una clave estable para cachear o deduplicar referencias.
func (r TrackRef) Key() string {
	return string(r.Source) + ":" + r.ID
}

// SearchQuery agrupa los filtros básicos de búsqueda remota.
type SearchQuery struct {
	Text   string
	Artist string
	Album  string
	Limit  int
}

// SearchResult es una página de resultados de una fuente.
type SearchResult struct {
	Tracks        []TrackRef
	NextPageToken string
}

// StreamInfo describe un flujo reproducible resuelto por la fuente. La
// integración futura podrá convertirlo en un stream para el reproductor sin
// cambiar el contrato de Source.
type StreamInfo struct {
	URL         string
	MIME        string
	Codec       string
	BitrateKbps int
	ExpiresAt   time.Time
	Headers     map[string]string
	// FallbackURL y Extractor permiten al reproductor recuperar el audio
	// mediante una tubería extractor -> ffmpeg si la URL directa responde 403.
	// FFmpegPath conserva la ruta configurada por el usuario para resolver
	// ffmpeg también al reproducir streams que requieren conversión.
	FallbackURL string
	Extractor   string
	FFmpegPath  string
}

// Source es el contrato mínimo de cualquier proveedor de música.
type Source interface {
	Kind() Kind
	DisplayName() string
	Capabilities() Capabilities
	Search(ctx context.Context, query SearchQuery) (SearchResult, error)
	Resolve(ctx context.Context, ref TrackRef) (StreamInfo, error)
}

// PlaylistRef identifica una lista o colección dentro de una fuente.
type PlaylistRef struct {
	Source     Kind   `json:"source"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	Author     string `json:"author,omitempty"`
	TrackCount int    `json:"track_count,omitempty"`
}

// PlaylistProvider es una capacidad opcional para fuentes con listas.
type PlaylistProvider interface {
	Playlists(ctx context.Context) ([]PlaylistRef, error)
	PlaylistTracks(ctx context.Context, ref PlaylistRef) ([]TrackRef, error)
}
