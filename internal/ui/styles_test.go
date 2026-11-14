package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
	light := StylesFor("light")
	assert.Equal(t, lightPalette.success, light.Success.GetForeground())
	assert.Equal(t, lightPalette.err, light.pal.statusColor("exited"))

	dark := StylesFor("dark")
	assert.Equal(t, darkPalette.success, dark.Success.GetForeground())
	assert.Equal(t, darkPalette.err, dark.pal.statusColor("exited"))
}
