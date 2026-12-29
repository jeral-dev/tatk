package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/discordrpc"
	"github.com/jeral-dev/takt/internal/library"
	"github.com/jeral-dev/takt/internal/source"
)

// PresenceClient es la capacidad mínima de Discord Rich Presence que usa la
// UI. Se inyecta desde main para que las pruebas puedan usar un doble sin IPC.
type PresenceClient interface {
	SetEnabled(enabled bool)
	SetActivity(activity discordrpc.Activity)
	Clear()
	Close() error
}

// settingsDiscordIndex se añade al final de las filas existentes de Ajustes
// (sin tocar settings.go) y se muestra justo antes de Cerrar.
const settingsDiscordIndex = int(settingsCount)

var settingsOrder = []int{
	int(settingsTheme),
	int(settingsVolume),
	int(settingsLibrary),
	int(settingsYTMusic),
	int(settingsExtractor),
	int(settingsFFmpeg),
	int(settingsClearCache),
	int(settingsReload),
	int(settingsSave),
	settingsDiscordIndex,
	int(settingsClose),
}

// DiscordRPCEnabled devuelve el valor persistido de la presencia de Discord.
func (m *Model) DiscordRPCEnabled() bool {
	return m.cfg.DiscordRPCEnabled
}

func (m *Model) openSettingsExtended() {
	m.settingsDiscord = m.cfg.DiscordRPCEnabled
	m.settingsDiscordSession = true
	m.openSettings()
}

func (m *Model) closeSettingsExtended() {
	m.settingsDiscord = m.cfg.DiscordRPCEnabled
	m.settingsDiscordSession = false
	m.closeSettings()
}

func (m *Model) syncDiscordSettingsDraft() {
	if m.settingsOpen {
		if !m.settingsDiscordSession {
			m.settingsDiscord = m.cfg.DiscordRPCEnabled
			m.settingsDiscordSession = true
		}
		return
	}
	m.settingsDiscordSession = false
	m.settingsDiscord = m.cfg.DiscordRPCEnabled
}

func (m *Model) toggleSettingsDiscord() {
	m.syncDiscordSettingsDraft()
	m.settingsDiscord = !m.settingsDiscord
	m.settingsCursor = settingsDiscordIndex
	state := "desactivado"
	if m.settingsDiscord {
		state = "activado"
	}
	m.setInfo("Discord Rich Presence " + state + " · pulsa Guardar y aplicar")
}

func (m *Model) settingsDiscordLabel() string {
	if m.settingsDiscord {
		return "Activado"
	}
	return "Desactivado"
}

func (m *Model) settingsRowPlainExtended(index, width int) string {
	if width <= 0 {
		return ""
	}
	if index == settingsDiscordIndex {
		marker := "  "
		if m.settingsCursor == index {
			marker = "▸ "
		}
		return rowWithSuffix(marker, "Discord Rich Presence",
			"◀ "+m.settingsDiscordLabel()+" ▶", width)
	}
	return m.settingsRowPlain(index, width)
}

func (m *Model) settingsOrderPos(index int) int {
	for i, idx := range settingsOrder {
		if idx == index {
			return i
		}
	}
	return 0
}

func (m *Model) moveSettingsCursorExtended(delta int) {
	m.syncDiscordSettingsDraft()
	n := len(settingsOrder)
	if n == 0 {
		return
	}
	pos := m.settingsOrderPos(m.settingsCursor)
	pos = (pos + delta + n) % n
	m.settingsCursor = settingsOrder[pos]
}

func (m *Model) registerSettingsRowHitsExtended(x, y, width, listH int) {
	if width <= 0 || listH <= 0 {
		return
	}
	curPos := m.settingsOrderPos(m.settingsCursor)
	start, end := windowRange(curPos, len(settingsOrder), listH)
	for pos := start; pos < end; pos++ {
		row := y + (pos - start)
		idx := settingsOrder[pos]
		if idx == settingsDiscordIndex {
			m.addHit(hitSettingsDiscord, x, row, width, 1, idx)
			continue
		}
		m.addHit(hitSettingsRow, x, row, width, 1, idx)
		if settingsItem(idx) == settingsVolume && width >= 4 {
			half := width / 2
			m.addHit(hitSettingsVolumeMinus, x, row, half, 1, idx)
			m.addHit(hitSettingsVolumePlus, x+half, row, width-half, 1, idx)
		}
	}
}

// renderSettingsPanelExtended replica el panel de Ajustes añadiendo la fila
// de Discord Rich Presence sin modificar settings.go.
func (m *Model) renderSettingsPanelExtended(width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	m.syncDiscordSettingsDraft()
	border := styleBorderFocused
	titleStyle := styleTitleFocused
	lines := make([]string, 0, height)
	lines = append(lines, fitWidth(boxTopLine(width, "⚙ Ajustes", border, titleStyle), width))
	if height == 1 {
		return lines
	}
	innerH := maxInt(0, height-2)
	innerW := maxInt(0, width-2)
	listH, hintH, warnH := m.settingsPaneDims(innerW, height)
	guide := visibleGuideLines(m.settingsGuideLines(innerW), hintH, m.settingsHintText())

	if listH > 0 {
		curPos := m.settingsOrderPos(m.settingsCursor)
		start, end := windowRange(curPos, len(settingsOrder), listH)
		for i := 0; i < listH; i++ {
			var content string
			pos := start + i
			if pos < end {
				idx := settingsOrder[pos]
				content = renderRowContent(innerW, rowKind{
					text:     m.settingsRowPlainExtended(idx, innerW),
					selected: idx == m.settingsCursor,
				}, true)
			} else {
				content = strings.Repeat(" ", innerW)
			}
			lines = append(lines, fitWidth(boxMidLine(width, content, border), width))
		}
	}
	if warnH > 0 {
		content := styleError.Render(clipText(m.settingsWarningLine(), innerW))
		lines = append(lines, fitWidth(boxMidLine(width, content, border), width))
	}
	for i := 0; i < hintH; i++ {
		text := ""
		if i < len(guide) {
			text = guide[i]
		}
		content := styleHint.Render(clipText(text, innerW))
		lines = append(lines, fitWidth(boxMidLine(width, content, border), width))
	}
	for len(lines)-1 < innerH {
		lines = append(lines, fitWidth(boxMidLine(width, "", border), width))
	}
	if height >= 2 {
		lines = append(lines, fitWidth(boxBottomLine(width, border), width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	m.registerSettingsRowHitsExtended(1, 1, innerW, listH)
	return lines
}

func (m *Model) renderMinimalSettingsExtended(put func(int, string), w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	m.syncDiscordSettingsDraft()
	put(0, styleTitleFocused.Render(clipText("AJUSTES", w)))
	if h <= 1 {
		return
	}
	listH := h - 1
	hintRow := -1
	warnRow := -1
	if h >= 4 {
		hintRow = h - 1
		listH--
	}
	if len(m.themeWarnings) > 0 && h >= 6 {
		warnRow = hintRow - 1
		listH--
	}
	if listH < 1 {
		listH = 1
	}
	curPos := m.settingsOrderPos(m.settingsCursor)
	start, end := windowRange(curPos, len(settingsOrder), listH)
	row := 1
	for pos := start; pos < end && row < h; pos++ {
		idx := settingsOrder[pos]
		put(row, renderRowContent(w, rowKind{
			text:     m.settingsRowPlainExtended(idx, w),
			selected: idx == m.settingsCursor,
		}, true))
		row++
	}
	m.registerSettingsRowHitsExtended(0, 1, w, listH)
	if warnRow >= 1 && warnRow < h {
		put(warnRow, styleError.Render(clipText(m.settingsWarningLine(), w)))
	}
	if hintRow >= 1 && hintRow < h {
		put(hintRow, styleHint.Render(clipText(m.settingsHintText(), w)))
	}
}

func (m *Model) handleSettingsKeyExtended(msg tea.KeyPressMsg, key string) tea.Cmd {
	m.syncDiscordSettingsDraft()
	if m.settingsEditingLibrary || m.settingsEditingExtractor || m.settingsEditingFFmpeg {
		return m.handleSettingsKey(msg, key)
	}
	switch key {
	case "esc":
		m.closeSettingsExtended()
		return nil
	case "up", "k":
		m.moveSettingsCursorExtended(-1)
		return nil
	case "down", "j":
		m.moveSettingsCursorExtended(1)
		return nil
	case "home", "g":
		m.settingsCursor = settingsOrder[0]
		return nil
	case "end", "G":
		m.settingsCursor = settingsOrder[len(settingsOrder)-1]
		return nil
	case "left", "h", "right", "l":
		if m.settingsCursor == settingsDiscordIndex {
			m.toggleSettingsDiscord()
			return nil
		}
		return m.handleSettingsKey(msg, key)
	case "enter":
		if m.settingsCursor == settingsDiscordIndex {
			m.toggleSettingsDiscord()
			return nil
		}
		if m.settingsCursor == int(settingsSave) {
			return m.saveSettingsExtended()
		}
		cmd := m.handleSettingsKey(msg, key)
		if !m.settingsOpen {
			m.closeSettingsExtended()
		}
		return cmd
	case "r":
		was := m.settingsCursor
		if was == settingsDiscordIndex {
			m.settingsCursor = 0
		}
		m.reloadSettingsCatalog()
		if was == settingsDiscordIndex {
			m.settingsCursor = was
		}
		return nil
	default:
		return m.handleSettingsKey(msg, key)
	}
}

func (m *Model) saveSettingsExtended() tea.Cmd {
	m.syncDiscordSettingsDraft()
	prevCfg := m.cfg.DiscordRPCEnabled
	prevDraft := m.settingsDiscord
	m.cfg.DiscordRPCEnabled = m.settingsDiscord
	cmd := m.saveSettings()
	if m.statusErr {
		m.cfg.DiscordRPCEnabled = prevCfg
		m.settingsDiscord = prevDraft
		return cmd
	}
	changed := prevCfg != m.settingsDiscord
	m.applyDiscordEnabled(m.settingsDiscord)
	if changed {
		if m.settingsDiscord {
			m.status += " · Discord Rich Presence activado"
		} else {
			m.status += " · Discord Rich Presence desactivado"
		}
	}
	return cmd
}

// --- Presencia en Discord ---

func (m *Model) resetPresence() {
	m.presenceActive = false
	m.presenceSig = ""
	m.presenceTrackKey = ""
	m.presenceStartMs = 0
	m.presenceEndMs = 0
	m.presencePos = 0
	m.presenceAt = time.Time{}
}

func (m *Model) applyDiscordEnabled(enabled bool) {
	m.cfg.DiscordRPCEnabled = enabled
	if m.presenceActive {
		m.presence.Clear()
	}
	m.resetPresence()
	if m.presence == nil {
		return
	}
	m.presence.SetEnabled(enabled)
	if enabled {
		m.syncPresence(time.Now())
	}
}

func (m *Model) rememberRemoteRefs(msg remoteResolveMsg) {
	if m.presenceRefs == nil {
		m.presenceRefs = make(map[string]source.TrackRef)
	}
	store := func(ref source.TrackRef) {
		id := trackFromRef(ref).ID
		if id != "" {
			m.presenceRefs[id] = ref
		}
	}
	if msg.ref.ID != "" || msg.ref.Title != "" {
		store(msg.ref)
	}
	for _, ref := range msg.playlistRefs {
		store(ref)
	}
}

func (m *Model) presenceRefForTrack(track library.Track) (source.TrackRef, bool) {
	if ref, ok := m.presenceRefs[strings.TrimSpace(track.ID)]; ok {
		return ref, true
	}
	return m.remoteRefForTrack(track)
}

func presenceHTTPSURL(artURL string) string {
	artURL = strings.TrimSpace(artURL)
	if strings.HasPrefix(strings.ToLower(artURL), "https://") && len(artURL) > len("https://") {
		return artURL
	}
	return ""
}

func (m *Model) syncPresence(now time.Time) {
	if m.presence == nil {
		return
	}
	if !m.cfg.DiscordRPCEnabled {
		if m.presenceActive {
			m.presence.Clear()
			m.resetPresence()
		}
		return
	}
	snap := m.snap
	if !snap.HasTrack || snap.State != audio.StatePlaying {
		if m.presenceActive {
			m.presence.Clear()
			m.resetPresence()
		}
		return
	}

	key := strings.TrimSpace(snap.Track.ID)
	if key == "" {
		key = strings.TrimSpace(snap.Track.Path)
	}
	if key == "" {
		key = strings.TrimSpace(snap.Track.Title)
	}

	largeImage := discordrpc.TaktLogoAsset
	smallImage := ""
	if ref, ok := m.presenceRefForTrack(snap.Track); ok {
		if artURL := presenceHTTPSURL(ref.ArtworkURL); artURL != "" {
			largeImage = artURL
			smallImage = discordrpc.TaktLogoAsset
		}
	}

	duration := snap.Duration
	if duration <= 0 {
		duration = snap.Track.Duration
	}
	if duration < 0 {
		duration = 0
	}

	resync := !m.presenceActive || m.presenceTrackKey != key
	if !resync && !m.presenceAt.IsZero() {
		expected := m.presencePos + now.Sub(m.presenceAt)
		diff := expected - snap.Position
		if diff > 3*time.Second || diff < -3*time.Second {
			resync = true
		}
	}
	startMs := m.presenceStartMs
	if resync {
		pos := snap.Position
		if pos < 0 {
			pos = 0
		}
		startMs = now.UnixMilli() - pos.Milliseconds()
	}
	if startMs < 0 {
		startMs = 0
	}
	var endMs int64
	if duration > 0 {
		endMs = startMs + duration.Milliseconds()
	}

	details := strings.TrimSpace(snap.Track.Title)
	if details == "" {
		details = trackTitle(snap.Track)
	}
	state := strings.TrimSpace(snap.Track.Artist)
	sig := fmt.Sprintf("%s|%s|%s|%s|%s|%d|%d", key, details, state, largeImage, smallImage, startMs, endMs)
	m.presencePos = snap.Position
	m.presenceAt = now
	if m.presenceActive && sig == m.presenceSig {
		return
	}
	m.presence.SetActivity(discordrpc.Activity{
		Details:    details,
		State:      state,
		StartMs:    startMs,
		EndMs:      endMs,
		LargeImage: largeImage,
		SmallImage: smallImage,
	})
	m.presenceActive = true
	m.presenceSig = sig
	m.presenceTrackKey = key
	m.presenceStartMs = startMs
	m.presenceEndMs = endMs
}
