package views

import (
	"bytes"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"

	"github.com/dazedword/domus/internal/ui"
)

func sampleHelp() Help {
	return Help{
		Description: "Operate the stack.",
		Usage:       []string{"domus deploy [flags]", "domus deploy [command]"},
		Commands: []HelpItem{
			{Key: "  bootstrap", Value: "Initialize first-startup steps"},
			{Key: "  validate", Value: "Validate the compose configuration"},
		},
		Flags: []HelpItem{
			{Key: "  -h, --help", Value: "help for deploy"},
		},
		GlobalFlags: []HelpItem{
			{Key: "      --config string", Value: "user config path (default \"~/.config/domus/config.yaml\")"},
		},
		Footer: `Use "domus deploy [command] --help" for more information about a command.`,
	}
}

func TestRenderHelpPlain(t *testing.T) {
	var out bytes.Buffer
	RenderHelp(ui.NewPlain(&out, nil), sampleHelp())

	want := `Operate the stack.

Usage:
  domus deploy [flags]
  domus deploy [command]

Available Commands:
  bootstrap  Initialize first-startup steps
  validate   Validate the compose configuration

Flags:
  -h, --help  help for deploy

Global Flags:
      --config string  user config path (default "~/.config/domus/config.yaml")

Use "domus deploy [command] --help" for more information about a command.
`
	assert.Equal(t, want, out.String(), "one layout serves both modes; plain is uncolored, not different")
}

// TestRenderHelpStyledRoles pins the branding: sections and the header
// take the header role, key columns the accent, descriptions the dim.
func TestRenderHelpStyledRoles(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	s := ui.StylesFor("dark", true)
	var out bytes.Buffer
	RenderHelp(ui.NewStyledWithStyles(&out, nil, s), sampleHelp())
	got := out.String()

	assert.Contains(t, got, s.Header.Render("Available Commands:"))
	assert.Contains(t, got, "  "+s.Info.Render("domus deploy [flags]"))
	assert.Contains(t, got, s.Info.Render("  bootstrap")+"  "+s.Dim.Render("Initialize first-startup steps"),
		"keys align to the widest item plus the column gap")
	assert.Contains(t, got, s.Info.Render("  validate")+"   "+s.Dim.Render("Validate the compose configuration"))
	assert.Contains(t, got, s.Info.Render("      --config string")+"  "+s.Dim.Render(`user config path (default "~/.config/domus/config.yaml")`))
	assert.Contains(t, got, s.Dim.Render(`Use "domus deploy [command] --help" for more information about a command.`))
}
