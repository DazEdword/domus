package views

import (
	"io"
	"strings"

	"github.com/dazedword/domus/internal/ui"
)

// Best-effort output writes: like the renderers, views never fail on IO.
func writeLine(w io.Writer, s string) { write(w, s); write(w, "\n") }

func write(w io.Writer, s string) { _, _ = io.WriteString(w, s) }

// Help is one command's help as plain data, built by the CLI from cobra's
// structured APIs; the view only lays it out.
type Help struct {
	Description string
	Usage       []string
	Commands    []HelpItem
	Flags       []HelpItem
	GlobalFlags []HelpItem
	Footer      string
}

// HelpItem is one aligned row: key column (carrying its final indent,
// e.g. "      --config string") plus description.
type HelpItem struct {
	Key   string
	Value string
}

// RenderHelp has one code path for both modes: the plain renderer's role
// methods are identity, so styling is decided by which ui.Renderer
// arrives.
func RenderHelp(r ui.Renderer, h Help) {
	if h.Description != "" {
		r.Header(h.Description)
		r.Blank()
	}
	if len(h.Usage) > 0 {
		r.Header("Usage:")
		for _, line := range h.Usage {
			writeLine(r.Out(), "  "+r.Info(line))
		}
	}
	helpSection(r, "Available Commands:", h.Commands)
	helpSection(r, "Flags:", h.Flags)
	helpSection(r, "Global Flags:", h.GlobalFlags)
	if h.Footer != "" {
		r.Blank()
		writeLine(r.Out(), r.Faint(h.Footer))
	}
}

// helpSection lays out one aligned block: keys padded to the widest item
// plus a two-column gap, the pflag convention.
func helpSection(r ui.Renderer, title string, items []HelpItem) {
	if len(items) == 0 {
		return
	}
	r.Blank()
	r.Header(title)
	width := 0
	for _, item := range items {
		width = max(width, len(item.Key))
	}
	for _, item := range items {
		gap := strings.Repeat(" ", width-len(item.Key)+2)
		writeLine(r.Out(), r.Info(item.Key)+gap+r.Faint(item.Value))
	}
}
