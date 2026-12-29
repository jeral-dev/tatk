package ui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const appVersion = "1.0.1"

// Logo ASCII de TAKT: letras grandes en bloque para la portada del menú.
var menuLogoLines = []string{
	"████████╗ █████╗ ██╗  ██╗████████╗",
	"╚══██╔══╝██╔══██╗██║ ██╔╝╚══██╔══╝",
	"   ██║   ███████║█████╔╝    ██║   ",
	"   ██║   ██╔══██║██╔═██╗    ██║   ",
	"   ██║   ██║  ██║██║  ██╗   ██║   ",
	"   ╚═╝   ╚═╝  ╚═╝╚═╝  ╚═╝   ╚═╝   ",
}

const menuButtonLabel = "     Iniciar     "

type menuRow struct {
	text   string
	button bool
}

func fitMenuCenter(styled string, width int) string {
	if width <= 0 {
		return ""
	}
	sw := ansi.StringWidth(styled)
	if sw > width {
		styled = ansi.Truncate(styled, width, "")
		sw = ansi.StringWidth(styled)
	}
	left := (width - sw) / 2
	right := width - sw - left
	return strings.Repeat(" ", left) + styled + strings.Repeat(" ", right)
}

func (m *Model) renderMenu() string {
	m.resetHits()
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		return ""
	}
	blank := strings.Repeat(" ", w)
	lines := make([]string, h)
	for i := range lines {
		lines[i] = blank
	}

	credits := []string{
		styleMenuCredit.Render("Creado por Jeral Liriano"),
		styleMenuCreditMeta.Render("Takt v" + appVersion + " · Go · Bubble Tea · MP3 / OGG / FLAC"),
	}
	creditStart := h
	creditCount := 0
	switch {
	case h >= 12:
		creditCount = len(credits)
		creditStart = h - 1 - creditCount
	case h >= 5:
		creditCount = 1
		creditStart = h - 1
	}
	for i := 0; i < creditCount; i++ {
		row := creditStart + i
		if row < 0 || row >= h {
			continue
		}
		lines[row] = fitMenuCenter(credits[i], w)
	}

	buttonStyled := styleMenuButton.Render(menuButtonLabel)
	rows := make([]menuRow, 0, 16)
	if w >= 37 && creditStart >= 14 {
		for _, logoLine := range menuLogoLines {
			rows = append(rows, menuRow{text: styleMenuLogo.Render(logoLine)})
		}
		rows = append(rows,
			menuRow{},
			menuRow{text: styleMenuTitle.Render("REPRODUCTOR DE MÚSICA RETRO")},
			menuRow{},
			menuRow{text: styleMenuTagline.Render("Tu música de siempre,")},
			menuRow{text: styleMenuTaglineAccent.Render("ahora en tu terminal.")},
			menuRow{},
			menuRow{text: buttonStyled, button: true},
			menuRow{text: styleMenuHint.Render("Enter · Espacio · clic para empezar")},
		)
	} else {
		if creditStart >= 2 {
			rows = append(rows, menuRow{text: styleMenuLogo.Render("TAKT")})
		}
		if creditStart >= 8 {
			rows = append(rows,
				menuRow{},
				menuRow{text: styleMenuTagline.Render("Reproductor de música retro")},
			)
		}
		if creditStart >= 4 {
			rows = append(rows, menuRow{})
		}
		if creditStart >= 1 {
			rows = append(rows, menuRow{text: buttonStyled, button: true})
		}
		if creditStart >= 8 {
			rows = append(rows, menuRow{text: styleMenuHint.Render("Enter · Espacio · clic")})
		}
	}

	top := 0
	if creditStart > len(rows) {
		top = (creditStart - len(rows)) / 2
	}
	for i, row := range rows {
		y := top + i
		if y < 0 || y >= creditStart || y >= h {
			continue
		}
		if row.text != "" {
			lines[y] = fitMenuCenter(row.text, w)
		}
		if row.button {
			bw := ansi.StringWidth(menuButtonLabel)
			if bw > w {
				bw = w
			}
			x := (w - bw) / 2
			m.addHit(hitStartButton, x, y, bw, 1, 0)
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) startFromMenu() {
	if !m.menuOpen {
		return
	}
	m.menuOpen = false
	m.lastClickTime = time.Time{}
	m.ensureArtwork()
}

func (m *Model) handleMenuKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "enter", "space":
		m.startFromMenu()
	}
	return nil
}

func (m *Model) handleMenuClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	z, ok := m.hitAt(msg.X, msg.Y)
	if ok && z.kind == hitStartButton {
		m.startFromMenu()
	}
	return nil
}
