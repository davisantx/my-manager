package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/davisantx/my-manager/internal/graph"
)

// Palette defines the minimalist dark theme used throughout my-manager.
var (
	colBg        = lipgloss.Color("#1A1B26")
	colSurface   = lipgloss.Color("#24283B")
	colBorder    = lipgloss.Color("#3B4261")
	colBorderAct = lipgloss.Color("#7AA2F7")
	colText      = lipgloss.Color("#C0CAF5")
	colSubtle    = lipgloss.Color("#7982A9")
	colMuted     = lipgloss.Color("#565F89")
	colAccent    = lipgloss.Color("#7AA2F7")
	colProject   = lipgloss.Color("#E0AF68")
	colNote      = lipgloss.Color("#7DCFFF")
	colLink      = lipgloss.Color("#BB9AF7")
	colSuccess   = lipgloss.Color("#9ECE6A")
	colError     = lipgloss.Color("#F7768E")
	colWarn      = lipgloss.Color("#E0AF68")
)

type Styles struct {
	TopBar        lipgloss.Style
	Brand         lipgloss.Style
	TabActive     lipgloss.Style
	TabInactive   lipgloss.Style
	SubTabActive  lipgloss.Style
	SubTabIdle    lipgloss.Style
	Pane          lipgloss.Style
	PaneFocused   lipgloss.Style
	SectionTitle  lipgloss.Style
	ItemNormal    lipgloss.Style
	ItemSelected  lipgloss.Style
	ItemMuted     lipgloss.Style
	BadgeProject  lipgloss.Style
	BadgeNote     lipgloss.Style
	BadgeLink     lipgloss.Style
	BadgeDetached lipgloss.Style
	BadgePanel    lipgloss.Style
	BadgeTag      lipgloss.Style
	StatusBar     lipgloss.Style
	ToastOK       lipgloss.Style
	ToastErr      lipgloss.Style
	ToastInfo     lipgloss.Style
	ModalBox      lipgloss.Style
	ModalTitle    lipgloss.Style
	KeyHint       lipgloss.Style
	Divider       lipgloss.Style
}

func DefaultStyles() Styles {
	return Styles{
		TopBar: lipgloss.NewStyle().
			Foreground(colText).
			Padding(0, 1),
		Brand: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent),
		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(colBg).
			Background(colAccent).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(colSubtle).
			Padding(0, 1),
		SubTabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent).
			Underline(true),
		SubTabIdle: lipgloss.NewStyle().
			Foreground(colMuted),
		Pane: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder).
			Padding(0, 1),
		PaneFocused: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorderAct).
			Padding(0, 1),
		SectionTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(colSubtle),
		ItemNormal: lipgloss.NewStyle().
			Foreground(colText),
		ItemSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(colText).
			Background(colSurface),
		ItemMuted: lipgloss.NewStyle().
			Foreground(colMuted),
		BadgeProject: lipgloss.NewStyle().
			Foreground(colProject).
			Bold(true),
		BadgeNote: lipgloss.NewStyle().
			Foreground(colNote).
			Bold(true),
		BadgeLink: lipgloss.NewStyle().
			Foreground(colLink),
		BadgeDetached: lipgloss.NewStyle().
			Foreground(colProject),
		BadgePanel: lipgloss.NewStyle().
			Foreground(colSuccess),
		BadgeTag: lipgloss.NewStyle().
			Foreground(colSubtle),
		StatusBar: lipgloss.NewStyle().
			Foreground(colMuted).
			Padding(0, 1),
		ToastOK: lipgloss.NewStyle().
			Foreground(colSuccess).
			Bold(true),
		ToastErr: lipgloss.NewStyle().
			Foreground(colError).
			Bold(true),
		ToastInfo: lipgloss.NewStyle().
			Foreground(colAccent),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorderAct).
			Padding(1, 2),
		ModalTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent),
		KeyHint: lipgloss.NewStyle().
			Foreground(colSubtle),
		Divider: lipgloss.NewStyle().
			Foreground(colBorder),
	}
}

// GraphPalette returns lipgloss-backed styling functions for the Braille 2D graph renderer.
func GraphPalette() graph.RenderPalette {
	edgeDim := lipgloss.NewStyle().Foreground(colBorder)
	edgeHi := lipgloss.NewStyle().Foreground(colAccent)
	noteDim := lipgloss.NewStyle().Foreground(colSubtle)
	noteHi := lipgloss.NewStyle().Foreground(colNote).Bold(true)
	projDim := lipgloss.NewStyle().Foreground(lipgloss.Color("#9C7B47"))
	projHi := lipgloss.NewStyle().Foreground(colProject).Bold(true)
	selected := lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
	labelDim := lipgloss.NewStyle().Foreground(colMuted)
	labelHi := lipgloss.NewStyle().Foreground(colText)

	return graph.RenderPalette{
		EdgeDim:        func(s string) string { return edgeDim.Render(s) },
		EdgeHighlight:  func(s string) string { return edgeHi.Render(s) },
		NoteNormal:     func(s string) string { return noteDim.Render(s) },
		NoteNeighbor:   func(s string) string { return noteHi.Render(s) },
		ProjectNormal:  func(s string) string { return projDim.Render(s) },
		ProjectNeigh:   func(s string) string { return projHi.Render(s) },
		Selected:       func(s string) string { return selected.Render(s) },
		LabelDim:       func(s string) string { return labelDim.Render(s) },
		LabelHighlight: func(s string) string { return labelHi.Render(s) },
	}
}

// Truncate trims text by terminal display width while preserving ANSI escape sequences.
func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if ansi.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		return "…"
	}
	return ansi.Truncate(s, maxWidth, "…")
}

// WrapLinear wraps text to width in linear O(N) time while preserving ANSI escape codes.
// Using this before viewport.SetContent avoids bubbles/v2 viewport's O(L^2) SoftWrap on very long lines.
func WrapLinear(s string, width int) string {
	if width <= 0 || s == "" {
		return s
	}
	return ansi.Hardwrap(s, width, true)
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
