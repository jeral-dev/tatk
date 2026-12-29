package ui

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/audio"
	"github.com/jeral-dev/takt/internal/binaries"
	"github.com/jeral-dev/takt/internal/config"
)

// resolveSettingsBinary se inyecta en tests de UI para simular binarios
// detectados o ausentes sin depender del PATH de la máquina.
var resolveSettingsBinary = binaries.ResolveBinary

type settingsItem int

const (
	settingsTheme settingsItem = iota
	settingsVolume
	settingsLibrary
	settingsYTMusic
	settingsExtractor
	settingsFFmpeg
	settingsClearCache
	settingsReload
	settingsSave
	settingsClose
	settingsCount
)

const settingsHint = "Ajustes: ↑/↓ mover · ←/→ cambiar · Enter activar/editar · r recargar · Esc cerrar · clic"
const settingsEditHint = "Escribe la ruta de la carpeta · Enter confirmar · Esc cancelar · Ctrl+U limpiar"
const settingsExtractorEditHint = "Escribe el comando extractor (ej. yt-dlp) · Enter confirmar · Esc cancelar · Ctrl+U limpiar"
const settingsFFmpegEditHint = "Escribe la ruta o comando de ffmpeg (vacío = automático) · Enter confirmar · Esc cancelar · Ctrl+U limpiar"

var settingsGuideSegments = []string{
	"Espacio:play/pausa",
	"Tab:panel",
	"Enter:play",
	"n/b:pista",
	"←/→:±5s",
	"-/+:vol",
	"s:shuffle",
	"/:buscar",
	"y:YT Music",
	"q:cola",
	"o:ajustes",
	"ratón:clic/doble clic/rueda",
	"ctrl+c:salir",
}

// wrapHintSegments empaqueta la guía de controles en líneas del ancho dado.
func wrapHintSegments(segments []string, width int) []string {
	if width <= 0 {
		return nil
	}
	lines := make([]string, 0, len(segments))
	current := ""
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		if current == "" {
			current = seg
			continue
		}
		if ansi.StringWidth(current)+3+ansi.StringWidth(seg) <= width {
			current += " · " + seg
			continue
		}
		lines = append(lines, current)
		current = seg
	}
	if current != "" {
		lines = append(lines, current)
	}
	for i := range lines {
		if ansi.StringWidth(lines[i]) > width {
			lines[i] = clipText(lines[i], width)
		}
	}
	return lines
}

func (m *Model) loadThemeCatalog(announce bool) {
	var themes []config.Theme
	var warnings []string
	var err error
	if m.addonsDir != "" {
		themes, warnings, err = config.LoadThemesFrom(m.addonsDir)
	} else {
		themes, warnings, err = config.LoadThemes()
	}
	if err != nil && len(warnings) == 0 {
		warnings = append(warnings, err.Error())
	}
	if len(themes) == 0 {
		themes = []config.Theme{config.BuiltinTheme()}
	}
	m.themes = themes

	warned := make(map[string]bool)
	warnTheme := func(id, message string) {
		if id == "" || id == config.DefaultTheme || warned[id] {
			return
		}
		warned[id] = true
		warnings = append(warnings, fmt.Sprintf(message, id))
	}

	if m.cfg.Theme == "" {
		m.cfg.Theme = config.DefaultTheme
	}
	if _, ok := config.FindTheme(m.themes, m.cfg.Theme); !ok {
		old := m.cfg.Theme
		m.cfg.Theme = config.DefaultTheme
		warnTheme(old, "tema %q no encontrado; usando default")
	}
	if m.settingsTheme == "" {
		m.settingsTheme = m.cfg.Theme
	}
	if _, ok := config.FindTheme(m.themes, m.settingsTheme); !ok {
		old := m.settingsTheme
		m.settingsTheme = config.DefaultTheme
		warnTheme(old, "tema %q no disponible; usando default")
	}

	m.themeWarnings = warnings
	applyTheme(m.themeForID(m.settingsTheme))
	if len(warnings) > 0 {
		m.setWarning(strings.Join(warnings, " · "))
	} else if announce {
		addons := maxInt(0, len(m.themes)-1)
		m.setInfo(fmt.Sprintf("addons/ recargado · %d tema(s) JSON", addons))
	}
}

func (m *Model) themeForID(id string) config.Theme {
	if t, ok := config.FindTheme(m.themes, id); ok {
		return t
	}
	if t, ok := config.FindTheme(m.themes, config.DefaultTheme); ok {
		return t
	}
	return config.BuiltinTheme()
}

func (m *Model) openSettings() {
	if m.menuOpen {
		return
	}
	m.refreshSnapshot()
	m.queueOpen = false
	m.searchActive = false
	m.settingsOpen = true
	m.settingsCursor = 0
	m.settingsTheme = m.cfg.Theme
	if m.settingsTheme == "" {
		m.settingsTheme = config.DefaultTheme
	}
	if _, ok := config.FindTheme(m.themes, m.settingsTheme); !ok {
		m.settingsTheme = config.DefaultTheme
	}
	m.settingsVolume = clamp01(m.volume)
	m.settingsVolume = math.Round(m.settingsVolume*100) / 100
	m.settingsLibrary = m.cfg.LibraryDir
	m.settingsLibraryInput = ""
	m.settingsEditingLibrary = false
	m.settingsYTMusic = m.cfg.YTMusicEnabled
	m.settingsExtractor = m.effectiveExtractor()
	m.settingsExtractorInput = ""
	m.settingsEditingExtractor = false
	m.settingsFFmpeg = strings.TrimSpace(m.cfg.FFmpegPath)
	m.settingsFFmpegInput = ""
	m.settingsEditingFFmpeg = false
	m.refreshSettingsBinaryStatus()
	applyTheme(m.themeForID(m.settingsTheme))
}

func (m *Model) refreshSettingsBinaryStatus() {
	if path, err := resolveSettingsBinary("yt-dlp", m.settingsExtractor); err == nil && strings.TrimSpace(path) != "" {
		m.settingsExtractorResolved = path
	} else {
		m.settingsExtractorResolved = "No encontrado"
	}
	if path, err := resolveSettingsBinary("ffmpeg", m.settingsFFmpeg); err == nil && strings.TrimSpace(path) != "" {
		m.settingsFFmpegResolved = path
	} else {
		m.settingsFFmpegResolved = "No encontrado"
	}
}

func (m *Model) closeSettings() {
	m.settingsTheme = m.cfg.Theme
	if m.settingsTheme == "" {
		m.settingsTheme = config.DefaultTheme
	}
	m.settingsVolume = clamp01(m.cfg.Volume)
	m.settingsLibrary = m.cfg.LibraryDir
	m.settingsLibraryInput = ""
	m.settingsEditingLibrary = false
	m.settingsYTMusic = m.cfg.YTMusicEnabled
	m.settingsExtractor = m.effectiveExtractor()
	m.settingsExtractorInput = ""
	m.settingsEditingExtractor = false
	m.settingsFFmpeg = strings.TrimSpace(m.cfg.FFmpegPath)
	m.settingsFFmpegInput = ""
	m.settingsEditingFFmpeg = false
	applyTheme(m.themeForID(m.settingsTheme))
	m.settingsOpen = false
	m.settingsCursor = 0
}

func (m *Model) moveSettingsCursor(delta int) {
	n := int(settingsCount)
	if n <= 0 {
		return
	}
	m.settingsCursor = (m.settingsCursor + delta + n) % n
}

func (m *Model) cycleSettingTheme(dir int) {
	if len(m.themes) == 0 {
		m.themes = []config.Theme{config.BuiltinTheme()}
	}
	n := len(m.themes)
	idx := 0
	for i, t := range m.themes {
		if t.ID == m.settingsTheme {
			idx = i
			break
		}
	}
	idx = ((idx+dir)%n + n) % n
	m.settingsTheme = m.themes[idx].ID
	applyTheme(m.themes[idx])
	t := m.themes[idx]
	if t.ID == config.DefaultTheme {
		m.setInfo("Tema: default (ANSI 256)")
	} else {
		m.setInfo(fmt.Sprintf("Tema: %s · por %s", t.Name, t.Author))
	}
}

func (m *Model) adjustSettingsVolume(delta float64) {
	m.settingsVolume = clamp01(m.settingsVolume + delta)
	m.settingsVolume = math.Round(m.settingsVolume*100) / 100
	m.setInfo(fmt.Sprintf("Volumen por defecto: %d%%", int(math.Round(m.settingsVolume*100))))
}

func (m *Model) beginSettingsLibraryEdit() {
	m.settingsCursor = int(settingsLibrary)
	input := m.settingsLibrary
	if strings.TrimSpace(input) == "" && strings.TrimSpace(m.cfg.LibraryDir) == "" {
		input = m.libraryDir
	}
	m.settingsLibraryInput = input
	m.settingsEditingLibrary = true
	m.setInfo("Editando biblioteca · Enter confirmar · Esc cancelar")
}

func sameLibraryPath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func normalizeLibraryInput(input string) string {
	input = strings.TrimSpace(input)
	input = strings.TrimSpace(strings.Trim(input, `"`))
	return input
}

func (m *Model) cancelSettingsLibraryEdit() {
	m.settingsEditingLibrary = false
	m.settingsLibraryInput = ""
	m.setInfo("Edición de biblioteca cancelada")
}

func (m *Model) confirmSettingsLibraryEdit() {
	raw := normalizeLibraryInput(m.settingsLibraryInput)
	if raw == "" {
		m.settingsLibrary = ""
		m.settingsEditingLibrary = false
		m.settingsLibraryInput = ""
		m.setInfo("Biblioteca predeterminada · pulsa Guardar y aplicar")
		return
	}
	resolved, err := config.ResolveLibraryDir(raw)
	if err != nil {
		m.setError(err)
		return
	}
	if strings.TrimSpace(m.cfg.LibraryDir) == "" && sameLibraryPath(resolved, m.libraryDir) {
		m.settingsLibrary = ""
	} else {
		m.settingsLibrary = resolved
	}
	m.settingsEditingLibrary = false
	m.settingsLibraryInput = ""
	m.setInfo("Biblioteca: " + resolved + " · pulsa Guardar y aplicar")
}

func (m *Model) handleSettingsLibraryInputKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	switch key {
	case "esc":
		m.cancelSettingsLibraryEdit()
		return nil
	case "enter":
		m.confirmSettingsLibraryEdit()
		return nil
	case "backspace":
		m.settingsLibraryInput = removeLastRune(m.settingsLibraryInput)
		return nil
	case "ctrl+u":
		m.settingsLibraryInput = ""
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
			m.settingsLibraryInput += text
		}
	}
	return nil
}

func (m *Model) beginSettingsExtractorEdit() {
	m.settingsCursor = int(settingsExtractor)
	input := strings.TrimSpace(m.settingsExtractor)
	if input == "" {
		input = config.DefaultYTMusicExtractor
	}
	m.settingsExtractorInput = input
	m.settingsEditingExtractor = true
	m.setInfo("Editando extractor de YouTube Music · Enter confirmar · Esc cancelar")
}

func (m *Model) cancelSettingsExtractorEdit() {
	m.settingsEditingExtractor = false
	m.settingsExtractorInput = ""
	m.setInfo("Edición de extractor cancelada")
}

func (m *Model) confirmSettingsExtractorEdit() {
	raw := normalizeLibraryInput(m.settingsExtractorInput)
	if raw == "" {
		raw = config.DefaultYTMusicExtractor
	}
	m.settingsExtractor = raw
	m.settingsEditingExtractor = false
	m.settingsExtractorInput = ""
	m.refreshSettingsBinaryStatus()
	m.setInfo("Extractor: " + raw + " · pulsa Guardar y aplicar")
}

func (m *Model) handleSettingsExtractorInputKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	switch key {
	case "esc":
		m.cancelSettingsExtractorEdit()
		return nil
	case "enter":
		m.confirmSettingsExtractorEdit()
		return nil
	case "backspace":
		m.settingsExtractorInput = removeLastRune(m.settingsExtractorInput)
		return nil
	case "ctrl+u":
		m.settingsExtractorInput = ""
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
			m.settingsExtractorInput += text
		}
	}
	return nil
}

func (m *Model) beginSettingsFFmpegEdit() {
	m.settingsCursor = int(settingsFFmpeg)
	m.settingsFFmpegInput = strings.TrimSpace(m.settingsFFmpeg)
	m.settingsEditingFFmpeg = true
	m.setInfo("Editando ubicación de ffmpeg · Enter confirmar · Esc cancelar")
}

func (m *Model) cancelSettingsFFmpegEdit() {
	m.settingsEditingFFmpeg = false
	m.settingsFFmpegInput = ""
	m.setInfo("Edición de ffmpeg cancelada")
}

func (m *Model) confirmSettingsFFmpegEdit() {
	raw := config.NormalizeBinarySetting(m.settingsFFmpegInput)
	m.settingsFFmpeg = raw
	m.settingsEditingFFmpeg = false
	m.settingsFFmpegInput = ""
	m.refreshSettingsBinaryStatus()
	if raw == "" {
		m.setInfo("ffmpeg: automático · pulsa Guardar y aplicar")
		return
	}
	m.setInfo("ffmpeg: " + raw + " · pulsa Guardar y aplicar")
}

func (m *Model) handleSettingsFFmpegInputKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	switch key {
	case "esc":
		m.cancelSettingsFFmpegEdit()
		return nil
	case "enter":
		m.confirmSettingsFFmpegEdit()
		return nil
	case "backspace":
		m.settingsFFmpegInput = removeLastRune(m.settingsFFmpegInput)
		return nil
	case "ctrl+u":
		m.settingsFFmpegInput = ""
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
			m.settingsFFmpegInput += text
		}
	}
	return nil
}

func (m *Model) toggleSettingsYTMusic() {
	m.settingsYTMusic = !m.settingsYTMusic
	state := "desactivado"
	if m.settingsYTMusic {
		state = "activado"
	}
	m.setInfo("YouTube Music " + state + " · pulsa Guardar y aplicar")
}

func (m *Model) clearRemoteCache() {
	if m.remote == nil && m.remoteFactory != nil {
		m.remote = m.remoteFactory(m.effectiveExtractor(), m.cfg.FFmpegPath)
		m.remoteFFmpegPath = m.cfg.FFmpegPath
	}
	if m.remote == nil {
		m.setError(errors.New("YouTube Music: fuente remota no disponible"))
		return
	}
	if err := m.remote.ClearCache(); err != nil {
		m.setError(err)
		return
	}
	m.remoteArt = make(map[string]string)
	m.artKey = ""
	m.setInfo("Caché de YouTube Music limpiada")
}

func (m *Model) reloadSettingsCatalog() {
	m.settingsCursor = clampInt(m.settingsCursor, 0, int(settingsCount)-1)
	m.refreshSettingsBinaryStatus()
	m.loadThemeCatalog(true)
}

func (m *Model) settingsAdjust(dir int) tea.Cmd {
	switch settingsItem(m.settingsCursor) {
	case settingsTheme:
		m.cycleSettingTheme(dir)
	case settingsVolume:
		m.adjustSettingsVolume(float64(dir) * volumeStep)
	case settingsYTMusic:
		m.toggleSettingsYTMusic()
	}
	return nil
}

func (m *Model) activateSettingsItem() tea.Cmd {
	switch settingsItem(m.settingsCursor) {
	case settingsTheme:
		m.cycleSettingTheme(1)
	case settingsVolume:
		m.adjustSettingsVolume(volumeStep)
	case settingsLibrary:
		m.beginSettingsLibraryEdit()
	case settingsYTMusic:
		m.toggleSettingsYTMusic()
	case settingsExtractor:
		m.beginSettingsExtractorEdit()
	case settingsFFmpeg:
		m.beginSettingsFFmpegEdit()
	case settingsClearCache:
		m.clearRemoteCache()
	case settingsReload:
		m.reloadSettingsCatalog()
	case settingsSave:
		return m.saveSettings()
	case settingsClose:
		m.closeSettings()
	}
	return nil
}

func (m *Model) handleSettingsKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	if m.settingsEditingLibrary {
		return m.handleSettingsLibraryInputKey(msg, key)
	}
	if m.settingsEditingExtractor {
		return m.handleSettingsExtractorInputKey(msg, key)
	}
	if m.settingsEditingFFmpeg {
		return m.handleSettingsFFmpegInputKey(msg, key)
	}
	switch key {
	case "esc":
		m.closeSettings()
	case "up", "k":
		m.moveSettingsCursor(-1)
	case "down", "j":
		m.moveSettingsCursor(1)
	case "home", "g":
		m.settingsCursor = 0
	case "end", "G":
		m.settingsCursor = int(settingsCount) - 1
	case "left", "h":
		return m.settingsAdjust(-1)
	case "right", "l":
		return m.settingsAdjust(1)
	case "enter":
		return m.activateSettingsItem()
	case "-", "_", "minus":
		m.adjustSettingsVolume(-volumeStep)
	case "+", "=", "plus", "equal":
		m.adjustSettingsVolume(volumeStep)
	case "r":
		m.reloadSettingsCatalog()
	}
	return nil
}

func (m *Model) handleSettingsRowClick(index int) tea.Cmd {
	if m.settingsEditingLibrary || m.settingsEditingExtractor || m.settingsEditingFFmpeg {
		return nil
	}
	if index < 0 || index >= int(settingsCount) {
		return nil
	}
	m.settingsCursor = index
	switch settingsItem(index) {
	case settingsTheme:
		m.cycleSettingTheme(1)
	case settingsVolume:
		m.adjustSettingsVolume(volumeStep)
	case settingsLibrary:
		m.beginSettingsLibraryEdit()
	case settingsYTMusic:
		m.toggleSettingsYTMusic()
	case settingsExtractor:
		m.beginSettingsExtractorEdit()
	case settingsFFmpeg:
		m.beginSettingsFFmpegEdit()
	case settingsClearCache:
		m.clearRemoteCache()
	case settingsReload:
		m.reloadSettingsCatalog()
	case settingsSave:
		return m.saveSettings()
	case settingsClose:
		m.closeSettings()
	}
	return nil
}

func (m *Model) saveSettings() tea.Cmd {
	libraryInput := strings.TrimSpace(m.settingsLibrary)
	var resolvedLib string
	var err error
	if libraryInput == "" && strings.TrimSpace(m.cfg.LibraryDir) == "" {
		resolvedLib = m.libraryDir
	} else {
		resolvedLib, err = config.ResolveLibraryDir(libraryInput)
		if err != nil {
			m.setError(err)
			return nil
		}
	}

	cfg := m.cfg
	cfg.Theme = m.settingsTheme
	cfg.Volume = clamp01(m.settingsVolume)
	cfg.LastAlbum = m.SelectedAlbum()
	cfg.LastTrack = m.SelectedTrackID()
	cfg.Shuffle = m.Shuffle()
	cfg.YTMusicEnabled = m.settingsYTMusic
	extractor := config.NormalizeBinarySetting(m.settingsExtractor)
	if extractor == "" {
		extractor = config.DefaultYTMusicExtractor
	}
	cfg.YTMusicExtractor = extractor
	cfg.FFmpegPath = config.NormalizeBinarySetting(m.settingsFFmpeg)
	if cfg.YTMusicCacheTTLSec <= 0 {
		cfg.YTMusicCacheTTLSec = config.DefaultYTMusicCacheTTLSec
	}
	if libraryInput == "" {
		cfg.LibraryDir = ""
	} else if strings.TrimSpace(m.cfg.LibraryDir) == "" && sameLibraryPath(resolvedLib, m.libraryDir) {
		cfg.LibraryDir = ""
	} else {
		cfg.LibraryDir = resolvedLib
	}
	if _, ok := config.FindTheme(m.themes, cfg.Theme); !ok {
		old := cfg.Theme
		cfg.Theme = config.DefaultTheme
		m.themeWarnings = append(m.themeWarnings,
			fmt.Sprintf("tema %q no disponible; usando default", old))
	}
	cfg.Theme = strings.TrimSpace(cfg.Theme)
	if cfg.Theme == "" {
		cfg.Theme = config.DefaultTheme
	}

	if m.configPath != "" {
		err = config.SaveFile(m.configPath, cfg)
	} else {
		err = config.Save(cfg)
	}
	if err != nil {
		m.setError(err)
		return nil
	}

	libraryChanged := !sameLibraryPath(resolvedLib, m.libraryDir)
	previousEnabled := m.cfg.YTMusicEnabled
	previousExtractor := m.effectiveExtractor()
	previousFFmpeg := strings.TrimSpace(m.cfg.FFmpegPath)
	m.cfg = cfg
	m.settingsTheme = cfg.Theme
	m.settingsLibrary = cfg.LibraryDir
	m.settingsLibraryInput = ""
	m.settingsEditingLibrary = false
	m.settingsYTMusic = cfg.YTMusicEnabled
	m.settingsExtractor = cfg.YTMusicExtractor
	m.settingsExtractorInput = ""
	m.settingsEditingExtractor = false
	m.settingsFFmpeg = cfg.FFmpegPath
	m.settingsFFmpegInput = ""
	m.settingsEditingFFmpeg = false
	m.refreshSettingsBinaryStatus()
	remoteChanged := m.remote == nil ||
		m.remote.Extractor() != cfg.YTMusicExtractor ||
		strings.TrimSpace(m.remoteFFmpegPath) != strings.TrimSpace(cfg.FFmpegPath)
	if m.remoteFactory != nil && remoteChanged {
		if cfg.YTMusicEnabled {
			m.remote = m.remoteFactory(cfg.YTMusicExtractor, cfg.FFmpegPath)
			m.remoteFFmpegPath = cfg.FFmpegPath
		} else {
			// Se conserva la instancia actual; al activar se recreará si cambió
			// el extractor o la ruta de ffmpeg.
			if m.remote == nil {
				m.remote = m.remoteFactory(cfg.YTMusicExtractor, cfg.FFmpegPath)
				m.remoteFFmpegPath = cfg.FFmpegPath
			}
		}
	} else if remoteChanged {
		m.remoteFFmpegPath = cfg.FFmpegPath
	}
	if !cfg.YTMusicEnabled {
		m.remoteOpen = false
		m.remoteTyping = false
		m.remoteLoading = false
	}
	m.volume = math.Round(clamp01(cfg.Volume)*100) / 100
	applyTheme(m.themeForID(cfg.Theme))
	msg := fmt.Sprintf("Ajustes guardados · tema %s · volumen %d%%",
		cfg.Theme, int(math.Round(m.volume*100)))
	if libraryChanged {
		msg += " · biblioteca actualizada"
	}
	if cfg.YTMusicEnabled != previousEnabled {
		if cfg.YTMusicEnabled {
			msg += " · YouTube Music activado"
		} else {
			msg += " · YouTube Music desactivado"
		}
	} else if cfg.YTMusicExtractor != previousExtractor {
		msg += " · extractor actualizado"
	} else if strings.TrimSpace(cfg.FFmpegPath) != previousFFmpeg {
		msg += " · ffmpeg actualizado"
	}
	m.setInfo(msg)
	if cfg.YTMusicEnabled && m.remote == nil {
		m.setWarning("YouTube Music activado pero la fuente remota no está disponible")
	}

	var cmds []tea.Cmd
	if m.player != nil {
		p := m.player
		v := m.volume
		cmds = append(cmds, func() tea.Msg {
			if err := p.SetVolume(v); err != nil {
				return playerErrMsg{err: err}
			}
			return nil
		})
	}
	if libraryChanged {
		m.libraryDir = resolvedLib
		m.scanner = m.scannerFactory(resolvedLib)
		m.loading = m.scanner != nil
		m.scanErr = nil
		m.tracks = nil
		m.albumNames = nil
		m.albumTracks = nil
		m.albumSearch = ""
		m.songSearch = ""
		m.selectedAlbum = ""
		m.albumCursor = 0
		m.songCursor = 0
		m.artKey = ""
		m.artLines = nil
		if m.player != nil {
			cmds = append(cmds, m.playerCmd(func(p audio.Player) error { return p.Stop() }))
		}
		if m.scanner != nil {
			cmds = append(cmds, scanCmd(m.scanner))
		}
	}
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	default:
		return tea.Batch(cmds...)
	}
}

func (m *Model) settingsPaneDims(width, height int) (listH, hintH, warnH int) {
	innerH := height - 2
	if innerH <= 0 {
		return 0, 0, 0
	}
	if innerH == 1 {
		return 1, 0, 0
	}
	guide := m.settingsGuideLines(width)
	maxHint := maxInt(1, innerH/3)
	if maxHint > innerH-1 {
		maxHint = innerH - 1
	}
	hintH = minInt(len(guide), maxHint)
	if len(m.themeWarnings) > 0 && innerH >= hintH+2 {
		warnH = 1
	}
	listH = innerH - hintH - warnH
	if listH < 1 {
		listH = 1
		hintH = 0
		warnH = 0
	}
	return listH, hintH, warnH
}

func (m *Model) settingsWarningLine() string {
	if len(m.themeWarnings) == 0 {
		return ""
	}
	text := "! " + m.themeWarnings[0]
	if len(m.themeWarnings) > 1 {
		text += fmt.Sprintf(" (+%d avisos)", len(m.themeWarnings)-1)
	}
	return text
}

func (m *Model) settingsThemeLabel() string {
	t := m.themeForID(m.settingsTheme)
	if t.ID == config.DefaultTheme {
		return config.DefaultTheme
	}
	label := t.Name
	if label == "" {
		label = t.ID
	}
	if !strings.EqualFold(label, t.ID) {
		label += " (" + t.ID + ")"
	}
	return label
}

func (m *Model) settingsLibraryLabel() string {
	if m.settingsEditingLibrary {
		return m.settingsLibraryInput + "▏"
	}
	if dir := strings.TrimSpace(m.settingsLibrary); dir != "" {
		return dir
	}
	if strings.TrimSpace(m.cfg.LibraryDir) == "" && strings.TrimSpace(m.libraryDir) != "" {
		return m.libraryDir + " (predeterminada)"
	}
	return "(predeterminada)"
}

func rowWithTailField(marker, label, value, suffix string, width int) string {
	if width <= 0 {
		return ""
	}
	prefix := marker + label + ": "
	prefixW := ansi.StringWidth(prefix)
	suffixW := ansi.StringWidth(suffix)
	if prefixW+suffixW+1 > width {
		return clipText(prefix+value+suffix, width)
	}
	valueW := width - prefixW - suffixW
	shown := value
	if ansi.StringWidth(shown) > valueW {
		shown = clipTail(shown, valueW)
	}
	pad := valueW - ansi.StringWidth(shown)
	return prefix + shown + strings.Repeat(" ", maxInt(0, pad)) + suffix
}

func (m *Model) settingsLibraryRow(marker string, width int) string {
	suffix := " [Enter editar]"
	if m.settingsEditingLibrary {
		suffix = " [Enter confirmar · Esc cancelar]"
	}
	return rowWithTailField(marker, "Biblioteca", m.settingsLibraryLabel(), suffix, width)
}

func (m *Model) settingsYTMusicLabel() string {
	if m.settingsYTMusic {
		return "Activado"
	}
	return "Desactivado"
}

func (m *Model) settingsBinaryStatusLabel(resolved string) string {
	resolved = strings.TrimSpace(resolved)
	if resolved == "" {
		return "No encontrado"
	}
	return resolved
}

func (m *Model) settingsExtractorLabel() string {
	if m.settingsEditingExtractor {
		return m.settingsExtractorInput + "▏"
	}
	v := strings.TrimSpace(m.settingsExtractor)
	if v == "" {
		v = config.DefaultYTMusicExtractor
	}
	return v + " · " + m.settingsBinaryStatusLabel(m.settingsExtractorResolved)
}

func (m *Model) settingsExtractorRow(marker string, width int) string {
	suffix := " [Enter editar]"
	if m.settingsEditingExtractor {
		suffix = " [Enter confirmar · Esc cancelar]"
	}
	return rowWithTailField(marker, "Extractor", m.settingsExtractorLabel(), suffix, width)
}

func (m *Model) settingsFFmpegLabel() string {
	if m.settingsEditingFFmpeg {
		return m.settingsFFmpegInput + "▏"
	}
	v := strings.TrimSpace(m.settingsFFmpeg)
	if v == "" {
		v = "(automático)"
	}
	return v + " · " + m.settingsBinaryStatusLabel(m.settingsFFmpegResolved)
}

func (m *Model) settingsFFmpegRow(marker string, width int) string {
	suffix := " [Enter editar]"
	if m.settingsEditingFFmpeg {
		suffix = " [Enter confirmar · Esc cancelar]"
	}
	return rowWithTailField(marker, "Ubicación de ffmpeg", m.settingsFFmpegLabel(), suffix, width)
}

func (m *Model) settingsHintText() string {
	if m.settingsEditingLibrary {
		return settingsEditHint
	}
	if m.settingsEditingExtractor {
		return settingsExtractorEditHint
	}
	if m.settingsEditingFFmpeg {
		return settingsFFmpegEditHint
	}
	return settingsHint
}

// settingsGuideLines devuelve la guía completa de controles que vive al pie
// de Ajustes: primero los atajos globales/ratón y al final los de Ajustes.
func (m *Model) settingsGuideLines(width int) []string {
	if m.settingsEditingLibrary {
		return []string{settingsEditHint}
	}
	if m.settingsEditingExtractor {
		return []string{settingsExtractorEditHint}
	}
	if m.settingsEditingFFmpeg {
		return []string{settingsFFmpegEditHint}
	}
	lines := wrapHintSegments(settingsGuideSegments, width)
	return append(lines, settingsHint)
}

// visibleGuideLines recorta la guía para que quepa en hintH filas sin perder
// la ayuda contextual de Ajustes en la última línea.
func visibleGuideLines(guide []string, hintH int, fallback string) []string {
	if hintH <= 0 {
		return nil
	}
	if len(guide) <= hintH {
		return guide
	}
	if hintH == 1 {
		return []string{fallback}
	}
	out := make([]string, 0, hintH)
	out = append(out, guide[:hintH-1]...)
	out = append(out, guide[len(guide)-1])
	return out
}

func (m *Model) settingsRowPlain(index, width int) string {
	if width <= 0 {
		return ""
	}
	marker := "  "
	if settingsItem(index) == settingsItem(m.settingsCursor) {
		marker = "▸ "
	}
	switch settingsItem(index) {
	case settingsTheme:
		return rowWithSuffix(marker, "Tema", "◀ "+m.settingsThemeLabel()+" ▶", width)
	case settingsVolume:
		pct := int(math.Round(m.settingsVolume * 100))
		return rowWithSuffix(marker, "Volumen por defecto",
			fmt.Sprintf("%3d%%  [-/+]", pct), width)
	case settingsLibrary:
		return m.settingsLibraryRow(marker, width)
	case settingsYTMusic:
		return rowWithSuffix(marker, "YouTube Music", "◀ "+m.settingsYTMusicLabel()+" ▶", width)
	case settingsExtractor:
		return m.settingsExtractorRow(marker, width)
	case settingsFFmpeg:
		return m.settingsFFmpegRow(marker, width)
	case settingsClearCache:
		return rowWithSuffix(marker, "Limpiar caché remota", "Enter", width)
	case settingsReload:
		return rowWithSuffix(marker, "Recargar addons/", "Enter", width)
	case settingsSave:
		return rowWithSuffix(marker, "Guardar y aplicar", "Enter", width)
	case settingsClose:
		return rowWithSuffix(marker, "Cerrar", "Esc", width)
	}
	return strings.Repeat(" ", width)
}

func (m *Model) registerSettingsRowHits(x, y, width, listH int) {
	if width <= 0 || listH <= 0 {
		return
	}
	start, end := windowRange(m.settingsCursor, int(settingsCount), listH)
	for i := start; i < end; i++ {
		row := y + (i - start)
		m.addHit(hitSettingsRow, x, row, width, 1, i)
		if settingsItem(i) == settingsVolume && width >= 4 {
			half := width / 2
			m.addHit(hitSettingsVolumeMinus, x, row, half, 1, i)
			m.addHit(hitSettingsVolumePlus, x+half, row, width-half, 1, i)
		}
	}
}

func (m *Model) renderSettingsPanel(width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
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
		start, end := windowRange(m.settingsCursor, int(settingsCount), listH)
		for i := 0; i < listH; i++ {
			var content string
			idx := start + i
			if idx < end {
				content = renderRowContent(innerW, rowKind{
					text:     m.settingsRowPlain(idx, innerW),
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
		// Relleno por si los cálculos de dimensiones cambian en el futuro.
		lines = append(lines, fitWidth(boxMidLine(width, "", border), width))
	}
	if height >= 2 {
		lines = append(lines, fitWidth(boxBottomLine(width, border), width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	m.registerSettingsRowHits(1, 1, innerW, listH)
	return lines
}

func (m *Model) renderMinimalSettings(put func(int, string), w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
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
	start, end := windowRange(m.settingsCursor, int(settingsCount), listH)
	row := 1
	for i := start; i < end && row < h; i++ {
		put(row, renderRowContent(w, rowKind{
			text:     m.settingsRowPlain(i, w),
			selected: i == m.settingsCursor,
		}, true))
		row++
	}
	m.registerSettingsRowHits(0, 1, w, listH)
	if warnRow >= 1 && warnRow < h {
		put(warnRow, styleError.Render(clipText(m.settingsWarningLine(), w)))
	}
	if hintRow >= 1 && hintRow < h {
		put(hintRow, styleHint.Render(clipText(m.settingsHintText(), w)))
	}
}
