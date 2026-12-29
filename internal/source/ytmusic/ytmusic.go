// Package ytmusic implementa source.Source para YouTube Music usando un
// extractor externo opcional (por defecto yt-dlp). El modo local offline sigue
// siendo el camino principal: si el extractor no existe o falla, todas las
// operaciones devuelven source.ErrUnavailable con un mensaje claro.
package ytmusic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeral-dev/takt/internal/binaries"
	"github.com/jeral-dev/takt/internal/source"
)

const (
	defaultSearchResults  = 10
	maxSearchResults      = 50
	defaultSearchTimeout  = 12 * time.Second
	defaultResolveTimeout = 20 * time.Second
	defaultHTTPTimeout    = 10 * time.Second
	defaultMaxArtworkSize = 4 << 20 // 4 MiB
	defaultMaxArtworkFile = 64
	maxStreamCacheTTL     = 5 * time.Minute
	alternatePlayerClient = "youtube:player_client=android,web_safari"
)

// Runner ejecuta el extractor externo y devuelve su salida combinada.
// Es inyectable para tests sin red ni binario real.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Options configura la fuente de YouTube Music.
type Options struct {
	Extractor        string
	FFmpegPath       string
	CacheTTLSec      int
	CacheDir         string
	HTTPClient       *http.Client
	Runner           Runner
	DownloadRunner   Runner
	FFmpegRunner     Runner
	Now              func() time.Time
	SearchTimeout    time.Duration
	ResolveTimeout   time.Duration
	MaxArtworkBytes  int64
	MaxArtworkFiles  int
	DefaultResultLen int
}

type searchCacheEntry struct {
	ExpiresAt time.Time
	Result    source.SearchResult
}

type streamCacheEntry struct {
	ExpiresAt time.Time
	Info      source.StreamInfo
}

// Source implementa source.Source para YouTube Music.
type Source struct {
	extractor              string
	ffmpegPath             string
	runner                 Runner
	downloadRunner         Runner
	ffmpegRunner           Runner
	runnerInjected         bool
	downloadRunnerInjected bool
	ffmpegRunnerInjected   bool
	ttl                    time.Duration
	cacheDir               string
	httpClient             *http.Client
	now                    func() time.Time
	searchTimeout          time.Duration
	resolveTimeout         time.Duration
	maxArtworkSize         int64
	maxArtworkFile         int
	defaultLimit           int

	mu          sync.Mutex
	searchCache map[string]searchCacheEntry
	streamCache map[string]streamCacheEntry

	artMu sync.Mutex
}

var _ source.Source = (*Source)(nil)

// DefaultCacheDir devuelve la carpeta temporal de caché de YouTube Music.
func DefaultCacheDir() string {
	return filepath.Join(os.TempDir(), "takt", "ytmusic-cache")
}

// New crea la fuente con valores por defecto seguros.
func New(opts Options) *Source {
	extractor := strings.TrimSpace(opts.Extractor)
	if extractor == "" {
		extractor = "yt-dlp"
	}
	ttlSec := opts.CacheTTLSec
	if ttlSec <= 0 {
		ttlSec = 900
	}
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir = DefaultCacheDir()
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	runnerInjected := opts.Runner != nil
	runner := opts.Runner
	if runner == nil {
		runner = runCommand
	}
	downloadRunnerInjected := opts.DownloadRunner != nil || runnerInjected
	downloadRunner := opts.DownloadRunner
	if downloadRunner == nil {
		downloadRunner = runner
	}
	ffmpegRunnerInjected := opts.FFmpegRunner != nil
	ffmpegRunner := opts.FFmpegRunner
	if ffmpegRunner == nil {
		ffmpegRunner = runCommand
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	searchTimeout := opts.SearchTimeout
	if searchTimeout <= 0 {
		searchTimeout = defaultSearchTimeout
	}
	resolveTimeout := opts.ResolveTimeout
	if resolveTimeout <= 0 {
		resolveTimeout = defaultResolveTimeout
	}
	maxArt := opts.MaxArtworkBytes
	if maxArt <= 0 {
		maxArt = defaultMaxArtworkSize
	}
	maxArtFiles := opts.MaxArtworkFiles
	if maxArtFiles <= 0 {
		maxArtFiles = defaultMaxArtworkFile
	}
	limit := opts.DefaultResultLen
	if limit <= 0 {
		limit = defaultSearchResults
	}
	if limit > maxSearchResults {
		limit = maxSearchResults
	}
	return &Source{
		extractor:              extractor,
		ffmpegPath:             strings.TrimSpace(opts.FFmpegPath),
		ttl:                    time.Duration(ttlSec) * time.Second,
		cacheDir:               cacheDir,
		httpClient:             client,
		runner:                 runner,
		downloadRunner:         downloadRunner,
		ffmpegRunner:           ffmpegRunner,
		runnerInjected:         runnerInjected,
		downloadRunnerInjected: downloadRunnerInjected,
		ffmpegRunnerInjected:   ffmpegRunnerInjected,
		now:                    nowFn,
		searchTimeout:          searchTimeout,
		resolveTimeout:         resolveTimeout,
		maxArtworkSize:         maxArt,
		maxArtworkFile:         maxArtFiles,
		defaultLimit:           limit,
		searchCache:            make(map[string]searchCacheEntry),
		streamCache:            make(map[string]streamCacheEntry),
	}
}

// extractorCommand resuelve el binario del extractor cuando no hay un Runner
// inyectado por tests. Si el extractor configurado es una ruta existente se usa
// tal cual.
func (s *Source) extractorCommand(injected bool) (string, error) {
	configured := strings.TrimSpace(s.extractor)
	if injected && !isExistingFile(configured) {
		return configured, nil
	}
	return binaries.ResolveBinary("yt-dlp", configured)
}

func (s *Source) ffmpegCommand() (string, error) {
	configured := strings.TrimSpace(s.ffmpegPath)
	if s.ffmpegRunnerInjected && configured == "" {
		return "ffmpeg", nil
	}
	return binaries.ResolveBinary("ffmpeg", configured)
}

func isExistingFile(path string) bool {
	path = strings.TrimSpace(strings.Trim(path, `"`))
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

func (s *Source) Kind() source.Kind { return source.KindYouTubeMusic }

func (s *Source) DisplayName() string { return "YouTube Music" }

func (s *Source) Capabilities() source.Capabilities {
	return source.Capabilities{
		Search:       true,
		Streaming:    true,
		Playlists:    false,
		Artwork:      true,
		OfflineCache: false,
	}
}

// Extractor devuelve el comando configurado para extraer streams.
func (s *Source) Extractor() string { return s.extractor }

// ClearCache vacía la caché en memoria y los archivos temporales.
func (s *Source) ClearCache() error {
	s.mu.Lock()
	s.searchCache = make(map[string]searchCacheEntry)
	s.streamCache = make(map[string]streamCacheEntry)
	s.mu.Unlock()

	s.artMu.Lock()
	defer s.artMu.Unlock()
	if err := os.RemoveAll(s.cacheDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ytmusic: no se pudo limpiar la caché %q: %w", s.cacheDir, err)
	}
	return nil
}

type extractorThumbnail struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type extractorEntry struct {
	ID          string                `json:"id"`
	Title       string                `json:"title"`
	Track       string                `json:"track"`
	Artist      string                `json:"artist"`
	Creator     string                `json:"creator"`
	Uploader    string                `json:"uploader"`
	Channel     string                `json:"channel"`
	Album       string                `json:"album"`
	Duration    float64               `json:"duration"`
	Thumbnail   string                `json:"thumbnail"`
	Thumbnails  []extractorThumbnail  `json:"thumbnails"`
	WebpageURL  string                `json:"webpage_url"`
	URL         string                `json:"url"`
	Entries     []extractorEntry      `json:"entries"`
	Requested   []extractorFormatInfo `json:"requested_downloads"`
	RequestedFm []extractorFormatInfo `json:"requested_formats"`
	Formats     []extractorFormatInfo `json:"formats"`
	HTTPHeaders map[string]string     `json:"http_headers"`
	FormatID    string                `json:"format_id"`
	FormatNote  string                `json:"format_note"`
	Protocol    string                `json:"protocol"`
	Ext         string                `json:"ext"`
	Acodec      string                `json:"acodec"`
	Abr         float64               `json:"abr"`
	Tbr         float64               `json:"tbr"`
}

type extractorFormatInfo struct {
	FormatID    string            `json:"format_id"`
	FormatNote  string            `json:"format_note"`
	Protocol    string            `json:"protocol"`
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	Acodec      string            `json:"acodec"`
	Abr         float64           `json:"abr"`
	Tbr         float64           `json:"tbr"`
	HTTPHeaders map[string]string `json:"http_headers"`
}

// Search consulta al extractor con caché TTL en memoria y en disco.
func (s *Source) Search(ctx context.Context, query source.SearchQuery) (source.SearchResult, error) {
	text := strings.TrimSpace(query.Text)
	artist := strings.TrimSpace(query.Artist)
	album := strings.TrimSpace(query.Album)
	limit := query.Limit
	if limit <= 0 {
		limit = s.defaultLimit
	}
	if limit > maxSearchResults {
		limit = maxSearchResults
	}
	parts := make([]string, 0, 3)
	for _, p := range []string{text, artist, album} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	searchText := strings.Join(parts, " ")
	if searchText == "" {
		return source.SearchResult{}, nil
	}

	key := cacheKey(searchText, limit)
	now := s.now()
	if res, ok := s.searchMemory(key, now); ok {
		return res, nil
	}
	if res, ok := s.searchDisk(key, now); ok {
		s.putSearchMemory(key, now.Add(s.ttl), res)
		return res, nil
	}

	ctx, cancel := context.WithTimeout(ctx, s.searchTimeout)
	defer cancel()
	args := []string{
		"--flat-playlist",
		"--dump-single-json",
		"--no-warnings",
		"--skip-download",
		"--playlist-end", strconv.Itoa(limit),
	}
	args = appendFFmpegLocationArgs(args, s.ffmpegLocation())
	args = append(args, "ytsearch"+strconv.Itoa(limit)+":"+searchText)
	extractorBin, err := s.extractorCommand(s.runnerInjected)
	if err != nil {
		return source.SearchResult{}, extractorError("búsqueda", s.extractor, err)
	}
	out, err := s.runner(ctx, extractorBin, args...)
	if err != nil {
		return source.SearchResult{}, extractorError("búsqueda", s.extractor, err)
	}
	entries, err := parseEntries(out)
	if err != nil {
		return source.SearchResult{}, fmt.Errorf("%w: salida inválida del extractor %q: %v", source.ErrUnavailable, s.extractor, err)
	}
	tracks := make([]source.TrackRef, 0, minInt(len(entries), limit))
	for _, e := range entries {
		if len(tracks) >= limit {
			break
		}
		ref := entryToTrack(e)
		if ref.ID == "" {
			continue
		}
		tracks = append(tracks, ref)
	}
	result := source.SearchResult{Tracks: tracks}
	exp := now.Add(s.ttl)
	s.putSearchMemory(key, exp, result)
	s.putSearchDisk(key, exp, result)
	return result, nil
}

func parseEntries(data []byte) ([]extractorEntry, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("salida vacía")
	}
	if trimmed[0] == '[' {
		var entries []extractorEntry
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, err
		}
		return entries, nil
	}
	var obj extractorEntry
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, err
	}
	if len(obj.Entries) > 0 {
		return obj.Entries, nil
	}
	if obj.ID != "" {
		return []extractorEntry{obj}, nil
	}
	return nil, nil
}

func entryToTrack(e extractorEntry) source.TrackRef {
	id := strings.TrimSpace(e.ID)
	if id == "" {
		return source.TrackRef{}
	}
	title := firstNonEmpty(e.Title, e.Track)
	if title == "" {
		title = id
	}
	artist := firstNonEmpty(e.Artist, e.Creator, e.Uploader, e.Channel)
	dur := time.Duration(0)
	if e.Duration > 0 {
		dur = time.Duration(e.Duration * float64(time.Second))
	}
	web := firstNonEmpty(e.WebpageURL, e.URL)
	if web == "" || !strings.HasPrefix(web, "http") {
		web = "https://music.youtube.com/watch?v=" + id
	}
	return source.TrackRef{
		Source:     source.KindYouTubeMusic,
		ID:         id,
		Title:      title,
		Artist:     artist,
		Album:      strings.TrimSpace(e.Album),
		Duration:   dur,
		ArtworkURL: pickThumbnail(e, id),
		WebURL:     web,
	}
}

func pickThumbnail(e extractorEntry, id string) string {
	if u := strings.TrimSpace(e.Thumbnail); u != "" {
		return u
	}
	bestURL := ""
	bestWidth := -1
	for _, th := range e.Thumbnails {
		u := strings.TrimSpace(th.URL)
		if u == "" {
			continue
		}
		if th.Width > bestWidth && th.Width <= 640 {
			bestWidth = th.Width
			bestURL = u
		}
	}
	if bestURL == "" {
		for _, th := range e.Thumbnails {
			if u := strings.TrimSpace(th.URL); u != "" {
				bestURL = u
			}
		}
	}
	if bestURL != "" {
		return bestURL
	}
	return "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
}

// Resolve obtiene un stream reproducible invocando al extractor configurado.
func (s *Source) Resolve(ctx context.Context, ref source.TrackRef) (source.StreamInfo, error) {
	id := strings.TrimSpace(ref.ID)
	if id == "" {
		return source.StreamInfo{}, fmt.Errorf("%w: pista remota sin id", source.ErrNotFound)
	}
	now := s.now()
	s.mu.Lock()
	if entry, ok := s.streamCache[id]; ok {
		if now.Before(entry.ExpiresAt) {
			info := cloneStreamInfo(entry.Info)
			s.mu.Unlock()
			return info, nil
		}
		delete(s.streamCache, id)
	}
	s.mu.Unlock()

	target := strings.TrimSpace(ref.WebURL)
	if target == "" || !strings.HasPrefix(target, "http") {
		if strings.HasPrefix(id, "http") {
			target = id
		} else {
			target = "https://music.youtube.com/watch?v=" + id
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.resolveTimeout)
	defer cancel()
	extractorBin, err := s.extractorCommand(s.runnerInjected)
	if err != nil {
		return source.StreamInfo{}, extractorError("resolución de stream", s.extractor, err)
	}
	ffmpegLocation := s.ffmpegLocation()
	out, err := s.runner(ctx, extractorBin, resolveArgs(target, false, ffmpegLocation)...)
	if err != nil && ctx.Err() == nil && isForbiddenExtractorError(err, out) {
		// Reintento con un player_client alternativo antes de caer a la
		// tubería extractor -> ffmpeg del reproductor.
		out, err = s.runner(ctx, extractorBin, resolveArgs(target, true, ffmpegLocation)...)
	}
	if err != nil {
		return source.StreamInfo{}, extractorError("resolución de stream", s.extractor, err)
	}
	var raw extractorEntry
	if err := json.Unmarshal(bytes.TrimSpace(out), &raw); err != nil {
		return source.StreamInfo{}, fmt.Errorf("%w: salida inválida del extractor %q: %v", source.ErrUnavailable, s.extractor, err)
	}
	selected, err := pickStream(raw, s.extractor)
	if err != nil {
		return source.StreamInfo{}, err
	}
	ttl := s.ttl
	if ttl <= 0 || ttl > maxStreamCacheTTL {
		ttl = maxStreamCacheTTL
	}
	kbps := 0
	if selected.bitrate > 0 {
		kbps = int(math.Round(selected.bitrate))
	}
	info := source.StreamInfo{
		URL:         selected.url,
		MIME:        selected.mime,
		Codec:       selected.codec,
		BitrateKbps: kbps,
		ExpiresAt:   now.Add(ttl),
		Headers:     mergeHeaders(raw.HTTPHeaders, selected.format.HTTPHeaders),
		FallbackURL: target,
		Extractor:   s.extractor,
		FFmpegPath:  s.ffmpegPath,
	}
	s.mu.Lock()
	s.streamCache[id] = streamCacheEntry{ExpiresAt: now.Add(ttl), Info: cloneStreamInfo(info)}
	s.mu.Unlock()
	return info, nil
}

func resolveArgs(target string, alternateClient bool, ffmpegLocation ...string) []string {
	args := []string{
		"--no-warnings",
		"--skip-download",
		"--dump-single-json",
		"--format", "bestaudio/best",
	}
	if alternateClient {
		args = append(args, "--extractor-args", alternatePlayerClient)
	}
	if len(ffmpegLocation) > 0 {
		args = appendFFmpegLocationArgs(args, ffmpegLocation[0])
	}
	return append(args, target)
}

func (s *Source) ffmpegLocation() string {
	path, err := s.ffmpegCommand()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(path)
}

func appendFFmpegLocationArgs(args []string, location string) []string {
	location = strings.TrimSpace(location)
	if location == "" {
		return args
	}
	return append(args, "--ffmpeg-location", location)
}

func isForbiddenExtractorError(err error, output []byte) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error() + "\n" + string(output))
	return strings.Contains(lower, "403") || strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "acceso denegado")
}

type directStreamCandidate struct {
	format   extractorFormatInfo
	url      string
	mime     string
	codec    string
	bitrate  float64
	priority int
}

func collectStreamCandidates(raw extractorEntry) []extractorFormatInfo {
	out := make([]extractorFormatInfo, 0, 1+len(raw.Requested)+len(raw.RequestedFm)+len(raw.Formats))
	top := extractorFormatInfo{
		FormatID:    raw.FormatID,
		FormatNote:  raw.FormatNote,
		Protocol:    raw.Protocol,
		URL:         strings.TrimSpace(raw.URL),
		Ext:         raw.Ext,
		Acodec:      raw.Acodec,
		Abr:         raw.Abr,
		Tbr:         raw.Tbr,
		HTTPHeaders: raw.HTTPHeaders,
	}
	if top.URL != "" {
		out = append(out, top)
	}
	for _, list := range [][]extractorFormatInfo{raw.Requested, raw.RequestedFm, raw.Formats} {
		for _, f := range list {
			if strings.TrimSpace(f.URL) != "" {
				out = append(out, f)
			}
		}
	}
	return out
}

const (
	streamPriorityDirect = iota
	streamPriorityDirectInferred
	streamPriorityFallback
	streamPriorityFallbackInferred
	streamPriorityHLS
)

func pickStream(raw extractorEntry, extractor string) (directStreamCandidate, error) {
	candidates := collectStreamCandidates(raw)
	if len(candidates) == 0 {
		return directStreamCandidate{}, fmt.Errorf("%w: el extractor %q no devolvió una URL de audio", source.ErrUnavailable, extractor)
	}

	var (
		best              *directStreamCandidate
		unsupported       []string
		seenUnsupported   = make(map[string]bool)
		skippedStoryboard int
	)
	addUnsupported := func(reason string) {
		if reason == "" || seenUnsupported[reason] {
			return
		}
		seenUnsupported[reason] = true
		unsupported = append(unsupported, reason)
	}

	for _, f := range candidates {
		rawURL := strings.TrimSpace(f.URL)
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Host == "" {
			addUnsupported(streamFormatLabel(f) + " (URL inválida)")
			continue
		}
		lowerPath := strings.ToLower(parsed.Path)
		if isStoryboardFormat(f, lowerPath) {
			skippedStoryboard++
			continue
		}
		if !strings.EqualFold(parsed.Scheme, "https") {
			addUnsupported(streamFormatLabel(f) + " (URL no HTTPS)")
			continue
		}
		// Un formato directo HTTPS con audio real (protocol == "https" y
		// acodec != "none") siempre pesa más que HLS/m3u8 o formatos inferidos.
		explicitDirect := strings.EqualFold(strings.TrimSpace(f.Protocol), "https") &&
			!strings.EqualFold(strings.TrimSpace(f.Acodec), "none")
		var priority int
		var mime, codec string
		if isHLSFormat(f, lowerPath) {
			priority = streamPriorityHLS
			mime = "application/vnd.apple.mpegurl"
			codec = "hls"
			if ac := strings.ToLower(strings.TrimSpace(f.Acodec)); ac != "" {
				codec += "/" + ac
			}
		} else if m, c, ok := classifyAudioFormat(f, lowerPath); ok {
			priority = streamPriorityDirect
			if !explicitDirect {
				priority = streamPriorityDirectInferred
			}
			mime, codec = m, c
		} else if m, c, ok := classifyFallbackFormat(f, lowerPath); ok {
			priority = streamPriorityFallback
			if !explicitDirect {
				priority = streamPriorityFallbackInferred
			}
			mime, codec = m, c
		} else {
			addUnsupported(streamFormatLabel(f))
			continue
		}
		score := f.Abr
		if score <= 0 {
			score = f.Tbr
		}
		cand := directStreamCandidate{
			format:   f,
			url:      rawURL,
			mime:     mime,
			codec:    codec,
			bitrate:  score,
			priority: priority,
		}
		if best == nil || cand.priority < best.priority || (cand.priority == best.priority && cand.bitrate > best.bitrate) {
			selected := cand
			best = &selected
		}
	}
	if best != nil {
		return *best, nil
	}

	details := append([]string(nil), unsupported...)
	if skippedStoryboard > 0 {
		details = append(details, fmt.Sprintf("%d storyboard/mhtml descartado(s)", skippedStoryboard))
	}
	if len(details) == 0 {
		return directStreamCandidate{}, fmt.Errorf("%w: el extractor %q no devolvió una URL de audio HTTPS reproducible", source.ErrUnsupported, extractor)
	}
	return directStreamCandidate{}, fmt.Errorf("%w: el extractor %q no ofreció ningún stream HTTPS reproducible (MP3/OGG/FLAC/WAV directos, M4A/AAC/WebM/Opus o HLS/m3u8); formatos recibidos: %s",
		source.ErrUnsupported, extractor, strings.Join(details, "; "))
}

// classifyFallbackFormat reconoce streams HTTPS que Takt puede convertir a
// WAV/PCM con ffmpeg (M4A/AAC y WebM/Opus). El contenedor/códec queda marcado
// explícitamente en MIME y Codec.
func classifyFallbackFormat(f extractorFormatInfo, lowerURLPath string) (string, string, bool) {
	ext := strings.ToLower(strings.TrimSpace(f.Ext))
	if ext == "" {
		ext = extFromURLPath(lowerURLPath)
	}
	acodec := strings.ToLower(strings.TrimSpace(f.Acodec))
	switch ext {
	case "m4a", "mp4", "m4b":
		if acodec == "" || strings.Contains(acodec, "aac") || strings.Contains(acodec, "mp4a") || strings.Contains(acodec, "alac") {
			return "audio/mp4", firstNonEmpty(acodec, "aac"), true
		}
	case "aac":
		if acodec == "" || strings.Contains(acodec, "aac") {
			return "audio/aac", firstNonEmpty(acodec, "aac"), true
		}
	case "webm", "weba":
		if acodec == "" || strings.Contains(acodec, "opus") || strings.Contains(acodec, "vorbis") {
			return "audio/webm", firstNonEmpty(acodec, "opus"), true
		}
	}
	switch {
	case strings.Contains(acodec, "aac") || strings.Contains(acodec, "mp4a") || strings.Contains(acodec, "alac"):
		return "audio/mp4", acodec, true
	case strings.Contains(acodec, "opus"):
		return "audio/webm", acodec, true
	}
	return "", "", false
}

func isStoryboardFormat(f extractorFormatInfo, lowerURLPath string) bool {
	ext := strings.ToLower(strings.TrimSpace(f.Ext))
	protocol := strings.ToLower(strings.TrimSpace(f.Protocol))
	note := strings.ToLower(strings.TrimSpace(f.FormatNote))
	id := strings.ToLower(strings.TrimSpace(f.FormatID))
	if ext == "mhtml" || strings.Contains(protocol, "mhtml") || strings.Contains(note, "storyboard") {
		return true
	}
	if strings.HasPrefix(id, "sb") {
		return true
	}
	return strings.HasSuffix(lowerURLPath, ".mhtml")
}

func isHLSFormat(f extractorFormatInfo, lowerURLPath string) bool {
	ext := strings.ToLower(strings.TrimSpace(f.Ext))
	protocol := strings.ToLower(strings.TrimSpace(f.Protocol))
	if ext == "m3u8" || strings.Contains(protocol, "m3u8") || strings.Contains(protocol, "hls") {
		return true
	}
	return strings.HasSuffix(lowerURLPath, ".m3u8")
}

func classifyAudioFormat(f extractorFormatInfo, lowerURLPath string) (string, string, bool) {
	ext := strings.ToLower(strings.TrimSpace(f.Ext))
	if ext == "" {
		ext = extFromURLPath(lowerURLPath)
	}
	acodec := strings.ToLower(strings.TrimSpace(f.Acodec))
	// beep/v2 no decodifica Opus/AAC/ALAC en streaming directo.
	if strings.Contains(acodec, "opus") || strings.Contains(acodec, "aac") ||
		strings.Contains(acodec, "mp4a") || strings.Contains(acodec, "alac") {
		return "", "", false
	}
	switch ext {
	case "mp3":
		if acodec == "" || strings.Contains(acodec, "mp3") {
			return "audio/mpeg", firstNonEmpty(acodec, "mp3"), true
		}
	case "ogg", "oga":
		if acodec == "" || strings.Contains(acodec, "vorbis") {
			return "audio/ogg", firstNonEmpty(acodec, "vorbis"), true
		}
	case "flac":
		if acodec == "" || strings.Contains(acodec, "flac") {
			return "audio/flac", firstNonEmpty(acodec, "flac"), true
		}
	case "wav", "wave":
		if acodec == "" || strings.HasPrefix(acodec, "pcm") || acodec == "wav" {
			return "audio/wav", firstNonEmpty(acodec, "pcm"), true
		}
	}
	// Si el extractor omite ext pero declara un códec compatible, se acepta.
	switch {
	case strings.Contains(acodec, "mp3"):
		return "audio/mpeg", acodec, true
	case strings.Contains(acodec, "vorbis") && (ext == "" || ext == "ogg" || ext == "oga"):
		return "audio/ogg", acodec, true
	case strings.Contains(acodec, "flac") && (ext == "" || ext == "flac"):
		return "audio/flac", acodec, true
	case strings.HasPrefix(acodec, "pcm_s16le") && (ext == "" || ext == "wav" || ext == "wave"):
		return "audio/wav", acodec, true
	}
	return "", "", false
}

func extFromURLPath(lowerURLPath string) string {
	base := lowerURLPath
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndex(base, "."); i >= 0 && i+1 < len(base) {
		return base[i+1:]
	}
	return ""
}

func streamFormatLabel(f extractorFormatInfo) string {
	parts := make([]string, 0, 3)
	if id := strings.TrimSpace(f.FormatID); id != "" {
		parts = append(parts, "id "+id)
	}
	if ext := strings.TrimSpace(f.Ext); ext != "" {
		parts = append(parts, "ext "+ext)
	}
	if acodec := strings.TrimSpace(f.Acodec); acodec != "" {
		parts = append(parts, "acodec "+acodec)
	}
	if len(parts) == 0 {
		return "formato desconocido"
	}
	return strings.Join(parts, " ")
}

func mergeHeaders(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		if strings.TrimSpace(k) != "" {
			out[k] = v
		}
	}
	for k, v := range override {
		if strings.TrimSpace(k) != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractorError(action, extractor string, err error) error {
	detail := strings.TrimSpace(err.Error())
	if binaries.IsNotFound(err) {
		return fmt.Errorf("%w: %s: extractor %q no encontrado o ruta inválida; instálalo o configura su ruta en Ajustes", source.ErrUnavailable, action, extractor)
	}
	if detail == "" {
		detail = "error desconocido"
	}
	return fmt.Errorf("%w: %s con extractor %q: falló la ejecución del proceso: %s", source.ErrUnavailable, action, extractor, detail)
}

func cloneHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStreamInfo(info source.StreamInfo) source.StreamInfo {
	info.Headers = cloneHeaders(info.Headers)
	return info
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func cacheKey(text string, limit int) string {
	sum := sha256.Sum256([]byte(text + "\x00" + strconv.Itoa(limit)))
	return hex.EncodeToString(sum[:])
}

func cloneResult(res source.SearchResult) source.SearchResult {
	out := res
	if res.Tracks != nil {
		out.Tracks = append([]source.TrackRef(nil), res.Tracks...)
	}
	return out
}

func (s *Source) searchMemory(key string, now time.Time) (source.SearchResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.searchCache[key]
	if !ok {
		return source.SearchResult{}, false
	}
	if !now.Before(entry.ExpiresAt) {
		delete(s.searchCache, key)
		return source.SearchResult{}, false
	}
	return cloneResult(entry.Result), true
}

func (s *Source) putSearchMemory(key string, expires time.Time, res source.SearchResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.searchCache[key] = searchCacheEntry{ExpiresAt: expires, Result: cloneResult(res)}
}

type diskSearchEntry struct {
	ExpiresAt time.Time           `json:"expires_at"`
	Result    source.SearchResult `json:"result"`
}

func (s *Source) searchDisk(key string, now time.Time) (source.SearchResult, bool) {
	path := filepath.Join(s.cacheDir, "search", key+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return source.SearchResult{}, false
	}
	var entry diskSearchEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return source.SearchResult{}, false
	}
	if !now.Before(entry.ExpiresAt) {
		_ = os.Remove(path)
		return source.SearchResult{}, false
	}
	return entry.Result, true
}

func (s *Source) putSearchDisk(key string, expires time.Time, res source.SearchResult) {
	dir := filepath.Join(s.cacheDir, "search")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	data, err := json.Marshal(diskSearchEntry{ExpiresAt: expires, Result: res})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "search-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return
	}
	if err := os.Rename(name, filepath.Join(dir, key+".json")); err != nil {
		_ = os.Remove(name)
	}
}

// ArtworkPath descarga la miniatura remota a la caché temporal (con límite de
// tamaño y número de archivos) y devuelve su ruta local. La UI puede pasarla a
// artwork.Renderer y caer al placeholder si falla. Si la miniatura de ytimg es
// WebP o no se decodifica, reintenta los JPEG equivalentes de ytimg.
func (s *Source) ArtworkPath(ctx context.Context, ref source.TrackRef) (string, error) {
	rawURL := strings.TrimSpace(ref.ArtworkURL)
	if rawURL == "" {
		return "", fmt.Errorf("%w: %s sin miniatura remota", source.ErrNotFound, ref.Key())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := cacheKey(rawURL, 0)
	dir := filepath.Join(s.cacheDir, "thumbs")
	path := filepath.Join(dir, key+".img")

	s.artMu.Lock()
	defer s.artMu.Unlock()
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		return path, nil
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if _, has := ctx.Deadline(); !has {
		reqCtx, cancel = context.WithTimeout(ctx, defaultHTTPTimeout)
		defer cancel()
	}

	candidates, strict := artworkCandidates(rawURL)
	var data []byte
	var lastErr error
	for i, candidate := range candidates {
		if i > 0 && reqCtx.Err() != nil {
			return "", fmt.Errorf("%w: descarga de miniatura cancelada: %w", source.ErrUnavailable, reqCtx.Err())
		}
		blob, err := s.downloadArtwork(reqCtx, candidate, strict)
		if err == nil {
			data = blob
			break
		}
		lastErr = err
		if reqCtx.Err() != nil {
			return "", fmt.Errorf("%w: descarga de miniatura cancelada: %w", source.ErrUnavailable, reqCtx.Err())
		}
	}
	if data == nil {
		if lastErr != nil {
			return "", lastErr
		}
		return "", fmt.Errorf("%w: no se pudo descargar la miniatura", source.ErrUnavailable)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("%w: no se pudo crear la caché de miniaturas: %v", source.ErrUnavailable, err)
	}
	tmp, err := os.CreateTemp(dir, "thumb-*.tmp")
	if err != nil {
		return "", fmt.Errorf("%w: no se pudo crear el temporal de miniatura: %v", source.ErrUnavailable, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("%w: no se pudo guardar la miniatura: %v", source.ErrUnavailable, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("%w: no se pudo cerrar la miniatura: %v", source.ErrUnavailable, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("%w: no se pudo guardar la miniatura: %v", source.ErrUnavailable, err)
	}
	s.pruneThumbsLocked(dir, path)
	return path, nil
}

// artworkCandidates devuelve las URLs a intentar en orden. Para miniaturas de
// ytimg se añade respaldo JPEG (maxresdefault y hqdefault) y se exige que la
// respuesta sea JPEG/PNG decodificable. Las URLs vi_webp van directas al
// respaldo porque Takt no decodifica WebP.
func artworkCandidates(rawURL string) ([]string, bool) {
	id, kind := ytimgVideoID(rawURL)
	if id == "" {
		return []string{rawURL}, false
	}
	maxres := "https://i.ytimg.com/vi/" + id + "/maxresdefault.jpg"
	hq := "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
	urls := []string{maxres, hq}
	if kind != "webp" {
		urls = append([]string{rawURL}, urls...)
	}
	seen := make(map[string]bool, len(urls))
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out, true
}

func ytimgVideoID(rawURL string) (string, string) {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(u.Hostname(), "i.ytimg.com") {
		return "", ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 {
		return "", ""
	}
	kind := ""
	switch strings.ToLower(parts[0]) {
	case "vi_webp":
		kind = "webp"
	case "vi":
		kind = "jpg"
	default:
		return "", ""
	}
	id := strings.TrimSpace(parts[1])
	if id == "" {
		return "", ""
	}
	return id, kind
}

func (s *Source) downloadArtwork(ctx context.Context, rawURL string, strict bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: miniatura inválida %q: %v", source.ErrUnavailable, rawURL, err)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: no se pudo descargar la miniatura: %v", source.ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: la miniatura respondió HTTP %d", source.ErrUnavailable, resp.StatusCode)
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if idx := strings.Index(ct, ";"); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	if strict {
		if ct != "image/jpeg" && ct != "image/jpg" && ct != "image/png" {
			return nil, fmt.Errorf("%w: miniatura remota con Content-Type no JPEG/PNG (%s)", source.ErrUnavailable, ct)
		}
	} else if ct == "image/webp" {
		return nil, fmt.Errorf("%w: miniatura WebP no soportada por Takt", source.ErrUnavailable)
	} else if ct != "" && !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(ct, "application/octet-stream") {
		return nil, fmt.Errorf("%w: contenido remoto no es una imagen (%s)", source.ErrUnavailable, ct)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, s.maxArtworkSize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: error leyendo la miniatura: %v", source.ErrUnavailable, err)
	}
	if int64(len(data)) > s.maxArtworkSize {
		return nil, fmt.Errorf("%w: la miniatura supera el límite de %d bytes", source.ErrUnavailable, s.maxArtworkSize)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: la miniatura remota está vacía", source.ErrUnavailable)
	}
	if strict {
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return nil, fmt.Errorf("%w: miniatura remota no decodificable: %v", source.ErrUnavailable, err)
		}
	}
	return data, nil
}

func (s *Source) pruneThumbsLocked(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileInfo struct {
		name string
		mod  time.Time
	}
	files := make([]fileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, fileInfo{name: e.Name(), mod: info.ModTime()})
		}
	}
	if len(files) <= s.maxArtworkFile {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].name < files[j].name
		}
		return files[i].mod.Before(files[j].mod)
	})
	excess := len(files) - s.maxArtworkFile
	for i := 0; i < len(files) && excess > 0; i++ {
		p := filepath.Join(dir, files[i].name)
		if p == keep {
			continue
		}
		_ = os.Remove(p)
		excess--
	}
}
