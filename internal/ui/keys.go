package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/library"
)

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.settingsOpen {
		return m.handleSettingsKeyExtended(msg, key)
	}
	if m.queueOpen {
		return m.handleQueueKey(key)
	}
	if m.remoteOpen {
		return m.handleRemoteKey(msg, key)
	}
	if m.searchActive {
		return m.handleSearchKey(msg, key)
	}
	switch key {
	case "tab", "shift+tab":
		m.toggleFocus()
	case "/":
		m.searchActive = true
	case "esc":
		m.clearFocusedSearch()
		m.clampCursors()
	case "up", "k":
		m.moveFocused(-1)
	case "down", "j":
		m.moveFocused(1)
	case "pgup":
		m.pageFocused(-1)
	case "pgdown":
		m.pageFocused(1)
	case "home", "g":
		m.jumpFocused(false)
	case "end", "G":
		m.jumpFocused(true)
	case "enter":
		return m.playVisibleSongCmd()
	case "space":
		return m.togglePlaybackCmd()
	case "n", "]":
		return m.playerCmd(func(p audio.Player) error { return p.Next() })
	case "b", "[":
		return m.playerCmd(func(p audio.Player) error { return p.Prev() })
	case "left", ",":
		return m.playerCmd(func(p audio.Player) error { return p.Seek(-seekStep) })
	case "right", ".":
		return m.playerCmd(func(p audio.Player) error { return p.Seek(seekStep) })
	case "-", "_", "minus":
		return m.adjustVolume(-volumeStep)
	case "+", "=", "plus", "equal":
		return m.adjustVolume(volumeStep)
	case "s":
		return m.playerCmd(func(p audio.Player) error { return p.ToggleShuffle() })
	case "l":
		return m.toggleRepeatOneCmd()
	case "y":
		m.openRemoteSearch()
	case "v":
		m.openFavoritesView()
	case "d":
		return m.downloadSelectedRemoteCmd()
	case "f":
		m.toggleFavoriteSelected()
	case "r":
		return m.startLocalReload()
	case "q":
		m.openQueue()
	case "o":
		m.openSettingsExtended()
	}
	return nil
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	switch key {
	case "esc":
		m.searchActive = false
		m.clearFocusedSearch()
		m.clampCursors()
		return nil
	case "enter":
		m.searchActive = false
		return nil
	case "tab", "shift+tab":
		m.searchActive = false
		m.toggleFocus()
		return nil
	case "backspace":
		m.backspaceSearch()
		return nil
	case "ctrl+u":
		m.clearFocusedSearch()
		m.clampCursors()
		return nil
	case "up":
		m.moveFocused(-1)
		return nil
	case "down":
		m.moveFocused(1)
		return nil
	case "pgup":
		m.pageFocused(-1)
		return nil
	case "pgdown":
		m.pageFocused(1)
		return nil
	case "home":
		m.jumpFocused(false)
		return nil
	case "end":
		m.jumpFocused(true)
		return nil
	}
	text := msg.Key().Text
	if text == "" && key == "space" {
		text = " "
	}
	if text != "" && msg.Key().Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta) == 0 {
		text = strings.ReplaceAll(text, "\n", " ")
		text = strings.ReplaceAll(text, "\r", "")
		if text != "" {
			m.appendSearch(text)
		}
	}
	return nil
}

func (m *Model) handleQueueKey(key string) tea.Cmd {
	m.refreshSnapshot()
	switch key {
	case "esc", "q":
		m.queueOpen = false
	case "up", "k":
		m.moveQueue(-1)
	case "down", "j":
		m.moveQueue(1)
	case "pgup":
		m.moveQueue(-m.queuePageSize())
	case "pgdown":
		m.moveQueue(m.queuePageSize())
	case "home", "g":
		m.moveQueueTo(0)
	case "end", "G":
		m.moveQueueTo(len(m.snap.Queue) - 1)
	case "enter":
		return m.playQueueSelectionCmd()
	case "s":
		return m.playerCmd(func(p audio.Player) error { return p.ToggleShuffle() })
	case "l":
		return m.toggleRepeatOneCmd()
	case "v":
		m.openFavoritesView()
	}
	return nil
}

func (m *Model) toggleFocus() {
	if m.focus == focusAlbums {
		m.focus = focusSongs
	} else {
		m.focus = focusAlbums
	}
	m.searchActive = false
	m.clampCursors()
}

func (m *Model) moveFocused(delta int) {
	if m.focus == focusAlbums {
		albums := m.filteredAlbums()
		if len(albums) == 0 {
			return
		}
		m.albumCursor = clampInt(m.albumCursor+delta, 0, len(albums)-1)
		m.syncAlbumFromCursor()
		m.clampCursors()
		return
	}
	songs := m.visibleSongs()
	if len(songs) == 0 {
		return
	}
	m.songCursor = clampInt(m.songCursor+delta, 0, len(songs)-1)
}

func (m *Model) pageFocused(dir int) {
	page := m.listPageSize()
	if page < 1 {
		page = 1
	}
	m.moveFocused(dir * page)
}

func (m *Model) jumpFocused(toEnd bool) {
	if m.focus == focusAlbums {
		albums := m.filteredAlbums()
		if len(albums) == 0 {
			return
		}
		if toEnd {
			m.albumCursor = len(albums) - 1
		} else {
			m.albumCursor = 0
		}
		m.syncAlbumFromCursor()
		m.clampCursors()
		return
	}
	songs := m.visibleSongs()
	if len(songs) == 0 {
		return
	}
	if toEnd {
		m.songCursor = len(songs) - 1
	} else {
		m.songCursor = 0
	}
}

func (m *Model) listPageSize() int {
	l := computeLayout(m.width, m.height, m.focus)
	if l.mode == layoutMinimal {
		if l.height >= 4 {
			return l.height - 3
		}
		return 1
	}
	var h int
	switch {
	case m.focus == focusAlbums && !l.albums.empty():
		h = l.albums.h
	case m.focus == focusSongs && !l.songs.empty():
		h = l.songs.h
	default:
		return 8
	}
	rows := panelListRows(h, true)
	if rows < 1 {
		rows = 1
	}
	return rows
}

func (m *Model) queuePageSize() int {
	l := computeLayout(m.width, m.height, m.focus)
	if l.mode == layoutMinimal {
		return maxInt(1, l.height-1)
	}
	rows := panelListRows(l.transportY, false)
	if rows < 1 {
		rows = 1
	}
	return rows
}

func (m *Model) refreshSnapshot() {
	if m.player != nil {
		m.snap = m.player.Snapshot()
	}
	m.clampCursors()
}

func (m *Model) openQueue() {
	m.refreshSnapshot()
	m.queueOpen = true
	m.searchActive = false
	n := len(m.snap.Queue)
	if n == 0 {
		m.queueCursor = 0
		return
	}
	idx := m.snap.QueueIndex
	if idx < 0 || idx >= n {
		idx = 0
	}
	m.queueCursor = idx
}

func (m *Model) moveQueue(delta int) {
	if len(m.snap.Queue) == 0 {
		m.queueCursor = 0
		return
	}
	m.queueCursor = clampInt(m.queueCursor+delta, 0, len(m.snap.Queue)-1)
}

func (m *Model) moveQueueTo(pos int) {
	if len(m.snap.Queue) == 0 {
		m.queueCursor = 0
		return
	}
	m.queueCursor = clampInt(pos, 0, len(m.snap.Queue)-1)
}

func (m *Model) appendSearch(text string) {
	if m.focus == focusAlbums {
		m.albumSearch += text
		m.albumCursor = 0
		m.syncAlbumFromCursor()
	} else {
		m.songSearch += text
		m.songCursor = 0
	}
	m.clampCursors()
}

func (m *Model) backspaceSearch() {
	if m.focus == focusAlbums {
		m.albumSearch = removeLastRune(m.albumSearch)
		m.albumCursor = 0
		m.syncAlbumFromCursor()
	} else {
		m.songSearch = removeLastRune(m.songSearch)
		m.songCursor = 0
	}
	m.clampCursors()
}

func (m *Model) clearFocusedSearch() {
	if m.focus == focusAlbums {
		m.albumSearch = ""
		m.albumCursor = 0
		m.syncAlbumFromCursor()
	} else {
		m.songSearch = ""
		m.songCursor = 0
	}
}

func removeLastRune(s string) string {
	if s == "" {
		return s
	}
	_, size := utf8.DecodeLastRuneInString(s)
	if size <= 0 {
		return ""
	}
	return s[:len(s)-size]
}

func (m *Model) playVisibleSongCmd() tea.Cmd {
	if m.player == nil {
		return nil
	}
	songs := m.visibleSongs()
	if len(songs) == 0 {
		if len(m.tracks) == 0 {
			m.setInfo("biblioteca vacía")
		} else {
			m.setInfo("sin canciones para reproducir")
		}
		return nil
	}
	idx := clampInt(m.songCursor, 0, len(songs)-1)
	m.songCursor = idx
	return playTrackCmd(m.player, songs, songs[idx], true)
}

func (m *Model) togglePlaybackCmd() tea.Cmd {
	if m.player == nil {
		return nil
	}
	cur := m.currentSnapshot()
	if cur.State == audio.StateStopped && !cur.HasTrack {
		return m.playVisibleSongCmd()
	}
	return m.playerCmd(func(p audio.Player) error { return p.Toggle() })
}

func (m *Model) playQueueSelectionCmd() tea.Cmd {
	if m.player == nil {
		return nil
	}
	m.refreshSnapshot()
	queue := m.snap.Queue
	if len(queue) == 0 {
		m.setInfo("cola vacía")
		return nil
	}
	idx := clampInt(m.queueCursor, 0, len(queue)-1)
	track := queue[idx]
	m.queueOpen = false
	return playTrackCmd(m.player, queue, track, false)
}

func (m *Model) playerCmd(fn func(audio.Player) error) tea.Cmd {
	if m.player == nil {
		return nil
	}
	p := m.player
	return func() tea.Msg {
		if err := fn(p); err != nil {
			return playerErrMsg{err: err}
		}
		return nil
	}
}

func playTrackCmd(p audio.Player, queue []library.Track, track library.Track, setQueue bool) tea.Cmd {
	q := append([]library.Track(nil), queue...)
	return func() tea.Msg {
		if setQueue {
			if err := p.SetQueue(q); err != nil {
				return playerErrMsg{err: err}
			}
		}
		if err := p.Play(context.Background(), track); err != nil {
			return playerErrMsg{err: err}
		}
		return nil
	}
}

func (m *Model) adjustVolume(delta float64) tea.Cmd {
	m.volume = clamp01(m.volume + delta)
	m.volume = math.Round(m.volume*100) / 100
	m.setInfo(fmt.Sprintf("Volumen %d%%", int(math.Round(m.volume*100))))
	if m.player == nil {
		return nil
	}
	p := m.player
	v := m.volume
	return func() tea.Msg {
		if err := p.SetVolume(v); err != nil {
			return playerErrMsg{err: err}
		}
		return nil
	}
}
