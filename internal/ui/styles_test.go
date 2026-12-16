package ui

import (
	"io"
	"os"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolvePalette(t *testing.T) {
	cases := []struct {
		name   string
		theme  string
		darkBG bool
		want   palette
	}{
		{"auto detects dark background", "auto", true, darkPalette},
		{"auto detects light background", "auto", false, lightPalette},
		{"legacy empty theme detects dark background", "", true, darkPalette},
		{"legacy empty theme detects light background", "", false, lightPalette},
		{"explicit light overrides dark detection", "light", true, lightPalette},
		{"explicit dark overrides light detection", "dark", false, darkPalette},
		{"theme is case-insensitive", "LIGHT", true, lightPalette},
		{"auto is case-insensitive", "AUTO", true, darkPalette},
		{"unknown theme falls back to detection", "neon", true, darkPalette},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolvePalette(tc.theme, tc.darkBG))
		})
	}
}

func TestPalettesDiffer(t *testing.T) {
	assert.NotEqual(t, darkPalette, lightPalette, "light and dark palettes must be distinct")
}

func TestStylesFor(t *testing.T) {
	light := StylesFor("light", true)
	assert.Equal(t, lipgloss.Color(lightPalette.success), light.Success.GetForeground())
	assert.Equal(t, lightPalette.err, light.pal.statusColor("exited"))

	dark := StylesFor("dark", false)
	assert.Equal(t, lipgloss.Color(darkPalette.success), dark.Success.GetForeground())
	assert.Equal(t, darkPalette.err, dark.pal.statusColor("exited"))
}

func TestStylesForAutoUsesGivenAnswer(t *testing.T) {
	assert.Equal(t, darkPalette, StylesFor("auto", true).pal)
	assert.Equal(t, lightPalette, StylesFor("auto", false).pal)
	assert.Equal(t, lightPalette, StylesFor("", false).pal, "legacy empty theme is auto too")
	assert.Equal(t, darkPalette, StylesFor("neon", true).pal, "unknown values are auto too")
}

func TestDetectDarkBackgroundWithoutTerminal(t *testing.T) {
	// Piped/redirected streams mean there is no terminal to ask: no raw
	// mode, no query, no panic on non-file writers — and the uniform
	// dark default, so the result is deterministic.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { r.Close(); w.Close() })

	assert.True(t, DetectDarkBackground(r, w))
	assert.True(t, DetectDarkBackground(strings.NewReader(""), io.Discard))
}

func TestExplicitTheme(t *testing.T) {
	assert.True(t, ExplicitTheme("dark"))
	assert.True(t, ExplicitTheme("LIGHT"), "case-insensitive, like resolvePalette")
	assert.False(t, ExplicitTheme("auto"))
	assert.False(t, ExplicitTheme(""))
	assert.False(t, ExplicitTheme("neon"), "unknown values are auto, not explicit")
}
