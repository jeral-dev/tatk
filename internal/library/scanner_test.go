package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanLibraryStructureMetadataAndArtwork(t *testing.T) {
	root := t.TempDir()

	// Archivo suelto en la raíz: álbum virtual "Sin álbum", título por nombre.
	writeFile(t, filepath.Join(root, "suelta.mp3"), []byte("no es audio real"))
	// Ignorado por extensión.
	writeFile(t, filepath.Join(root, "notas.txt"), []byte("texto"))

	// Álbum con tag embebido (debe tener prioridad sobre cover.jpg).
	thriller := filepath.Join(root, "Thriller")
	embeddedPic := []byte{0xDE, 0xAD, 0xBE, 0xEF}
	writeFile(t, filepath.Join(thriller, "02-beat.mp3"), buildMP3(t, map[string][]byte{
		"TIT2": textPayload("Beat It"),
		"TPE1": textPayload("Michael Jackson"),
		"TALB": textPayload("Thriller"),
		"TRCK": textPayload("2"),
		"APIC": apicPayload("image/jpeg", embeddedPic),
	}))
	writeFile(t, filepath.Join(thriller, "cover.jpg"), []byte("cover-jpg"))

	// Álbum con cover.jpg y cover.png: debe ganar cover.jpg.
	deltron := filepath.Join(root, "Deltron 3030")
	writeFile(t, filepath.Join(deltron, "track.ogg"), []byte("ogg falso"))
	writeFile(t, filepath.Join(deltron, "cover.jpg"), []byte("jpg"))
	writeFile(t, filepath.Join(deltron, "cover.png"), []byte("png"))

	// Álbum solo con cover.png.
	portadas := filepath.Join(root, "Portadas")
	writeFile(t, filepath.Join(portadas, "tema.MP3"), []byte("mp3 falso"))
	writeFile(t, filepath.Join(portadas, "cover.png"), []byte("png"))

	scanner := NewScanner(root)
	tracks, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(tracks) != 4 {
		t.Fatalf("Scan() devolvió %d pistas, quiero 4", len(tracks))
	}

	byName := make(map[string]Track, len(tracks))
	for _, tr := range tracks {
		byName[filepath.Base(tr.Path)] = tr
	}

	rootTrack, ok := byName["suelta.mp3"]
	if !ok {
		t.Fatal("falta la pista de la raíz")
	}
	if rootTrack.Album != AlbumUnknown {
		t.Errorf("álbum raíz = %q, quiero %q", rootTrack.Album, AlbumUnknown)
	}
	if rootTrack.Title != "suelta" {
		t.Errorf("título fallback = %q, quiero %q", rootTrack.Title, "suelta")
	}
	if rootTrack.Format != FormatMP3 {
		t.Errorf("formato = %q, quiero mp3", rootTrack.Format)
	}
	if rootTrack.HasArtwork() {
		t.Errorf("no debería tener portada: %+v", rootTrack.Artwork)
	}

	beat, ok := byName["02-beat.mp3"]
	if !ok {
		t.Fatal("falta la pista del álbum Thriller")
	}
	if beat.Album != "Thriller" {
		t.Errorf("álbum = %q, quiero Thriller", beat.Album)
	}
	if beat.Title != "Beat It" || beat.Artist != "Michael Jackson" {
		t.Errorf("metadatos = %q / %q", beat.Title, beat.Artist)
	}
	if beat.TrackNumber != 2 {
		t.Errorf("track number = %d, quiero 2", beat.TrackNumber)
	}
	if !bytes.Equal(beat.Artwork.Data, embeddedPic) {
		t.Errorf("portada embebida no coincide: %x", beat.Artwork.Data)
	}
	if beat.Artwork.Path != "" {
		t.Errorf("portada embebida no debe usar ruta de archivo: %q", beat.Artwork.Path)
	}
	if beat.Artwork.MIME != "image/jpeg" {
		t.Errorf("MIME embebido = %q", beat.Artwork.MIME)
	}

	oggTrack, ok := byName["track.ogg"]
	if !ok {
		t.Fatal("falta la pista .ogg")
	}
	if oggTrack.Album != "Deltron 3030" {
		t.Errorf("álbum ogg = %q", oggTrack.Album)
	}
	if oggTrack.Format != FormatOGG {
		t.Errorf("formato ogg = %q", oggTrack.Format)
	}
	if oggTrack.Title != "track" {
		t.Errorf("título fallback ogg = %q", oggTrack.Title)
	}
	if oggTrack.Artwork.Path != filepath.Join(deltron, "cover.jpg") {
		t.Errorf("portada ogg = %q, quiero cover.jpg", oggTrack.Artwork.Path)
	}
	if oggTrack.Artwork.MIME != "image/jpeg" {
		t.Errorf("MIME cover.jpg = %q", oggTrack.Artwork.MIME)
	}

	pngTrack, ok := byName["tema.MP3"]
	if !ok {
		t.Fatal("falta la pista .MP3 en mayúsculas")
	}
	if pngTrack.Format != FormatMP3 {
		t.Errorf("formato .MP3 = %q", pngTrack.Format)
	}
	if pngTrack.Artwork.Path != filepath.Join(portadas, "cover.png") {
		t.Errorf("portada png = %q", pngTrack.Artwork.Path)
	}
	if pngTrack.Artwork.MIME != "image/png" {
		t.Errorf("MIME cover.png = %q", pngTrack.Artwork.MIME)
	}
}

func TestScanFLACMetadataDurationAndFormat(t *testing.T) {
	root := t.TempDir()
	album := filepath.Join(root, "Lossless")
	embeddedPic := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	const totalSamples = uint64(44100*123 + 22050) // 123.5 s
	writeFile(t, filepath.Join(album, "04-tema.FLAC"), buildFLAC(t,
		44100, 2, 16, totalSamples, map[string]string{
			"TITLE":       "Pista sin pérdida",
			"ARTIST":      "Artista FLAC",
			"TRACKNUMBER": "4",
		},
		"image/png", embeddedPic,
	))

	tracks, err := NewScanner(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("Scan() devolvió %d pistas, quiero 1", len(tracks))
	}
	tr := tracks[0]
	if tr.Format != FormatFLAC {
		t.Errorf("formato = %q, quiero %q", tr.Format, FormatFLAC)
	}
	if tr.Album != "Lossless" {
		t.Errorf("álbum = %q, quiero Lossless", tr.Album)
	}
	if tr.Title != "Pista sin pérdida" || tr.Artist != "Artista FLAC" {
		t.Errorf("metadatos = %q / %q", tr.Title, tr.Artist)
	}
	if tr.TrackNumber != 4 {
		t.Errorf("track number = %d, quiero 4", tr.TrackNumber)
	}
	if tr.Duration != 123*time.Second+500*time.Millisecond {
		t.Errorf("duración = %v, quiero 123.5s", tr.Duration)
	}
	if !bytes.Equal(tr.Artwork.Data, embeddedPic) {
		t.Errorf("portada embebida no coincide: %x", tr.Artwork.Data)
	}
	if tr.Artwork.MIME != "image/png" {
		t.Errorf("MIME embebido = %q, quiero image/png", tr.Artwork.MIME)
	}
	if tr.Artwork.Path != "" {
		t.Errorf("portada embebida no debe usar ruta de archivo: %q", tr.Artwork.Path)
	}
}

func TestScanCanceledContext(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.mp3"), []byte("x"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewScanner(root).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Scan() error = %v, quiero context.Canceled", err)
	}
}

func TestResolveFolderCoverCaseInsensitiveAndJPEG(t *testing.T) {
	dir := t.TempDir()
	track := filepath.Join(dir, "track.mp3")
	writeFile(t, filepath.Join(dir, "Cover.JPEG"), []byte("jpeg"))
	writeFile(t, filepath.Join(dir, "COVER.PNG"), []byte("png"))

	cover := ResolveFolderCover(track)
	if filepath.Base(cover.Path) != "Cover.JPEG" || cover.MIME != "image/jpeg" {
		t.Fatalf("cover jpeg = %+v", cover)
	}
	if err := os.Remove(cover.Path); err != nil {
		t.Fatal(err)
	}
	cover = ResolveFolderCover(track)
	if filepath.Base(cover.Path) != "COVER.PNG" || cover.MIME != "image/png" {
		t.Fatalf("cover png = %+v", cover)
	}
	if CoverPath(filepath.Join(t.TempDir(), "x.mp3")) != "" {
		t.Fatal("no debería encontrar portada inexistente")
	}
}

func TestScanMissingRoot(t *testing.T) {
	_, err := NewScanner(filepath.Join(t.TempDir(), "no-existe")).Scan(context.Background())
	if err == nil {
		t.Fatal("Scan() debió fallar con raíz inexistente")
	}
}

func TestScannerExtraRootsIncludesDownloadsAndAvoidsDuplicates(t *testing.T) {
	music := t.TempDir()
	takt := filepath.Join(music, "Takt")
	downloads := filepath.Join(music, "Downloads")
	writeFile(t, filepath.Join(takt, "Disco", "01.mp3"), []byte("x"))
	writeFile(t, filepath.Join(downloads, "suelta.mp3"), []byte("x"))
	writeFile(t, filepath.Join(downloads, "Recopilacion", "02.mp3"), []byte("x"))

	tracks, err := NewScannerWithExtraRoots(takt, downloads, filepath.Join(music, "no-existe")).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(tracks) != 3 {
		t.Fatalf("Scan() devolvió %d pistas, quiero 3: %+v", len(tracks), tracks)
	}
	byPath := make(map[string]Track, len(tracks))
	for _, tr := range tracks {
		byPath[tr.Path] = tr
	}
	if tr := byPath[filepath.Join(takt, "Disco", "01.mp3")]; tr.Album != "Disco" {
		t.Fatalf("álbum de la biblioteca = %q", tr.Album)
	}
	suelta := byPath[filepath.Join(downloads, "suelta.mp3")]
	if suelta.Album != AlbumUnknown || suelta.ID != "suelta.mp3" {
		t.Fatalf("pista suelta de Downloads = %+v", suelta)
	}
	if tr := byPath[filepath.Join(downloads, "Recopilacion", "02.mp3")]; tr.Album != "Recopilacion" {
		t.Fatalf("álbum de subcarpeta de Downloads = %q", tr.Album)
	}

	// Si la raíz principal ya contiene Downloads, la raíz extra se ignora.
	tracks, err = NewScannerWithExtraRoots(music, downloads).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() con raíz solapada error = %v", err)
	}
	if len(tracks) != 3 {
		t.Fatalf("raíz solapada duplicó pistas: %d", len(tracks))
	}

	// Misma raíz como principal y extra: sin duplicados.
	tracks, err = NewScannerWithExtraRoots(downloads, downloads).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() con raíz repetida error = %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("raíz repetida devolvió %d pistas, quiero 2", len(tracks))
	}

	// IDs repetidos entre raíces distintas se desambiguan con la carpeta.
	other := filepath.Join(music, "Otra")
	writeFile(t, filepath.Join(other, "suelta.mp3"), []byte("x"))
	tracks, err = NewScannerWithExtraRoots(other, downloads).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan() con colisión error = %v", err)
	}
	ids := map[string]bool{}
	for _, tr := range tracks {
		if ids[tr.ID] {
			t.Fatalf("ID duplicado %q en %+v", tr.ID, tracks)
		}
		ids[tr.ID] = true
	}
	if len(tracks) != 3 || !ids["suelta.mp3"] || !ids["Downloads/suelta.mp3"] {
		t.Fatalf("IDs tras colisión = %v (%+v)", ids, tracks)
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func buildMP3(t *testing.T, frames map[string][]byte) []byte {
	t.Helper()
	var body []byte
	for id, payload := range frames {
		body = append(body, frame(id, payload)...)
	}
	header := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0}
	copy(header[6:10], synchsafe(len(body)))
	out := append(header, body...)
	// Bytes de audio irrelevantes para los metadatos.
	return append(out, 0xFF, 0xFB, 0x90, 0x00)
}

func frame(id string, payload []byte) []byte {
	h := make([]byte, 10)
	copy(h[:4], id)
	binary.BigEndian.PutUint32(h[4:8], uint32(len(payload)))
	return append(h, payload...)
}

func textPayload(s string) []byte {
	return append([]byte{0x00}, []byte(s)...)
}

func apicPayload(mime string, data []byte) []byte {
	out := []byte{0x00}
	out = append(out, []byte(mime)...)
	out = append(out, 0x00, 0x03, 0x00)
	return append(out, data...)
}

func synchsafe(n int) []byte {
	return []byte{
		byte((n >> 21) & 0x7F),
		byte((n >> 14) & 0x7F),
		byte((n >> 7) & 0x7F),
		byte(n & 0x7F),
	}
}

// buildFLAC arma un FLAC mínimo con STREAMINFO, comentarios Vorbis y una
// imagen embebida, suficiente para probar metadatos y duración del escáner.
func buildFLAC(t *testing.T, sampleRate uint32, channels, bps uint8, totalSamples uint64, comments map[string]string, mime string, picture []byte) []byte {
	t.Helper()
	info := make([]byte, 34)
	binary.BigEndian.PutUint16(info[0:2], 4096)
	binary.BigEndian.PutUint16(info[2:4], 4096)
	info[10] = byte(sampleRate >> 12)
	info[11] = byte(sampleRate >> 4)
	info[12] = byte((sampleRate&0x0f)<<4) | ((channels - 1) << 1) | ((bps - 1) >> 4)
	info[13] = ((bps - 1) & 0x0f) << 4
	info[13] |= byte((totalSamples >> 32) & 0x0f)
	binary.BigEndian.PutUint32(info[14:18], uint32(totalSamples))

	var vc bytes.Buffer
	writeUint32LE(&vc, uint32(len("TaktTest")))
	vc.WriteString("TaktTest")
	writeUint32LE(&vc, uint32(len(comments)))
	for k, v := range comments {
		entry := k + "=" + v
		writeUint32LE(&vc, uint32(len(entry)))
		vc.WriteString(entry)
	}

	var pic bytes.Buffer
	writeUint32BE(&pic, 3) // front cover
	writeUint32BE(&pic, uint32(len(mime)))
	pic.WriteString(mime)
	writeUint32BE(&pic, 0) // descripción vacía
	writeUint32BE(&pic, 1) // width
	writeUint32BE(&pic, 1) // height
	writeUint32BE(&pic, 24)
	writeUint32BE(&pic, 0)
	writeUint32BE(&pic, uint32(len(picture)))
	pic.Write(picture)

	out := []byte("fLaC")
	out = appendFLACBlock(out, 0, false, info)
	out = appendFLACBlock(out, 4, false, vc.Bytes())
	out = appendFLACBlock(out, 6, true, pic.Bytes())
	return out
}

func appendFLACBlock(out []byte, blockType byte, last bool, payload []byte) []byte {
	h := byte(blockType & 0x7f)
	if last {
		h |= 0x80
	}
	out = append(out, h,
		byte(len(payload)>>16),
		byte(len(payload)>>8),
		byte(len(payload)),
	)
	return append(out, payload...)
}

func writeUint32LE(b *bytes.Buffer, n uint32) {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], n)
	b.Write(buf[:])
}

func writeUint32BE(b *bytes.Buffer, n uint32) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], n)
	b.Write(buf[:])
}
