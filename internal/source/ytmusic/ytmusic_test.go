package ytmusic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeral-dev/takt/internal/source"
)

type runnerCall struct {
	name string
	args []string
}

func mockRunner(calls *[]runnerCall, out string, err error) Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, runnerCall{name: name, args: append([]string(nil), args...)})
		return []byte(out), err
	}
}

func TestSearchParsesResultsAndCachesMemoryAndDisk(t *testing.T) {
	calls := 0
	out := `{"entries":[
		{"id":"abc123","title":"Canción Uno","uploader":"Artista A","duration":200,
		 "thumbnails":[{"url":"https://img/120.jpg","width":120},{"url":"https://img/640.jpg","width":640}],
		 "webpage_url":"https://music.youtube.com/watch?v=abc123","album":"Álbum X"},
		{"id":"def456","title":"Canción Dos","channel":"Canal B","duration":95.5}
	]}`
	now := time.Unix(1_700_000_000, 0)
	dir := t.TempDir()
	src := New(Options{
		Extractor:   "yt-dlp-test",
		CacheTTLSec: 60,
		CacheDir:    dir,
		Now:         func() time.Time { return now },
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			if name != "yt-dlp-test" {
				t.Fatalf("extractor = %q", name)
			}
			joined := strings.Join(args, " ")
			for _, want := range []string{"--flat-playlist", "--dump-single-json", "ytsearch5:hola mundo"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("args sin %q: %v", want, args)
				}
			}
			return []byte(out), nil
		},
	})
	res, err := src.Search(context.Background(), source.SearchQuery{Text: "hola mundo", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks) != 2 || calls != 1 {
		t.Fatalf("resultados=%d llamadas=%d", len(res.Tracks), calls)
	}
	tr := res.Tracks[0]
	if tr.Source != source.KindYouTubeMusic || tr.ID != "abc123" || tr.Key() != "youtube_music:abc123" {
		t.Fatalf("TrackRef inesperado: %+v", tr)
	}
	if tr.Title != "Canción Uno" || tr.Artist != "Artista A" || tr.Album != "Álbum X" {
		t.Fatalf("metadatos inesperados: %+v", tr)
	}
	if tr.Duration != 200*time.Second || tr.ArtworkURL != "https://img/640.jpg" {
		t.Fatalf("duración/portada inesperadas: %+v", tr)
	}
	if tr.WebURL != "https://music.youtube.com/watch?v=abc123" {
		t.Fatalf("webURL = %q", tr.WebURL)
	}
	if res.Tracks[1].Artist != "Canal B" || res.Tracks[1].ArtworkURL != "https://i.ytimg.com/vi/def456/hqdefault.jpg" {
		t.Fatalf("fallback de segundo tema inesperado: %+v", res.Tracks[1])
	}

	// Segunda llamada: caché en memoria.
	if _, err := src.Search(context.Background(), source.SearchQuery{Text: "hola mundo", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("la caché en memoria no evitó el extractor: %d llamadas", calls)
	}

	// Nueva instancia con la misma carpeta: caché en disco.
	src2 := New(Options{
		Extractor:   "yt-dlp-test",
		CacheTTLSec: 60,
		CacheDir:    dir,
		Now:         func() time.Time { return now.Add(10 * time.Second) },
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			return []byte(out), nil
		},
	})
	if _, err := src2.Search(context.Background(), source.SearchQuery{Text: "hola mundo", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("la caché en disco no evitó el extractor: %d llamadas", calls)
	}

	// Pasado el TTL se vuelve a consultar.
	now = now.Add(61 * time.Second)
	if _, err := src.Search(context.Background(), source.SearchQuery{Text: "hola mundo", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("la caché expirada no se renovó: %d llamadas", calls)
	}

	// Consulta vacía no invoca al extractor.
	if _, err := src.Search(context.Background(), source.SearchQuery{}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("consulta vacía invocó al extractor: %d llamadas", calls)
	}
}

func TestSearchEmptyQueryAndNoEntries(t *testing.T) {
	calls := 0
	src := New(Options{
		CacheDir: t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			return []byte(`{"entries":[]}`), nil
		},
	})
	res, err := src.Search(context.Background(), source.SearchQuery{Text: "nada"})
	if err != nil || len(res.Tracks) != 0 || calls != 1 {
		t.Fatalf("búsqueda sin resultados: res=%+v err=%v calls=%d", res, err, calls)
	}
}

func TestResolveParsesStreamAndCaches(t *testing.T) {
	calls := 0
	now := time.Unix(1_700_000_000, 0)
	src := New(Options{
		CacheDir:    t.TempDir(),
		CacheTTLSec: 900,
		Now:         func() time.Time { return now },
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "--format bestaudio/best") {
				t.Fatalf("args sin formato de audio: %v", args)
			}
			return []byte(`{"url":"https://stream.example/audio.mp3","ext":"mp3","acodec":"mp3","abr":128.4,"http_headers":{"User-Agent":"TaktTest"}}`), nil
		},
	})
	ref := source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid1"}
	info, err := src.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if info.URL != "https://stream.example/audio.mp3" || info.MIME != "audio/mpeg" ||
		info.Codec != "mp3" || info.BitrateKbps != 128 || info.Headers["User-Agent"] != "TaktTest" {
		t.Fatalf("StreamInfo inesperado: %+v", info)
	}
	if !info.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("ExpiresAt = %v", info.ExpiresAt)
	}
	if _, err := src.Resolve(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("la caché de stream no evitó el extractor: %d llamadas", calls)
	}
	// La caché de streams es corta (máximo 5 minutos).
	now = now.Add(5*time.Minute + time.Second)
	if _, err := src.Resolve(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("la caché corta de stream no expiró: %d llamadas", calls)
	}
}

func TestResolveRetriesWithAlternatePlayerClientOn403AndSetsFallback(t *testing.T) {
	calls := []runnerCall{}
	src := New(Options{
		Extractor: "yt-dlp-custom",
		CacheDir:  t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, runnerCall{name: name, args: append([]string(nil), args...)})
			if len(calls) == 1 {
				return []byte("ERROR: HTTP Error 403: Forbidden"), errors.New("exit status 1")
			}
			return []byte(`{"url":"https://stream.example/retry.mp3","ext":"mp3","acodec":"mp3"}`), nil
		},
	})
	ref := source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid403"}
	info, err := src.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatalf("Resolve tras 403 con client alternativo: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("llamadas al extractor = %d, quiero 2 (reintento)", len(calls))
	}
	if calls[0].name != "yt-dlp-custom" || calls[1].name != "yt-dlp-custom" {
		t.Fatalf("extractor usado = %q / %q", calls[0].name, calls[1].name)
	}
	if strings.Contains(strings.Join(calls[0].args, " "), "player_client") {
		t.Fatalf("el primer intento no debe forzar player_client: %v", calls[0].args)
	}
	second := strings.Join(calls[1].args, " ")
	if !strings.Contains(second, "--extractor-args "+alternatePlayerClient) ||
		!strings.Contains(second, "player_client=android") {
		t.Fatalf("reintento sin player_client alternativo: %v", calls[1].args)
	}
	if info.FallbackURL != "https://music.youtube.com/watch?v=vid403" || info.Extractor != "yt-dlp-custom" {
		t.Fatalf("datos de respaldo = URL %q extractor %q", info.FallbackURL, info.Extractor)
	}
}

func TestResolveFallsBackToM4AWebMHLSInsteadOfAborting(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	out := `{
		"http_headers":{"User-Agent":"TopUA","Referer":"https://music.youtube.com/"},
		"formats":[
			{"format_id":"sb2","url":"https://i.ytimg.com/sb/video/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"},
			{"format_id":"233","url":"https://hls.example/233.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
			{"format_id":"234","url":"https://media.example/234.m4a","ext":"m4a","acodec":"aac","protocol":"https","abr":64},
			{"format_id":"139","url":"https://media.example/139.m4a","ext":"m4a","acodec":"mp4a.40.2","protocol":"https","abr":48,
			 "http_headers":{"Authorization":"Bearer fallback"}},
			{"format_id":"249","url":"https://media.example/249.webm","ext":"webm","acodec":"opus","protocol":"https","abr":160}
		]
	}`
	calls := 0
	src := New(Options{
		CacheDir: t.TempDir(),
		Now:      func() time.Time { return now },
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			return []byte(out), nil
		},
	})
	ref := source.TrackRef{Source: source.KindYouTubeMusic, ID: "vidA"}
	info, err := src.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatalf("sb2/233/234/139/249 debe conservar el mejor fallback: %v", err)
	}
	if info.URL != "https://media.example/249.webm" || info.MIME != "audio/webm" || info.Codec != "opus" {
		t.Fatalf("debe preferir WebM/Opus directo sobre M4A y HLS: %+v", info)
	}
	if info.Headers["User-Agent"] != "TopUA" || info.Headers["Referer"] != "https://music.youtube.com/" {
		t.Fatalf("cabeceras superiores no conservadas: %+v", info.Headers)
	}
	if !info.ExpiresAt.Equal(now.Add(5*time.Minute)) || info.BitrateKbps != 160 {
		t.Fatalf("ExpiresAt/Bitrate = %v/%d", info.ExpiresAt, info.BitrateKbps)
	}
	// La caché devuelve una copia aislada: mutar el resultado no altera la caché.
	info.Headers["User-Agent"] = "Mutado"
	again, err := src.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if again.Headers["User-Agent"] != "TopUA" || calls != 1 {
		t.Fatalf("caché de headers mutada o no reutilizada: %+v calls=%d", again.Headers, calls)
	}
}

func TestResolvePrioritizesDirectHTTPSAudioOverHLSAndStoryboards(t *testing.T) {
	cases := []struct {
		name       string
		out        string
		wantURL    string
		wantMIME   string
		wantCodec  string
		wantHeader string
	}{
		{
			name: "251-over-140-hls-and-storyboard",
			out: `{"formats":[
				{"format_id":"sb2","url":"https://i.ytimg.com/sb/video/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"},
				{"format_id":"233","url":"https://hls.example/233.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
				{"format_id":"234","url":"https://hls.example/234.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
				{"format_id":"video","url":"https://media.example/video.webm","ext":"webm","acodec":"none","protocol":"https","abr":9999},
				{"format_id":"140","url":"https://media.example/140.m4a","ext":"m4a","acodec":"aac","protocol":"https","abr":129},
				{"format_id":"251","url":"https://media.example/251.ogg","ext":"ogg","acodec":"vorbis","protocol":"https","abr":160,
				 "http_headers":{"User-Agent":"DirectUA"}}
			]}`,
			wantURL:    "https://media.example/251.ogg",
			wantMIME:   "audio/ogg",
			wantCodec:  "vorbis",
			wantHeader: "DirectUA",
		},
		{
			name: "140-m4a-over-hls-and-storyboard",
			out: `{"formats":[
				{"format_id":"sb2","url":"https://i.ytimg.com/sb/video/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"},
				{"format_id":"233","url":"https://hls.example/233.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
				{"format_id":"234","url":"https://hls.example/234.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
				{"format_id":"140","url":"https://media.example/140.m4a","ext":"m4a","acodec":"aac","protocol":"https","abr":129,
				 "http_headers":{"User-Agent":"M4AUA","Authorization":"Bearer 140"}}
			]}`,
			wantURL:    "https://media.example/140.m4a",
			wantMIME:   "audio/mp4",
			wantCodec:  "aac",
			wantHeader: "M4AUA",
		},
		{
			name: "bestaudio-direct-over-hls",
			out: `{
				"format_id":"bestaudio",
				"url":"https://media.example/bestaudio.m4a",
				"ext":"m4a",
				"acodec":"aac",
				"protocol":"https",
				"abr":128,
				"http_headers":{"User-Agent":"BestUA"},
				"formats":[
					{"format_id":"sb2","url":"https://i.ytimg.com/sb/video/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"},
					{"format_id":"233","url":"https://hls.example/233.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
					{"format_id":"234","url":"https://hls.example/234.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999}
				]
			}`,
			wantURL:    "https://media.example/bestaudio.m4a",
			wantMIME:   "audio/mp4",
			wantCodec:  "aac",
			wantHeader: "BestUA",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0)
			src := New(Options{
				CacheDir: t.TempDir(),
				Now:      func() time.Time { return now },
				Runner:   mockRunner(&[]runnerCall{}, tc.out, nil),
			})
			info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid-" + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if info.URL != tc.wantURL || info.MIME != tc.wantMIME || info.Codec != tc.wantCodec {
				t.Fatalf("StreamInfo = %+v, quiero URL=%q MIME=%q codec=%q", info, tc.wantURL, tc.wantMIME, tc.wantCodec)
			}
			if strings.Contains(info.URL, "m3u8") || strings.Contains(info.URL, "storyboard") {
				t.Fatalf("no debe elegir HLS/storyboard: %+v", info)
			}
			if info.Headers["User-Agent"] != tc.wantHeader || !info.ExpiresAt.Equal(now.Add(5*time.Minute)) {
				t.Fatalf("cabeceras/expiración inesperadas: %+v", info)
			}
		})
	}
}

func TestResolveFallbackFormatsMarkedExplicitly(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name       string
		formatJSON string
		wantURL    string
		wantMIME   string
		wantCodec  string
	}{
		{
			name:       "m4a-139",
			formatJSON: `{"format_id":"139","url":"https://media.example/139.m4a","ext":"m4a","acodec":"mp4a.40.2","protocol":"https","abr":48,"http_headers":{"User-Agent":"M4AUA"}}`,
			wantURL:    "https://media.example/139.m4a",
			wantMIME:   "audio/mp4",
			wantCodec:  "mp4a.40.2",
		},
		{
			name:       "m4a-234",
			formatJSON: `{"format_id":"234","url":"https://media.example/234.m4a","ext":"m4a","acodec":"aac","protocol":"https","abr":64}`,
			wantURL:    "https://media.example/234.m4a",
			wantMIME:   "audio/mp4",
			wantCodec:  "aac",
		},
		{
			name:       "webm-249",
			formatJSON: `{"format_id":"249","url":"https://media.example/249.webm","ext":"webm","acodec":"opus","protocol":"https","abr":160}`,
			wantURL:    "https://media.example/249.webm",
			wantMIME:   "audio/webm",
			wantCodec:  "opus",
		},
		{
			name:       "hls-233",
			formatJSON: `{"format_id":"233","url":"https://hls.example/live.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999}`,
			wantURL:    "https://hls.example/live.m3u8",
			wantMIME:   "application/vnd.apple.mpegurl",
			wantCodec:  "hls/aac",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := `{"formats":[` + tc.formatJSON + `]}`
			src := New(Options{
				CacheDir: t.TempDir(),
				Now:      func() time.Time { return now },
				Runner:   mockRunner(&[]runnerCall{}, out, nil),
			})
			info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid-" + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if info.URL != tc.wantURL || info.MIME != tc.wantMIME || info.Codec != tc.wantCodec || info.ExpiresAt.IsZero() {
				t.Fatalf("StreamInfo = %+v, quiero URL=%q MIME=%q codec=%q", info, tc.wantURL, tc.wantMIME, tc.wantCodec)
			}
			if tc.name == "m4a-139" && info.Headers["User-Agent"] != "M4AUA" {
				t.Fatalf("cabeceras del formato no conservadas: %+v", info.Headers)
			}
		})
	}
}

func TestResolveOnlyHLSAndStoryboardsKeepsHLSMarked(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	out := `{
		"http_headers":{"User-Agent":"TopUA"},
		"formats":[
			{"format_id":"sb0","url":"https://i.ytimg.com/sb/x/storyboard3_L1/M0.jpg","ext":"mhtml","protocol":"mhtml"},
			{"format_id":"233","url":"https://hls.example/live.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":128,
			 "http_headers":{"Referer":"https://music.youtube.com/"}}
		]
	}`
	src := New(Options{
		CacheDir: t.TempDir(),
		Now:      func() time.Time { return now },
		Runner:   mockRunner(&[]runnerCall{}, out, nil),
	})
	info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vidH"})
	if err != nil {
		t.Fatalf("solo HLS/storyboards debe conservar HLS como fallback: %v", err)
	}
	if info.URL != "https://hls.example/live.m3u8" || info.MIME != "application/vnd.apple.mpegurl" ||
		info.Codec != "hls/aac" || info.Headers["User-Agent"] != "TopUA" ||
		info.Headers["Referer"] != "https://music.youtube.com/" ||
		!info.ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("HLS fallback mal marcado: %+v", info)
	}
}

func TestResolveRejectsOnlyStoryboardsAndInsecureFallbacks(t *testing.T) {
	cases := []struct {
		name string
		out  string
	}{
		{
			name: "solo-storyboard",
			out: `{"formats":[
				{"format_id":"sb2","url":"https://i.ytimg.com/sb/x/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"}
			]}`,
		},
		{
			name: "fallback-no-https",
			out: `{"formats":[
				{"format_id":"sb2","url":"https://i.ytimg.com/sb/x/storyboard3_L2/M0.jpg","ext":"mhtml","protocol":"mhtml"},
				{"format_id":"249","url":"http://insecure.example/249.webm","ext":"webm","acodec":"opus","protocol":"http","abr":160},
				{"format_id":"233","url":"http://insecure.example/live.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac"}
			]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := New(Options{
				CacheDir: t.TempDir(),
				Runner:   mockRunner(&[]runnerCall{}, tc.out, nil),
			})
			_, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid-" + tc.name})
			if !errors.Is(err, source.ErrUnsupported) {
				t.Fatalf("debe devolver ErrUnsupported: %v", err)
			}
			if !strings.Contains(err.Error(), "storyboard/mhtml") {
				t.Fatalf("error sin storyboard/mhtml: %v", err)
			}
		})
	}
}

func TestResolvePrefersDirectHTTPSCompatibleAndPreservesHeaders(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	out := `{
		"format_id":"249",
		"url":"https://media.example/249.webm",
		"ext":"webm",
		"acodec":"opus",
		"protocol":"https",
		"http_headers":{"User-Agent":"TopUA","Referer":"https://music.youtube.com/"},
		"formats":[
			{"format_id":"sb2","url":"https://i.ytimg.com/sb/x/M0.jpg","ext":"mhtml","protocol":"mhtml"},
			{"format_id":"233","url":"https://hls.example/233.m3u8","ext":"mp4","protocol":"m3u8_native","acodec":"aac","abr":999},
			{"format_id":"249","url":"https://media.example/249.webm","ext":"webm","acodec":"opus","protocol":"https","abr":160},
			{"format_id":"139","url":"https://media.example/139.m4a","ext":"m4a","acodec":"mp4a.40.2","protocol":"https","abr":256},
			{"format_id":"251","url":"https://media.example/251.ogg","ext":"ogg","acodec":"vorbis","protocol":"https","abr":96,
			 "http_headers":{"User-Agent":"FormatUA","Authorization":"Bearer abc"}},
			{"format_id":"http320","url":"http://insecure.example/a.mp3","ext":"mp3","acodec":"mp3","protocol":"http","abr":320}
		]
	}`
	src := New(Options{
		CacheDir: t.TempDir(),
		Now:      func() time.Time { return now },
		Runner:   mockRunner(&[]runnerCall{}, out, nil),
	})
	info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vidB"})
	if err != nil {
		t.Fatal(err)
	}
	if info.URL != "https://media.example/251.ogg" || info.MIME != "audio/ogg" || info.Codec != "vorbis" {
		t.Fatalf("debe elegir el OGG Vorbis HTTPS directo: %+v", info)
	}
	if info.BitrateKbps != 96 {
		t.Fatalf("BitrateKbps = %d, quiero 96", info.BitrateKbps)
	}
	if info.Headers["User-Agent"] != "FormatUA" || info.Headers["Authorization"] != "Bearer abc" ||
		info.Headers["Referer"] != "https://music.youtube.com/" {
		t.Fatalf("cabeceras no conservadas/fusionadas: %+v", info.Headers)
	}
	if !info.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("ExpiresAt = %v, quiero %v", info.ExpiresAt, now.Add(5*time.Minute))
	}
}

func TestResolveAcceptsDirectHTTPSCompatibleFormats(t *testing.T) {
	cases := []struct {
		name       string
		formatJSON string
		wantMIME   string
		wantCodec  string
	}{
		{
			name:       "mp3",
			formatJSON: `{"format_id":"mp3","url":"https://cdn.example/track.mp3","ext":"mp3","acodec":"mp3","protocol":"https","abr":128}`,
			wantMIME:   "audio/mpeg",
			wantCodec:  "mp3",
		},
		{
			name:       "ogg-vorbis",
			formatJSON: `{"format_id":"ogg","url":"https://cdn.example/track.ogg","ext":"ogg","acodec":"vorbis","protocol":"https","abr":160}`,
			wantMIME:   "audio/ogg",
			wantCodec:  "vorbis",
		},
		{
			name:       "flac",
			formatJSON: `{"format_id":"flac","url":"https://cdn.example/track.flac","ext":"flac","acodec":"flac","protocol":"https","abr":900}`,
			wantMIME:   "audio/flac",
			wantCodec:  "flac",
		},
		{
			name:       "wav",
			formatJSON: `{"format_id":"wav","url":"https://cdn.example/track.wav","ext":"wav","acodec":"pcm_s16le","protocol":"https","abr":1411}`,
			wantMIME:   "audio/wav",
			wantCodec:  "pcm_s16le",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := `{"formats":[` + tc.formatJSON + `]}`
			src := New(Options{
				CacheDir: t.TempDir(),
				Runner:   mockRunner(&[]runnerCall{}, out, nil),
			})
			info, err := src.Resolve(context.Background(), source.TrackRef{Source: source.KindYouTubeMusic, ID: "vid-" + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if info.MIME != tc.wantMIME || info.Codec != tc.wantCodec || info.URL == "" {
				t.Fatalf("StreamInfo = %+v, quiero MIME=%q codec=%q", info, tc.wantMIME, tc.wantCodec)
			}
		})
	}
}

func TestResolveNotFoundAndExtractorFailures(t *testing.T) {
	calls := 0
	src := New(Options{
		CacheDir: t.TempDir(),
		Runner:   mockRunner(&[]runnerCall{}, `{}`, nil),
	})
	if _, err := src.Resolve(context.Background(), source.TrackRef{}); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("ID vacío debe ser ErrNotFound: %v", err)
	}

	missing := New(Options{
		Extractor: "yt-dlp-inexistente",
		CacheDir:  t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			return nil, fmt.Errorf("failed to start: %w", exec.ErrNotFound)
		},
	})
	_, err := missing.Search(context.Background(), source.SearchQuery{Text: "x"})
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "no encontrado") ||
		!strings.Contains(err.Error(), "yt-dlp-inexistente") {
		t.Fatalf("extractor ausente debe dar ErrUnavailable claro: %v", err)
	}
	_, err = missing.Resolve(context.Background(), source.TrackRef{ID: "abc"})
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "no encontrado") {
		t.Fatalf("Resolve con extractor ausente: %v", err)
	}

	failing := New(Options{
		CacheDir: t.TempDir(),
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("ERROR: network unreachable"), errors.New("exit status 1")
		},
	})
	if _, err := failing.Resolve(context.Background(), source.TrackRef{ID: "abc"}); !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("fallo del extractor debe ser ErrUnavailable: %v", err)
	}

	badJSON := New(Options{CacheDir: t.TempDir(), Runner: mockRunner(&[]runnerCall{}, "no-json", nil)})
	if _, err := badJSON.Search(context.Background(), source.SearchQuery{Text: "x"}); !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("JSON inválido en Search: %v", err)
	}
	if _, err := badJSON.Resolve(context.Background(), source.TrackRef{ID: "abc"}); !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("JSON inválido en Resolve: %v", err)
	}
	noURL := New(Options{CacheDir: t.TempDir(), Runner: mockRunner(&[]runnerCall{}, `{"title":"x"}`, nil)})
	if _, err := noURL.Resolve(context.Background(), source.TrackRef{ID: "abc"}); !errors.Is(err, source.ErrUnavailable) ||
		!strings.Contains(err.Error(), "URL de audio") {
		t.Fatalf("respuesta sin URL: %v", err)
	}
	if calls != 2 {
		t.Fatalf("llamadas inesperadas: %d", calls)
	}
}

func TestSearchAndResolveRespectContextTimeout(t *testing.T) {
	src := New(Options{
		CacheDir:      t.TempDir(),
		SearchTimeout: 15 * time.Millisecond,
		Runner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	_, err := src.Search(context.Background(), source.SearchQuery{Text: "lento"})
	if !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("timeout de búsqueda debe ser ErrUnavailable: %v", err)
	}
	// Cancelación explícita del contexto del llamador.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = src.Resolve(ctx, source.TrackRef{ID: "abc"})
	if err == nil {
		t.Fatal("contexto cancelado debe devolver error")
	}
}

func TestArtworkPathRespectsContextTimeout(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	defer func() {
		close(done)
		srv.Close()
	}()
	src := New(Options{CacheDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := src.ArtworkPath(ctx, source.TrackRef{ID: "slow", ArtworkURL: srv.URL + "/slow.jpg"})
	if !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("timeout de miniatura = %v, quiero ErrUnavailable", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("ArtworkPath ignoró el deadline del contexto: %v", elapsed)
	}
}

type rewriteYTImgTransport struct {
	target *url.URL
}

func (t rewriteYTImgTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func testJPEG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArtworkPathFallsBackFromViWebpToHQDefaultJPEG(t *testing.T) {
	wantJPEG := testJPEG(t, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/vi/vid123/maxresdefault.jpg":
			// Content-Type no JPEG/PNG: debe rechazarse y seguir al hqdefault.
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write([]byte("RIFFxxxxWEBP"))
		case "/vi/vid123/hqdefault.jpg":
			w.Header().Set("Content-Type", "image/jpeg; charset=binary")
			_, _ = w.Write(wantJPEG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	src := New(Options{
		CacheDir: t.TempDir(),
		HTTPClient: &http.Client{Transport: rewriteYTImgTransport{
			target: target,
		}},
	})
	ref := source.TrackRef{
		Source:     source.KindYouTubeMusic,
		ID:         "vid123",
		ArtworkURL: "https://i.ytimg.com/vi_webp/vid123/maxresdefault.webp",
	}
	path, err := src.ArtworkPath(context.Background(), ref)
	if err != nil {
		t.Fatalf("fallback vi_webp -> hqdefault error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, wantJPEG) {
		t.Fatal("la miniatura guardada no es el JPEG de hqdefault")
	}
	mu.Lock()
	gotRequests := append([]string(nil), requests...)
	mu.Unlock()
	wantRequests := []string{"/vi/vid123/maxresdefault.jpg", "/vi/vid123/hqdefault.jpg"}
	if strings.Join(gotRequests, ",") != strings.Join(wantRequests, ",") {
		t.Fatalf("peticiones de miniatura = %v, quiero %v", gotRequests, wantRequests)
	}
	// La segunda llamada debe servirse de caché sin nuevas peticiones.
	if _, err := src.ArtworkPath(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != len(wantRequests) {
		t.Fatalf("la miniatura en caché volvió a descargarse: %v", requests)
	}
}

func TestArtworkPathYtimgFallsBackOnDecodeFailure(t *testing.T) {
	// Generar un PNG real mínimo.
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	wantPNG := buf.Bytes()

	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/vi/decode1/mqdefault.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("no-es-jpeg"))
		case "/vi/decode1/maxresdefault.jpg":
			http.NotFound(w, r)
		case "/vi/decode1/hqdefault.jpg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(wantPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	src := New(Options{
		CacheDir: t.TempDir(),
		HTTPClient: &http.Client{Transport: rewriteYTImgTransport{
			target: target,
		}},
	})
	path, err := src.ArtworkPath(context.Background(), source.TrackRef{
		ID:         "decode1",
		ArtworkURL: "https://i.ytimg.com/vi/decode1/mqdefault.jpg",
	})
	if err != nil {
		t.Fatalf("fallback por decodificación fallida error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, wantPNG) {
		t.Fatal("la miniatura guardada no es el PNG de hqdefault")
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"/vi/decode1/mqdefault.jpg",
		"/vi/decode1/maxresdefault.jpg",
		"/vi/decode1/hqdefault.jpg",
	}
	if strings.Join(requests, ",") != strings.Join(want, ",") {
		t.Fatalf("peticiones de miniatura = %v, quiero %v", requests, want)
	}
}

func TestArtworkCacheDownloadLimitAndPrune(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	big := strings.Repeat("x", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		if r.URL.Path == "/big" {
			_, _ = w.Write([]byte(big))
			return
		}
		_, _ = w.Write([]byte("IMGDATA"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	src := New(Options{
		CacheDir:        dir,
		MaxArtworkBytes: 16,
		MaxArtworkFiles: 2,
	})

	refA := source.TrackRef{Source: source.KindYouTubeMusic, ID: "a", ArtworkURL: srv.URL + "/a.jpg"}
	pathA, err := src.ArtworkPath(context.Background(), refA)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Clean(pathA), filepath.Clean(dir)) {
		t.Fatalf("miniatura fuera de la caché temporal: %q (dir=%q)", pathA, dir)
	}
	data, err := os.ReadFile(pathA)
	if err != nil || string(data) != "IMGDATA" {
		t.Fatalf("contenido de miniatura = %q err=%v", data, err)
	}
	if _, err := src.ArtworkPath(context.Background(), refA); err != nil {
		t.Fatal(err)
	}
	if hits["/a.jpg"] != 1 {
		t.Fatalf("la miniatura cacheada se volvió a descargar: %d", hits["/a.jpg"])
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(pathA, old, old); err != nil {
		t.Fatal(err)
	}

	// Límite de tamaño.
	_, err = src.ArtworkPath(context.Background(), source.TrackRef{ID: "big", ArtworkURL: srv.URL + "/big"})
	if !errors.Is(err, source.ErrUnavailable) || !strings.Contains(err.Error(), "límite") {
		t.Fatalf("miniatura grande debe rechazarse con ErrUnavailable: %v", err)
	}
	// URL sin portada y HTTP 404.
	if _, err := src.ArtworkPath(context.Background(), source.TrackRef{ID: "none"}); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("sin ArtworkURL debe ser ErrNotFound: %v", err)
	}
	if _, err := src.ArtworkPath(context.Background(), source.TrackRef{ID: "404", ArtworkURL: srv.URL + "/404"}); !errors.Is(err, source.ErrUnavailable) {
		t.Fatalf("HTTP 404 debe ser ErrUnavailable: %v", err)
	}

	pathB, err := src.ArtworkPath(context.Background(), source.TrackRef{ID: "b", ArtworkURL: srv.URL + "/b.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(pathB, older, older); err != nil {
		t.Fatal(err)
	}
	pathC, err := src.ArtworkPath(context.Background(), source.TrackRef{ID: "c", ArtworkURL: srv.URL + "/c.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "thumbs"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && !strings.HasSuffix(e.Name(), ".tmp") {
			count++
		}
	}
	if count > 2 {
		t.Fatalf("caché de miniaturas sin límite: %d archivos", count)
	}
	if _, err := os.Stat(pathC); err != nil {
		t.Fatalf("la miniatura recién guardada no debe borrarse: %v", err)
	}
	if _, err := os.Stat(pathB); err != nil {
		t.Fatalf("miniatura B inesperadamente ausente: %v", err)
	}
	// ClearCache elimina archivos temporales y reinicia las cachés.
	if err := src.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "thumbs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ClearCache no eliminó miniaturas: %v", err)
	}
}
