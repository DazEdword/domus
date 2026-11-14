package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// palette holds foreground colors for one terminal-background mode.
type palette struct {
	header  lipgloss.Color
	info    lipgloss.Color
	success lipgloss.Color
	warn    lipgloss.Color
	err     lipgloss.Color
	dim     lipgloss.Color
}

var (
	// darkPalette targets dark terminal backgrounds (Dracula-derived).
	darkPalette = palette{
		header:  lipgloss.Color("#5CDBFF"),
		info:    lipgloss.Color("#8BE9FD"),
		success: lipgloss.Color("#50FA7B"),
		warn:    lipgloss.Color("#F1FA8C"),
		err:     lipgloss.Color("#FF5555"),
		dim:     lipgloss.Color("#6272A4"),
	}
	// lightPalette is the same color roles, darkened for light backgrounds.
	lightPalette = palette{
		header:  lipgloss.Color("#0B6E99"),
		info:    lipgloss.Color("#0E7C9E"),
		success: lipgloss.Color("#1E8A45"),
		warn:    lipgloss.Color("#8A6D00"),
		err:     lipgloss.Color("#C21E2E"),
		dim:     lipgloss.Color("#526080"),
	}
)

// Colors exposes the resolved palette as hex strings for presentation
// layers built on a different lipgloss major version (e.g. the init
// wizard's charm.land/huh/v2 theme), keeping one color scheme across the
// CLI. An empty value means "no explicit color".
type Colors struct {
	Header  string
	Info    string
	Success string
	Warn    string
	Error   string
	Dim     string
}

// resolvePalette picks a palette from an explicit theme ("light" or "dark");
// anything else — the explicit "auto", the legacy empty string, unknown
// values — falls back to dark-background detection.
func resolvePalette(theme string, hasDarkBackground bool) palette {
	switch strings.ToLower(theme) {
	case "light":
		return lightPalette
	case "dark":
		return darkPalette
	}
	if hasDarkBackground {
		return darkPalette
	}
	return lightPalette
}

func (p palette) statusColor(status string) lipgloss.Color {
	lower := strings.ToLower(status)
	switch {
	case strings.Contains(lower, "running") || strings.Contains(lower, "healthy"):
		return p.success
	case strings.Contains(lower, "restart") || strings.Contains(lower, "starting"):
		return p.warn
	case strings.Contains(lower, "error") || strings.Contains(lower, "dead") || strings.Contains(lower, "exited"):
		return p.err
	default:
		return p.info
	}
}

// Styles bundles the lipgloss styles derived from one palette. Each consumer
// (CLI renderer, mage tooling) holds its own value; there is no shared
// mutable state.
type Styles struct {
	Header  lipgloss.Style
	Info    lipgloss.Style
	Success lipgloss.Style
	Warn    lipgloss.Style
	Error   lipgloss.Style
	Dim     lipgloss.Style
	Border  lipgloss.Style

	pal palette
}

// StylesFor builds styles for the given theme ("light", "dark" or "auto");
// "auto" (like any unrecognised value, including the legacy empty string)
// falls back to terminal background auto-detection.
func StylesFor(theme string) Styles {
	p := resolvePalette(theme, lipgloss.HasDarkBackground())
	return Styles{
		Header:  lipgloss.NewStyle().Bold(true).Foreground(p.header),
		Info:    lipgloss.NewStyle().Foreground(p.info),
		Success: lipgloss.NewStyle().Foreground(p.success),
		Warn:    lipgloss.NewStyle().Foreground(p.warn),
		Error:   lipgloss.NewStyle().Foreground(p.err),
		Dim:     lipgloss.NewStyle().Foreground(p.dim),
		Border:  lipgloss.NewStyle().Foreground(p.dim),
		pal:     p,
	}
}

// Colors returns the role colors behind these styles so other presentation
// layers (huh forms, mage tooling) can render with the exact same scheme.
func (s Styles) Colors() Colors {
	return Colors{
		Header:  string(s.pal.header),
		Info:    string(s.pal.info),
		Success: string(s.pal.success),
		Warn:    string(s.pal.warn),
		Error:   string(s.pal.err),
		Dim:     string(s.pal.dim),
	}
}

// DetectStyles builds styles purely from terminal background detection.
// Intended for dev tooling (mage); the CLI resolves its theme via viper.
func DetectStyles() Styles {
	return StylesFor("")
}
