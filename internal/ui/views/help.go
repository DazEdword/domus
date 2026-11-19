package views

import (
	"io"
	"strings"

	"github.com/dazedword/domus/internal/ui"
)

// Best-effort output writes: like the renderers, views never fail on IO.
func writeLine(w io.Writer, s string) { _, _ = io.WriteString(w, s+"\n") }

func write(w io.Writer, s string) { _, _ = io.WriteString(w, s) }

// Help is one command's help as plain data; the CLI builds it from the
// cobra command so ui/views never imports cobra.
type Help struct {
	Description string
	Usage       string // cobra's UsageString, line-laid-out already
}

// RenderHelp prints help: plain text in plain mode, styled headers
// otherwise.
func RenderHelp(r ui.Renderer, h Help) {
	out := r.Out()

	if r.Plain() {
		writeLine(out, h.Description)
		writeLine(out, "")
		write(out, h.Usage)
		return
	}

	r.Header(h.Description)
	r.Blank()
	for _, line := range strings.Split(strings.TrimRight(h.Usage, "\n"), "\n") {
		switch {
		case line == "":
			r.Blank()
		case helpSections[line]:
			r.Header(line)
		default:
			writeLine(out, line)
		}
	}
}

var helpSections = map[string]bool{
	"Usage:":                    true,
	"Aliases:":                  true,
	"Examples:":                 true,
	"Available Commands:":       true,
	"Flags:":                    true,
	"Global Flags:":             true,
	"Additional help topics:":   true,
	"Additional help commands:": true,
}
