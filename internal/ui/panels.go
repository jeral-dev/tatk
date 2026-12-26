package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jeral-dev/takt/internal/library"
)

func (m *Model) renderAlbumsPanel(width, height int) []string {
	focused := m.focus == focusAlbums
	albums := m.filteredAlbums()
	contentW := maxInt(0, width-2)
	listH := panelListRows(height, true)

	var rows []rowKind
	if len(albums) > 0 && listH > 0 && contentW > 0 {
		start, end := windowRange(m.albumCursor, len(albums), listH)
		for i := start; i < end; i++ {
			name := albums[i]
			marker := "  "
			if i == m.albumCursor {
				marker = "▸ "
			}
			count := len(m.albumTracks[name])
			text := rowWithSuffix(marker, name, fmt.Sprintf("(%d)", count), contentW)
			rows = append(rows, rowKind{
				text:     text,
				selected: i == m.albumCursor,
				accent:   m.snap.HasTrack && m.snap.Track.Album == name,
			})
		}
	}

	title := fmt.Sprintf("♪ Albums (%d)", len(albums))
	if m.albumSearch != "" {
		title = fmt.Sprintf("♪ Albums (%d/%d)", len(albums), len(m.albumNames))
	}
	empty := m.emptyLibraryMessage()
	if len(albums) == 0 && len(m.tracks) > 0 {
		empty = "sin resultados"
	}
	search := &searchBox{
		query:       m.albumSearch,
		active:      focused && m.searchActive,
		placeholder: "buscar álbum…",
	}
	return renderListPanel(width, height, title, focused, search, rows, empty)
}

func (m *Model) emptyLibraryMessage() string {
	switch {
	case m.loading:
		return "escaneando biblioteca…"
	case m.scanErr != nil:
		return "error: " + m.scanErr.Error()
	case len(m.tracks) == 0 && m.libraryDir != "":
		return "biblioteca vacía: " + m.libraryDir
	case len(m.tracks) == 0:
		return "biblioteca vacía"
	default:
		return "sin resultados"
	}
}

func (m *Model) renderSongsPanel(width, height int) []string {
	focused := m.focus == focusSongs
	songs := m.visibleSongs()
	contentW := maxInt(0, width-2)
	listH := panelListRows(height, true)

	var rows []rowKind
	if len(songs) > 0 && listH > 0 && contentW > 0 {
		start, end := windowRange(m.songCursor, len(songs), listH)
		for i := start; i < end; i++ {
			t := songs[i]
			marker := "  "
			if i == m.songCursor {
				marker = "▸ "
			}
			flag := " "
			playing := m.isPlayingTrack(t)
			if playing {
				flag = "♪"
			}
			prefix := marker + flag + fmt.Sprintf("%5s", formatTrackDuration(t.Duration)) + " "
			label := t.Title
			if t.Artist != "" {
				label += " — " + t.Artist
			}
			rows = append(rows, rowKind{
				text:     rowWithPrefix(prefix, label, contentW),
				selected: i == m.songCursor,
				accent:   playing,
			})
		}
	}

	total := len(m.albumTracks[m.selectedAlbum])
	title := "♫ Songs"
	switch {
	case m.selectedAlbum == "":
		title = "♫ Songs"
	case m.songSearch != "":
		title = fmt.Sprintf("♫ Songs (%d/%d) · %s", len(songs), total, m.selectedAlbum)
	default:
		title = fmt.Sprintf("♫ Songs (%d) · %s", len(songs), m.selectedAlbum)
	}

	empty := "sin canciones"
	switch {
	case m.loading && len(m.tracks) == 0:
		empty = "cargando biblioteca…"
	case m.scanErr != nil && len(m.tracks) == 0:
		empty = "biblioteca no disponible"
	case len(m.tracks) == 0:
		empty = "biblioteca vacía"
	case m.selectedAlbum == "":
		empty = "selecciona un álbum"
	case m.songSearch != "":
		empty = "sin resultados"
	}
	search := &searchBox{
		query:       m.songSearch,
		active:      focused && m.searchActive,
		placeholder: "buscar canción…",
	}
	return renderListPanel(width, height, title, focused, search, rows, empty)
}

func (m *Model) renderLyricsPanel(width, height int) []string {
	contentW := maxInt(0, width-2)
	innerH := maxInt(0, height-2)

	track, hasTrack := m.artworkTrack()
	lyrics := ""
	if hasTrack {
		lyrics = track.Lyrics
		if m.snap.HasTrack {
			lyrics = m.snap.Track.Lyrics
		}
	}

	var content []string
	if strings.TrimSpace(lyrics) != "" && contentW > 1 && innerH > 0 {
		wrapped := wrapLyrics(lyrics, contentW-1)
		for i := 0; i < innerH && i < len(wrapped); i++ {
			line := strings.TrimRight(wrapped[i], " ")
			content = append(content, styleLyrics.Render(" "+line))
		}
	}

	title := "♫ Lyrics"
	if hasTrack {
		title = "♫ Lyrics · " + trackTitle(track)
	}
	empty := "sin letra"
	if !hasTrack {
		empty = "sin pista"
	}
	return renderSimplePanel(width, height, title, false, content, empty)
}

func (m *Model) renderQueuePanel(width, height int) []string {
	queue := m.snap.Queue
	title := "≡ Queue (0)"
	if len(queue) > 0 {
		pos := m.snap.QueueIndex + 1
		if pos < 0 {
			pos = 0
		}
		if pos > len(queue) {
			pos = len(queue)
		}
		title = fmt.Sprintf("≡ Queue (%d/%d)", pos, len(queue))
	}
	if m.snap.Shuffle {
		title += " · Shuffle ON"
	}

	contentW := maxInt(0, width-2)
	listH := panelListRows(height, false)
	var rows []rowKind
	if len(queue) > 0 && listH > 0 && contentW > 0 {
		start, end := windowRange(m.queueCursor, len(queue), listH)
		digits := len(strconv.Itoa(len(queue)))
		if digits < 2 {
			digits = 2
		}
		for i := start; i < end; i++ {
			t := queue[i]
			marker := "  "
			if i == m.queueCursor {
				marker = "▸ "
			}
			flag := " "
			playing := i == m.snap.QueueIndex
			if playing {
				flag = "♪"
			}
			prefix := marker + fmt.Sprintf("%*d", digits, i+1) + " " + flag + " " +
				fmt.Sprintf("%5s", formatTrackDuration(t.Duration)) + " "
			label := t.Title
			if t.Artist != "" {
				label += " — " + t.Artist
			}
			rows = append(rows, rowKind{
				text:     rowWithPrefix(prefix, label, contentW),
				selected: i == m.queueCursor,
				accent:   playing,
			})
		}
	}
	return renderListPanel(width, height, title, true, nil, rows, "cola vacía · pulsa Enter en una canción")
}

func trackTitle(t library.Track) string {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = "Sin título"
	}
	if artist := strings.TrimSpace(t.Artist); artist != "" {
		return title + " — " + artist
	}
	return title
}
