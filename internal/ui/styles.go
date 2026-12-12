package ui

import (
	"io"
	"os"
	"strings"

	lipglossv2 "charm.land/lipgloss/v2"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

// palette holds foreground colors for one terminal-background mode.
type palette struct {
	header  lipgloss.Color
	info    lipgloss.Color
	success lipgloss.Color
	warn    lipgloss.Color
	err     lipgloss.Color
	dim     lipgloss.Color
	// highlight/onHighlight: the forms layer fills a chosen confirm
	// answer with the pair and leaves the other plain.
	highlight   lipgloss.Color
	onHighlight lipgloss.Color
}

var (
	// darkPalette mirrors the site's dark mode: glow-mint headings,
	// glow-cyan accents, secondary-mint success; warn/err stay semantic.
	darkPalette = palette{
		header:      lipgloss.Color("#F4FFE8"), // glow-mint
		info:        lipgloss.Color("#66FFFF"), // glow-cyan
		success:     lipgloss.Color("#78D7C5"), // secondary-300
		warn:        lipgloss.Color("#F1FA8C"),
		err:         lipgloss.Color("#FF5555"),
		dim:         lipgloss.Color("#658F91"), // neutral-400
		highlight:   lipgloss.Color("#66FFFF"),
		onHighlight: lipgloss.Color("#003333"), // neutral-800
	}
	// lightPalette is the same roles against white: neutral-600 headings,
	// glow-teal accents, deep-teal surface with cyan text.
	lightPalette = palette{
		header:      lipgloss.Color("#2B5966"), // neutral-600
		info:        lipgloss.Color("#12847F"), // glow-teal
		success:     lipgloss.Color("#2D8271"), // secondary-600
		warn:        lipgloss.Color("#8A6D00"),
		err:         lipgloss.Color("#C21E2E"),
		dim:         lipgloss.Color("#4A7076"), // neutral-500
		highlight:   lipgloss.Color("#003333"),
		onHighlight: lipgloss.Color("#66FFFF"),
	}
)

// Colors exposes the resolved palette as hex strings for presentation
// layers built on a different lipgloss major version (e.g. the init
// wizard's charm.land/huh/v2 theme), keeping one color scheme across the
// CLI. An empty value means "no explicit color".
type Colors struct {
	Header      string
	Info        string
	Success     string
	Warn        string
	Error       string
	Dim         string
	Highlight   string
	OnHighlight string
}

// ExplicitTheme reports whether theme names a definite scheme ("light" or
// "dark"). Anything else — the explicit "auto", the legacy empty string,
// unknown values — means auto-detection.
func ExplicitTheme(theme string) bool {
	switch strings.ToLower(theme) {
	case "light", "dark":
		return true
	}
	return false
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

// StylesFor builds styles for the given theme ("light", "dark" or "auto").
// hasDarkBackground is consulted only for auto (like any unrecognised
// value, including the legacy empty string); explicit themes ignore it, so
// callers must not spend a terminal query on their behalf. Produce the
// answer with DetectDarkBackground once, at the edge that owns the streams.
func StylesFor(theme string, hasDarkBackground bool) Styles {
	p := resolvePalette(theme, hasDarkBackground)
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
		Header:      string(s.pal.header),
		Info:        string(s.pal.info),
		Success:     string(s.pal.success),
		Warn:        string(s.pal.warn),
		Error:       string(s.pal.err),
		Dim:         string(s.pal.dim),
		Highlight:   string(s.pal.highlight),
		OnHighlight: string(s.pal.onHighlight),
	}
}

// DetectStyles builds styles purely from terminal background detection
// against os.Stdin/os.Stdout. Intended for dev tooling (mage); the CLI
// resolves its theme through ui.New.
func DetectStyles() Styles {
	return StylesFor("", DetectDarkBackground(os.Stdin, os.Stdout))
}

// DetectDarkBackground reports whether the terminal behind in/out has a
// dark background by asking it live over OSC 11 (lipgloss v2's standalone
// query: raw mode, restore). With no terminal to ask — and when the query
// times out — the answer is dark, the same default every charm library
// falls back to. It holds no state: callers resolve once and pass the
// answer to StylesFor.
func DetectDarkBackground(in io.Reader, out io.Writer) bool {
	inF, inFile := in.(*os.File)
	outF, outFile := out.(*os.File)
	inTTY := inFile && term.IsTerminal(int(inF.Fd()))
	outTTY := outFile && term.IsTerminal(int(outF.Fd()))
	switch {
	case inTTY && outTTY:
		return lipglossv2.HasDarkBackground(inF, outF)
	case outTTY:
		return lipglossv2.HasDarkBackground(outF, outF)
	case inTTY:
		return lipglossv2.HasDarkBackground(inF, inF)
	default:
		return true
	}
}
