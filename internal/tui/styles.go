package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Dark palette inspired by terminal-native tools: low-chroma surfaces, one
// accent, and semantic colors only for state.
const (
	colBG       = "#0b0d12"
	colPanel    = "#11151d"
	colPanelAlt = "#161b26"
	colBorder   = "#2a3343"
	colText     = "#d7dce5"
	colMuted    = "#7d879b"
	colAccent   = "#7aa2f7"
	colGreen    = "#9ece6a"
	colYellow   = "#e0af68"
	colRed      = "#f7768e"
	colCyan     = "#7dcfff"
	colSelect   = "#1c2940"
)

var (
	styleText     = lipgloss.NewStyle().Foreground(lipgloss.Color(colText))
	styleMuted    = lipgloss.NewStyle().Foreground(lipgloss.Color(colMuted))
	styleAccent   = lipgloss.NewStyle().Foreground(lipgloss.Color(colAccent))
	styleSuccess  = lipgloss.NewStyle().Foreground(lipgloss.Color(colGreen))
	styleWarning  = lipgloss.NewStyle().Foreground(lipgloss.Color(colYellow))
	styleError    = lipgloss.NewStyle().Foreground(lipgloss.Color(colRed))
	styleCyan     = lipgloss.NewStyle().Foreground(lipgloss.Color(colCyan))
	styleTitle    = lipgloss.NewStyle().Foreground(lipgloss.Color(colAccent)).Bold(true)
	styleSelected = lipgloss.NewStyle().
			Background(lipgloss.Color(colSelect)).
			Foreground(lipgloss.Color(colText)).
			Bold(true)
)

func bgColor() color.Color { return lipgloss.Color(colBG) }
func fgColor() color.Color { return lipgloss.Color(colText) }

func panelStyle(width, height int, active bool) lipgloss.Style {
	s := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colBorder)).
		Background(lipgloss.Color(colPanel)).
		Padding(0, 1).
		Width(width).
		Height(height).
		MaxWidth(width).
		MaxHeight(height)
	if active {
		s = s.BorderForeground(lipgloss.Color(colAccent))
	}
	return s
}

func modalStyle(width, height int) lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colAccent)).
		Background(lipgloss.Color(colPanel)).
		Padding(1, 2).
		Width(width).
		Height(height).
		MaxWidth(width).
		MaxHeight(height)
}

func badge(text string, fg, bg string) string {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(fg)).
		Background(lipgloss.Color(bg)).
		Padding(0, 1).
		Render(text)
}

// fit makes a block exactly width x height cells, truncating on both axes.
func fit(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		if lipgloss.Width(lines[i]) > width {
			lines[i] = ansi.Truncate(lines[i], width, "…")
		}
	}
	pad := lipgloss.NewStyle().Width(width)
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = pad.Render(lines[i])
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

func padRight(s string, width int) string {
	return lipgloss.NewStyle().Width(width).Render(s)
}

func center(width, height int, content string) string {
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, content)
}
