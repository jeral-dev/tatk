package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/audio"
)

type hitKind uint8

const (
	hitAlbumsPanel hitKind = iota
	hitSongsPanel
	hitAlbumSearch
	hitSongSearch
	hitAlbumRow
	hitSongRow
	hitQueuePanel
	hitQueueRow
	hitPrev
	hitPlayPause
	hitNext
	hitProgress
	hitQueueButton
	hitShuffleButton
	hitSettingsButton
	hitSettingsPanel
	hitSettingsRow
	hitSettingsVolumeMinus
	hitSettingsVolumePlus
	hitRemotePanel
	hitRemoteSearch
	hitRemoteRow
	hitStartButton
)

type hitZone struct {
	kind  hitKind
	x, y  int
	w, h  int
	index int
}

type controlSpan struct {
	kind  hitKind
	start int
	width int
}

func (m *Model) resetHits() {
	m.hits = m.hits[:0]
}

func (m *Model) addHit(kind hitKind, x, y, w, h, index int) {
	if w <= 0 || h <= 0 {
		return
	}
	if m.width > 0 {
		if x < 0 {
			w += x
			x = 0
		}
		if x+w > m.width {
			w = m.width - x
		}
	}
	if m.height > 0 {
		if y < 0 {
			h += y
			y = 0
		}
		if y+h > m.height {
			h = m.height - y
		}
	}
	if w <= 0 || h <= 0 || x < 0 || y < 0 {
		return
	}
	m.hits = append(m.hits, hitZone{kind: kind, x: x, y: y, w: w, h: h, index: index})
}

func (m *Model) hitAt(x, y int) (hitZone, bool) {
	for i := len(m.hits) - 1; i >= 0; i-- {
		z := m.hits[i]
		if x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
			return z, true
		}
	}
	return hitZone{}, false
}

func (m *Model) registerPanelHit(kind hitKind, r rect) {
	m.addHit(kind, r.x, r.y, r.w, r.h, 0)
}

func (m *Model) registerRowHits(kind hitKind, r rect, hasSearch bool, cursor, count, topRows int) {
	if count <= 0 || r.empty() {
		return
	}
	listH := panelListRows(r.h, hasSearch) - topRows
	if listH <= 0 {
		return
	}
	start, end := windowRange(cursor, count, listH)
	y0 := r.y + 1
	if hasSearch {
		y0++
	}
	y0 += topRows
	for i := start; i < end; i++ {
		m.addHit(kind, r.x, y0+i-start, r.w, 1, i)
	}
}

func (m *Model) registerSearchHit(kind hitKind, r rect) {
	if r.empty() || panelListRows(r.h, true) <= 0 || r.h < 4 {
		return
	}
	m.addHit(kind, r.x, r.y+1, r.w, 1, 0)
}

func (m *Model) registerControlSpans(spans []controlSpan, ox, oy, avail int) {
	for _, sp := range spans {
		if sp.start < 0 || sp.start >= avail {
			continue
		}
		w := sp.width
		if sp.start+w > avail {
			w = avail - sp.start
		}
		if w > 0 {
			m.addHit(sp.kind, ox+sp.start, oy, w, 1, 0)
		}
	}
}

func (m *Model) focusPanel(f panelFocus) {
	if m.focus != f {
		m.focus = f
		m.clampCursors()
	}
	m.searchActive = false
}

func (m *Model) registerRowClick(z hitZone) bool {
	now := time.Now()
	dbl := !m.lastClickTime.IsZero() &&
		z.kind == m.lastClickKind &&
		z.index == m.lastClickIndex &&
		now.Sub(m.lastClickTime) <= 450*time.Millisecond
	if dbl {
		m.lastClickTime = time.Time{}
		return true
	}
	m.lastClickTime = now
	m.lastClickKind = z.kind
	m.lastClickIndex = z.index
	return false
}

func (m *Model) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	z, ok := m.hitAt(msg.X, msg.Y)
	if !ok {
		return nil
	}
	switch z.kind {
	case hitAlbumsPanel:
		m.focusPanel(focusAlbums)
	case hitSongsPanel:
		m.focusPanel(focusSongs)
	case hitAlbumSearch:
		m.focusPanel(focusAlbums)
		m.searchActive = true
	case hitSongSearch:
		m.focusPanel(focusSongs)
		m.searchActive = true
	case hitAlbumRow:
		m.focusPanel(focusAlbums)
		albums := m.filteredAlbums()
		if len(albums) == 0 {
			return nil
		}
		idx := clampInt(z.index, 0, len(albums)-1)
		if idx != m.albumCursor {
			m.albumCursor = idx
			m.syncAlbumFromCursor()
			m.clampCursors()
		}
		if m.registerRowClick(z) {
			return m.playVisibleSongCmd()
		}
	case hitSongRow:
		m.focusPanel(focusSongs)
		songs := m.visibleSongs()
		if len(songs) == 0 {
			return nil
		}
		m.songCursor = clampInt(z.index, 0, len(songs)-1)
		if m.registerRowClick(z) {
			return m.playVisibleSongCmd()
		}
	case hitQueueRow:
		m.moveQueueTo(z.index)
		if m.registerRowClick(z) {
			return m.playQueueSelectionCmd()
		}
	case hitPrev:
		return m.playerCmd(func(p audio.Player) error { return p.Prev() })
	case hitNext:
		return m.playerCmd(func(p audio.Player) error { return p.Next() })
	case hitPlayPause:
		return m.togglePlaybackCmd()
	case hitQueueButton:
		if m.queueOpen {
			m.queueOpen = false
		} else {
			m.openQueue()
		}
	case hitShuffleButton:
		return m.playerCmd(func(p audio.Player) error { return p.ToggleShuffle() })
	case hitSettingsButton:
		if m.settingsOpen {
			m.closeSettings()
		} else {
			m.openSettings()
		}
	case hitSettingsPanel:
		return nil
	case hitSettingsRow:
		return m.handleSettingsRowClick(z.index)
	case hitSettingsVolumeMinus:
		if m.settingsEditingLibrary || m.settingsEditingExtractor {
			return nil
		}
		m.settingsCursor = clampInt(z.index, 0, int(settingsCount)-1)
		m.adjustSettingsVolume(-volumeStep)
	case hitSettingsVolumePlus:
		if m.settingsEditingLibrary || m.settingsEditingExtractor {
			return nil
		}
		m.settingsCursor = clampInt(z.index, 0, int(settingsCount)-1)
		m.adjustSettingsVolume(volumeStep)
	case hitRemotePanel:
		return nil
	case hitRemoteSearch:
		if m.remoteOpen && m.activeRemote() {
			m.remoteTyping = true
		}
	case hitRemoteRow:
		if !m.remoteOpen || m.remoteResolving {
			return nil
		}
		m.moveRemoteTo(z.index)
		if m.registerRowClick(z) {
			return m.playRemoteSelectionCmd()
		}
	case hitProgress:
		return m.beginSeek(z, msg.X)
	}
	return nil
}

func progressTarget(z hitZone, x int, dur time.Duration) time.Duration {
	if z.w <= 0 || dur <= 0 {
		return 0
	}
	pos := clampInt(x-z.x, 0, z.w-1)
	ratio := (float64(pos) + 0.5) / float64(z.w)
	ratio = clamp01(ratio)
	return time.Duration(ratio * float64(dur))
}

func (m *Model) beginSeek(z hitZone, x int) tea.Cmd {
	snap := m.currentSnapshot()
	if !snap.HasTrack || snap.Duration <= 0 || z.w <= 0 {
		return nil
	}
	target := progressTarget(z, x, snap.Duration)
	delta := target - snap.Position
	m.seekDragging = true
	m.seekZone = z
	m.seekPos = target
	m.snap.Position = target
	if delta == 0 {
		return nil
	}
	return m.playerCmd(func(p audio.Player) error { return p.Seek(delta) })
}

func (m *Model) handleMouseMotion(msg tea.MouseMotionMsg) tea.Cmd {
	if !m.seekDragging || msg.Button != tea.MouseLeft || m.seekZone.w <= 0 {
		return nil
	}
	snap := m.currentSnapshot()
	if !snap.HasTrack || snap.Duration <= 0 {
		return nil
	}
	target := progressTarget(m.seekZone, msg.X, snap.Duration)
	delta := target - m.seekPos
	m.seekPos = target
	m.snap.Position = target
	if delta == 0 {
		return nil
	}
	return m.playerCmd(func(p audio.Player) error { return p.Seek(delta) })
}

func inRect(x, y int, r rect) bool {
	return !r.empty() && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

func (m *Model) handleMouseWheel(msg tea.MouseWheelMsg) tea.Cmd {
	dir := 0
	switch msg.Button {
	case tea.MouseWheelUp:
		dir = -1
	case tea.MouseWheelDown:
		dir = 1
	default:
		return nil
	}
	if m.settingsOpen {
		if !m.settingsEditingLibrary && !m.settingsEditingExtractor {
			m.moveSettingsCursor(dir)
		}
		return nil
	}
	if m.remoteOpen {
		if !m.remoteTyping {
			m.moveRemoteCursor(dir)
		}
		return nil
	}
	l := computeLayout(m.width, m.height, m.focus)
	if l.mode == layoutMinimal {
		if m.queueOpen {
			m.moveQueue(dir)
		} else {
			m.moveFocused(dir)
		}
		return nil
	}
	if l.transportY > 0 && msg.Y >= l.transportY {
		delta := volumeStep
		if dir > 0 {
			delta = -volumeStep
		}
		return m.adjustVolume(delta)
	}
	if m.queueOpen {
		m.moveQueue(dir)
		return nil
	}
	switch {
	case inRect(msg.X, msg.Y, l.albums):
		m.focusPanel(focusAlbums)
		m.moveFocused(dir)
	case inRect(msg.X, msg.Y, l.songs):
		m.focusPanel(focusSongs)
		m.moveFocused(dir)
	default:
		m.moveFocused(dir)
	}
	return nil
}
