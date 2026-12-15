package forms

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"strings"
	"testing"
	"time"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAwaitReturnsAbortOnCancel covers the race that makes accessible
// mode cancellable: huh's line reads block inside the library and never
// observe ctx, so await must surface ErrAborted while the prompt is
// still blocked.
func TestAwaitReturnsAbortOnCancel(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		fn      func() error
		cancel  bool
		wantErr error
	}{
		{"blocked read, cancelled mid-flight", func() error { time.Sleep(50 * time.Millisecond); return nil }, true, ErrAborted},
		{"prompt completes normally", func() error { return nil }, false, nil},
		{"prompt error propagates", func() error { return boom }, false, boom},
		{"pre-cancelled never starts IO", func() error { t.Fatal("must not run"); return nil }, true, ErrAborted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if tc.cancel {
				if tc.name == "pre-cancelled never starts IO" {
					cancel()
					assert.ErrorIs(t, await(ctx, tc.fn), tc.wantErr)
					return
				}
				go func() { time.Sleep(10 * time.Millisecond); cancel() }()
			}
			err := await(ctx, tc.fn)
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.wantErr)
			}
		})
	}
}

// TestThemeAppliesCLIPalette pins the shared-presentation contract: the
// forms carry the exact role colors the CLI renderer resolved (here a
// synthetic palette, deliberately unlike the brand), not just the scheme
// defaults.
func TestThemeAppliesCLIPalette(t *testing.T) {
	s := New(context.Background(), Options{Palette: Palette{
		Header: "#AA0000", Info: "#00AA00", Success: "#0000AA",
		Error: "#AAAA00", Dim: "#AA00AA", Highlight: "#00AAAA", OnHighlight: "#AAAAAA",
	}})
	st := s.theme().Theme(true)

	assertStyleColor(t, st.Group.Title, "#AA0000", "group title")
	assertStyleColor(t, st.Focused.Title, "#AA0000", "focused title")
	assertStyleColor(t, st.Focused.SelectSelector, "#00AA00", "select selector")
	assertStyleColor(t, st.Focused.SelectedOption, "#0000AA", "selected option")
	assertStyleColor(t, st.Focused.ErrorMessage, "#AAAA00", "error message")
	assertStyleColor(t, st.Focused.Description, "#AA00AA", "description")
	assert.Equal(t, "#00AAAA", fmtColor(st.Focused.FocusedButton.GetBackground()), "chosen confirm button")
	assertStyleColor(t, st.Focused.FocusedButton, "#AAAAAA", "chosen confirm ink")
}

// TestThemeAccessibleIsDecorationFree pins the --plain contract: line
// prompts must carry no colors at all, matching the plain renderer's
// ANSI-free promise.
func TestThemeAccessibleIsDecorationFree(t *testing.T) {
	s := New(context.Background(), Options{
		Accessible: true,
		Palette:    Palette{Header: "#FF8800"}, // even a passed palette must not leak in
	})
	st := s.theme().Theme(true)

	assert.IsType(t, lipgloss.NoColor{}, st.Group.Title.GetForeground(), "accessible group title must be colorless")
	assert.IsType(t, lipgloss.NoColor{}, st.Focused.Title.GetForeground(), "accessible field title must be colorless")
}

// TestAccessibleEmptyAnswerKeepsRequiredValue pins the invisible-default
// semantics: in line mode an empty reply on a required field keeps the
// pre-filled stored value (a blank rejection loop would trap the user —
// the value they are meant to accept is never shown).
func TestAccessibleEmptyAnswerKeepsRequiredValue(t *testing.T) {
	s := New(context.Background(), Options{Accessible: true})

	host := "smtp.zoho.com"
	require.NoError(t, s.RequiredInput("SMTP host", &host).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "smtp.zoho.com", host, "empty line must keep the pre-filled value")

	// A typed answer still overrides.
	require.NoError(t, s.RequiredInput("SMTP host", &host).RunAccessible(io.Discard, strings.NewReader("mail.example.org\n")))
	assert.Equal(t, "mail.example.org", host)

	// An empty pre-fill cannot be "kept": the value stays empty for the
	// caller's final guard, never a garbage string.
	var fresh string
	require.NoError(t, s.RequiredInput("SMTP host", &fresh).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "", fresh)
}

// TestStyledRequiredInputConsumesBlankAnswer proves the strict path
// stays: without accessible mode a blank line is rejected and the field
// takes the NEXT line — shifting consumption is the observable proof.
func TestStyledRequiredInputConsumesBlankAnswer(t *testing.T) {
	s := New(context.Background(), Options{})
	r := strings.NewReader("\nsecond\n")
	hostA := "smtp.zoho.com"
	hostB := "b2:keep"
	_ = s.RequiredInput("a", &hostA).RunAccessible(io.Discard, r)
	_ = s.RequiredInput("b", &hostB).RunAccessible(io.Discard, r)

	assert.Equal(t, "second", hostA, "styled blank must be rejected, not kept")
	assert.Equal(t, "b2:keep", hostB, "EOF falls back to the pre-filled value")
}

// TestAutoPaletteFollowsTerminalDetection pins the auto contract: with no
// explicit palette, the theme paints internal/ui's dark scheme on a dark
// terminal and its light scheme on a light one — huh's live OSC 11 answer
// (the isDark argument) decides, not a COLORFGBG guess.
func TestAutoPaletteFollowsTerminalDetection(t *testing.T) {
	theme := paletteTheme(Palette{})

	dark := theme.Theme(true)
	assertStyleColor(t, dark.Group.Title, string(darkScheme.Header), "dark-terminal header")
	assertStyleColor(t, dark.Focused.ErrorMessage, string(darkScheme.Error), "dark-terminal error")

	light := theme.Theme(false)
	assertStyleColor(t, light.Group.Title, string(lightScheme.Header), "light-terminal header")
	assertStyleColor(t, light.Focused.ErrorMessage, string(lightScheme.Error), "light-terminal error")
}

// TestChosenConfirmIsHighlighted pins the "which answer is selected"
// signal: the chosen option renders on the highlight surface with
// inverted ink, the other as plain dim text with no background — in both
// focus states (huh keys the button pair on the value, not on focus).
func TestChosenConfirmIsHighlighted(t *testing.T) {
	theme := paletteTheme(Palette{})
	for _, tc := range []struct {
		scheme Palette
		styles map[string]*huh.FieldStyles
	}{
		{darkScheme, map[string]*huh.FieldStyles{"focused": &theme.Theme(true).Focused, "blurred": &theme.Theme(true).Blurred}},
		{lightScheme, map[string]*huh.FieldStyles{"focused": &theme.Theme(false).Focused, "blurred": &theme.Theme(false).Blurred}},
	} {
		for state, f := range tc.styles {
			assert.Equal(t, strings.ToUpper(tc.scheme.Highlight), fmtColor(f.FocusedButton.GetBackground()), state+" chosen button sits on the highlight")
			assert.Equal(t, strings.ToUpper(tc.scheme.OnHighlight), fmtColor(f.FocusedButton.GetForeground()), state+" chosen button inverts the ink")
			assert.Equal(t, strings.ToUpper(tc.scheme.Dim), fmtColor(f.BlurredButton.GetForeground()), state+" other button stays dim")
			assert.IsType(t, lipgloss.NoColor{}, f.BlurredButton.GetBackground(), state+" other button carries no background")
			assert.NotEqual(t, f.FocusedButton.GetBackground(), f.BlurredButton.GetBackground(), state+" buttons must not read alike")
		}
	}
}

func TestNoteTitlesCarryTheInfoAccent(t *testing.T) {
	theme := paletteTheme(Palette{})
	for _, tc := range []struct {
		scheme Palette
		styles map[string]*huh.FieldStyles
	}{
		{darkScheme, map[string]*huh.FieldStyles{"focused": &theme.Theme(true).Focused, "blurred": &theme.Theme(true).Blurred}},
		{lightScheme, map[string]*huh.FieldStyles{"focused": &theme.Theme(false).Focused, "blurred": &theme.Theme(false).Blurred}},
	} {
		for state, f := range tc.styles {
			assert.Equal(t, strings.ToUpper(tc.scheme.Info), fmtColor(f.NoteTitle.GetForeground()), state+" note title carries the info accent")
			assert.NotEqual(t, strings.ToUpper(tc.scheme.Dim), fmtColor(f.NoteTitle.GetForeground()), state+" note title never falls back to the blurred gray")
			assert.True(t, f.NoteTitle.GetBold(), state+" note title is bold")
		}
	}
}

func TestLineReaderKeepsEveryPastedLine(t *testing.T) {
	r := newLineReader(strings.NewReader("alpha\nbeta\ngamma\n"))

	cases := []struct{ want string }{{"alpha\n"}, {"beta\n"}, {"gamma\n"}}
	for i, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			// A fresh scanner per prompt, exactly like huh's runner.
			sc := bufio.NewScanner(r)
			require.True(t, sc.Scan(), "prompt %d lost its line", i)
			assert.Equal(t, strings.TrimSuffix(tc.want, "\n"), sc.Text())
		})
	}
}

func TestSessionInputOverrideDrivesAccessibleReads(t *testing.T) {
	s := New(context.Background(), Options{
		Accessible: true,
		Input:      strings.NewReader("typed\n"),
		Output:     io.Discard,
	})

	var got string
	require.NoError(t, s.Group("t", s.RequiredInput("ask", &got)))
	assert.Equal(t, "typed", got)
}

func assertStyleColor(t *testing.T, s lipgloss.Style, want, what string) {
	t.Helper()
	fg := s.GetForeground()
	assert.NotEqual(t, lipgloss.NoColor{}, fg, what+" should carry a foreground color")
	assert.Equal(t, want, fmtColor(fg), "unexpected color for "+what)
}

// fmtColor renders a color.Color back to its #RRGGBB form for
// assertions, mirroring lipgloss.Color's hex parse.
func fmtColor(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return strings.ToUpper(fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8))
}
