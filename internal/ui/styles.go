package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jeral-dev/takt/internal/config"
)

// Paleta sobria en índices ANSI 256: azules apagados, grises y acentos
// cálidos para una lectura más profesional en terminal.
var (
	colorAccent   color.Color // azul acero
	colorAccent2  color.Color // violeta suave
	colorYellow   color.Color // ámbar
	colorGreen    color.Color // verde salvia
	colorRed      color.Color // rojo apagado
	colorBlue     color.Color // azul cielo suave
	colorDim      color.Color
	colorMuted    color.Color
	colorText     color.Color
	colorSelFg    color.Color
	colorSelBg    color.Color // azul pizarra oscuro
	colorBarBg    color.Color
	colorHeaderBg color.Color
	colorBorder   color.Color // azul grisáceo

	// Menú inicial: morado lavanda del logo de referencia y fondo oscuro.
	colorBrandPurple   color.Color
	colorBrandLavender color.Color
	colorMenuBg        color.Color
	colorMenuText      color.Color
	colorMenuMuted     color.Color
)

var (
	styleBrand lipgloss.Style

	styleBorderFocused   lipgloss.Style
	styleBorderBlurred   lipgloss.Style
	styleTransportBorder lipgloss.Style

	styleTitleFocused lipgloss.Style
	styleTitleBlurred lipgloss.Style

	styleHeaderTitle   lipgloss.Style
	styleHeaderSub     lipgloss.Style
	styleHeaderBadge   lipgloss.Style
	styleHeaderDivider lipgloss.Style

	styleArtFrame lipgloss.Style
	styleArtTitle lipgloss.Style
	styleArtLabel lipgloss.Style
	styleArtIcon  lipgloss.Style

	styleNowTitle lipgloss.Style
	styleText     lipgloss.Style
	styleDim      lipgloss.Style
	styleError    lipgloss.Style
	styleInfo     lipgloss.Style
	styleHint     lipgloss.Style
	styleLyrics   lipgloss.Style

	styleRowNormal           lipgloss.Style
	styleRowPlaying          lipgloss.Style
	styleRowSelectedFocused  lipgloss.Style
	styleRowSelectedBlurred  lipgloss.Style
	styleSearchPrompt        lipgloss.Style
	styleSearchPromptBlurred lipgloss.Style
	styleSearchActive        lipgloss.Style
	styleSearchValue         lipgloss.Style
	styleSearchPlaceholder   lipgloss.Style

	styleButton            lipgloss.Style
	styleButtonActive      lipgloss.Style
	styleTransportPlay     lipgloss.Style
	styleTransportPlayLive lipgloss.Style
	styleShuffleOn         lipgloss.Style

	styleStatePlaying lipgloss.Style
	styleStatePaused  lipgloss.Style
	styleStateStopped lipgloss.Style

	stylePercent         lipgloss.Style
	styleProgressPlaying lipgloss.Style
	styleProgressPaused  lipgloss.Style
	styleProgressStopped lipgloss.Style
	styleProgressEmpty   lipgloss.Style

	styleBarLow  lipgloss.Style
	styleBarMid  lipgloss.Style
	styleBarHigh lipgloss.Style

	styleMenuLogo          lipgloss.Style
	styleMenuTitle         lipgloss.Style
	styleMenuTagline       lipgloss.Style
	styleMenuTaglineAccent lipgloss.Style
	styleMenuButton        lipgloss.Style
	styleMenuHint          lipgloss.Style
	styleMenuCredit        lipgloss.Style
	styleMenuCreditMeta    lipgloss.Style
)

type themePalette struct {
	accent, accent2, yellow, green, red, blue string
	dim, muted, text, selFg, selBg            string
	barBg, headerBg, border, darkOnAccent     string
	brandPurple, brandLavender                string
	menuBg, menuText, menuMuted               string
}

func defaultThemePalette() themePalette {
	return themePalette{
		accent: "111", accent2: "141", yellow: "179",
		green: "108", red: "167", blue: "110",
		dim: "245", muted: "240", text: "252",
		selFg: "255", selBg: "24", barBg: "236", headerBg: "235",
		border: "60", darkOnAccent: "16",
		brandPurple: "#9d7cff", brandLavender: "#c9bcff",
		menuBg: "#0f1016", menuText: "#e8e7f0", menuMuted: "#8b8a9b",
	}
}

// paletteForTheme conserva intacta la paleta ANSI 256 para "default" y aplica
// los colores hex de un tema de addons; cualquier valor inválido vuelve a default.
func paletteForTheme(t config.Theme) themePalette {
	if t.ID == "" || t.ID == config.DefaultTheme {
		return defaultThemePalette()
	}
	if !config.ValidHexColor(t.BG) || !config.ValidHexColor(t.FG) ||
		!config.ValidHexColor(t.Accent) || !config.ValidHexColor(t.Secondary) ||
		!config.ValidHexColor(t.Border) {
		return defaultThemePalette()
	}
	p := defaultThemePalette()
	p.accent = strings.ToLower(t.Accent)
	p.accent2 = strings.ToLower(t.Secondary)
	p.blue = p.accent
	p.yellow = p.accent
	p.text = strings.ToLower(t.FG)
	p.selFg = p.text
	p.menuText = p.text
	p.border = strings.ToLower(t.Border)
	p.menuBg = strings.ToLower(t.BG)
	p.barBg = p.menuBg
	p.headerBg = p.menuBg
	p.selBg = p.menuBg
	p.darkOnAccent = p.menuBg
	p.brandPurple = p.accent
	p.brandLavender = p.accent2
	p.menuMuted = p.border
	return p
}

// applyTheme reconstruye todos los estilos globales para aplicar el tema al
// instante. El tema "default" reproduce exactamente la paleta original.
func applyTheme(t config.Theme) {
	p := paletteForTheme(t)
	colorAccent = lipgloss.Color(p.accent)
	colorAccent2 = lipgloss.Color(p.accent2)
	colorYellow = lipgloss.Color(p.yellow)
	colorGreen = lipgloss.Color(p.green)
	colorRed = lipgloss.Color(p.red)
	colorBlue = lipgloss.Color(p.blue)
	colorDim = lipgloss.Color(p.dim)
	colorMuted = lipgloss.Color(p.muted)
	colorText = lipgloss.Color(p.text)
	colorSelFg = lipgloss.Color(p.selFg)
	colorSelBg = lipgloss.Color(p.selBg)
	colorBarBg = lipgloss.Color(p.barBg)
	colorHeaderBg = lipgloss.Color(p.headerBg)
	colorBorder = lipgloss.Color(p.border)
	colorBrandPurple = lipgloss.Color(p.brandPurple)
	colorBrandLavender = lipgloss.Color(p.brandLavender)
	colorMenuBg = lipgloss.Color(p.menuBg)
	colorMenuText = lipgloss.Color(p.menuText)
	colorMenuMuted = lipgloss.Color(p.menuMuted)
	dark := lipgloss.Color(p.darkOnAccent)

	styleBrand = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)

	styleBorderFocused = lipgloss.NewStyle().Foreground(colorAccent)
	styleBorderBlurred = lipgloss.NewStyle().Foreground(colorBorder)
	styleTransportBorder = lipgloss.NewStyle().Foreground(colorBorder)

	styleTitleFocused = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleTitleBlurred = lipgloss.NewStyle().Bold(true).Foreground(colorText)

	styleHeaderTitle = lipgloss.NewStyle().Foreground(colorText)
	styleHeaderSub = lipgloss.NewStyle().Foreground(colorDim)
	styleHeaderBadge = lipgloss.NewStyle().Bold(true).Foreground(colorAccent2)
	styleHeaderDivider = lipgloss.NewStyle().Bold(true).Foreground(colorAccent2)

	styleArtFrame = lipgloss.NewStyle().Foreground(colorBorder)
	styleArtTitle = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleArtLabel = lipgloss.NewStyle().Bold(true).Foreground(colorDim)
	styleArtIcon = lipgloss.NewStyle().Bold(true).Foreground(colorAccent2)

	styleNowTitle = lipgloss.NewStyle().Bold(true).Foreground(colorYellow)
	styleText = lipgloss.NewStyle().Foreground(colorText)
	styleDim = lipgloss.NewStyle().Foreground(colorDim)
	styleError = lipgloss.NewStyle().Bold(true).Foreground(colorRed)
	styleInfo = lipgloss.NewStyle().Foreground(colorYellow)
	styleHint = lipgloss.NewStyle().Foreground(colorMuted)
	styleLyrics = lipgloss.NewStyle().Foreground(colorBlue)

	styleRowNormal = lipgloss.NewStyle().Foreground(colorText)
	styleRowPlaying = lipgloss.NewStyle().Bold(true).Foreground(colorGreen)
	styleRowSelectedFocused = lipgloss.NewStyle().Bold(true).Foreground(colorSelFg).Background(colorSelBg)
	styleRowSelectedBlurred = lipgloss.NewStyle().Foreground(colorText).Background(colorBarBg)
	styleSearchPrompt = lipgloss.NewStyle().Foreground(colorAccent)
	styleSearchPromptBlurred = lipgloss.NewStyle().Foreground(colorDim)
	styleSearchActive = lipgloss.NewStyle().Bold(true).Foreground(colorYellow)
	styleSearchValue = lipgloss.NewStyle().Foreground(colorText)
	styleSearchPlaceholder = lipgloss.NewStyle().Foreground(colorDim)

	styleButton = lipgloss.NewStyle().Bold(true).Foreground(colorText).Background(colorBarBg)
	styleButtonActive = lipgloss.NewStyle().Bold(true).Foreground(colorYellow).Background(colorSelBg)
	styleTransportPlay = lipgloss.NewStyle().Bold(true).Foreground(dark).Background(colorYellow)
	styleTransportPlayLive = lipgloss.NewStyle().Bold(true).Foreground(dark).Background(colorGreen)
	styleShuffleOn = lipgloss.NewStyle().Bold(true).Foreground(dark).Background(colorGreen)

	styleStatePlaying = lipgloss.NewStyle().Bold(true).Foreground(dark).Background(colorGreen)
	styleStatePaused = lipgloss.NewStyle().Bold(true).Foreground(dark).Background(colorYellow)
	styleStateStopped = lipgloss.NewStyle().Bold(true).Foreground(colorDim).Background(colorBarBg)

	stylePercent = lipgloss.NewStyle().Bold(true).Foreground(colorYellow)
	styleProgressPlaying = lipgloss.NewStyle().Foreground(colorAccent)
	styleProgressPaused = lipgloss.NewStyle().Foreground(colorYellow)
	styleProgressStopped = lipgloss.NewStyle().Foreground(colorDim)
	styleProgressEmpty = lipgloss.NewStyle().Foreground(colorMuted)

	styleBarLow = lipgloss.NewStyle().Foreground(colorGreen)
	styleBarMid = lipgloss.NewStyle().Foreground(colorYellow)
	styleBarHigh = lipgloss.NewStyle().Foreground(colorRed)

	styleMenuLogo = lipgloss.NewStyle().Bold(true).Foreground(colorBrandPurple)
	styleMenuTitle = lipgloss.NewStyle().Foreground(colorMenuMuted)
	styleMenuTagline = lipgloss.NewStyle().Foreground(colorMenuText)
	styleMenuTaglineAccent = lipgloss.NewStyle().Foreground(colorBrandLavender)
	styleMenuButton = lipgloss.NewStyle().Bold(true).Foreground(colorMenuBg).Background(colorBrandPurple)
	styleMenuHint = lipgloss.NewStyle().Foreground(colorMenuMuted)
	styleMenuCredit = lipgloss.NewStyle().Foreground(colorMenuText)
	styleMenuCreditMeta = lipgloss.NewStyle().Foreground(colorMenuMuted)
}

func init() {
	applyTheme(config.BuiltinTheme())
}

// fitWidth recorta o rellena una línea (con ANSI) a exactamente width celdas.
func fitWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := ansi.StringWidth(s)
	if w > width {
		s = ansi.Truncate(s, width, "")
		w = ansi.StringWidth(s)
	}
	if w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}

// clipText recorta texto plano a width celdas añadiendo elipsis si hace falta.
func clipText(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if width == 1 {
		return ansi.Truncate(s, 1, "")
	}
	return ansi.Truncate(s, width, "…")
}

// clipTail conserva el final del texto (para el campo de búsqueda).
func clipTail(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := ansi.StringWidth(s)
	if w <= width {
		return s
	}
	return ansi.TruncateLeft(s, w-width, "")
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// wrapLyrics envuelve letras por palabras respetando saltos de línea.
func wrapLyrics(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "")
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		out = append(out, wrapLyricLine(raw, width)...)
	}
	return out
}

func wrapLyricLine(line string, width int) []string {
	if ansi.StringWidth(line) <= width {
		return []string{line}
	}
	words := strings.Fields(line)
	if len(words) == 0 {
		return []string{""}
	}
	var out []string
	cur := ""
	curW := 0
	flush := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
			curW = 0
		}
	}
	for _, word := range words {
		ww := ansi.StringWidth(word)
		if ww > width {
			flush()
			rest := word
			for ansi.StringWidth(rest) > width {
				part := ansi.Truncate(rest, width, "")
				pw := ansi.StringWidth(part)
				if pw <= 0 {
					break
				}
				out = append(out, part)
				rest = ansi.TruncateLeft(rest, pw, "")
			}
			if rest != "" {
				cur = rest
				curW = ansi.StringWidth(rest)
			}
			continue
		}
		if curW > 0 && curW+1+ww > width {
			flush()
		}
		if curW > 0 {
			cur += " "
			curW++
		}
		cur += word
		curW += ww
	}
	if cur != "" {
		out = append(out, cur)
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}
