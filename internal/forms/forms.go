// Package forms owns the interactive form machinery shared by the CLI's
// wizards: `akalule init` (project.yaml) and `akalule config set` (the user
// config file). Both render through the same huh groups, the same palette
// resolved from the CLI renderer, the same Enter-advances key map, and the
// same accessibility line-prompt mode — one implementation, so neither
// wizard can drift in look or feel from the other.
package forms

import (
	"bufio"
	"context"
	"errors"
	"image/color"
	"io"
	"os"
	"strings"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

// ErrAborted signals the user declined or cancelled at any prompt;
// nothing is written.
var ErrAborted = errors.New("setup aborted")

// Palette carries the CLI renderer's resolved role colors as hex strings
// (ui.Styles.Colors) so forms share one scheme across lipgloss majors.
// Empty fields inherit the built-in Dracula-derived defaults.
type Palette struct {
	Header  string
	Info    string
	Success string
	Warn    string
	Error   string
	Dim     string
}

// Options configures a wizard session's presentation for the calling
// terminal.
type Options struct {
	// Accessible switches every form to huh's line-prompt mode:
	// one question per read, ANSI-free, screen-reader and
	// AKALULE_PLAIN friendly.
	Accessible bool
	// Palette holds the resolved theme colors; zero value falls back to
	// the built-in dark defaults (ignored when Accessible).
	Palette Palette
	// Input overrides stdin for accessible line reads (nil: os.Stdin).
	// Tests drive whole wizards with scripted answers through it; styled
	// forms never consult it (raw keypresses come from the terminal).
	Input io.Reader
	// Output overrides where accessible prompts are written (nil: huh's
	// default, os.Stdout). Styled forms never consult it.
	Output io.Writer
}

// Session threads the cancellation context and presentation options
// through every form a wizard builds. One Session per wizard run; the
// accessible line reader is shared across its groups.
type Session struct {
	ctx        context.Context
	opts       Options
	accessible bool

	// lines is the shared one-line-at-a-time stdin source for
	// accessible forms (see lineReader).
	lines *lineReader
}

// New starts a session. Accessibility is requested by the caller
// (--plain / AKALULE_PLAIN / NO_COLOR resolved into Options.Accessible by
// the CLI) or by the ACCESSIBLE environment variable — huh's documented
// mechanism — whichever is set.
func New(ctx context.Context, opts Options) *Session {
	return &Session{
		ctx:        ctx,
		opts:       opts,
		accessible: opts.Accessible || os.Getenv("ACCESSIBLE") != "",
	}
}

// Accessible reports whether this session runs line prompts instead of
// styled forms. Prompt builders use it for the invisible-default rule
// (see RequiredInput).
func (s *Session) Accessible() bool { return s.accessible }

// Group renders one wizard section as a single huh form. Terminal IO is
// left to the library, per huh's own conventions: styled forms drive the
// Bubble Tea program; accessible forms read one line at a time from the
// session's input (huh's accessible runner builds a fresh bufio.Scanner
// for every prompt, so the reads go through lineReader) and write to
// Options.Output when one is set. Accessible forms are additionally raced
// against the session context because huh's line reads never observe
// cancellation from the inside; styled forms get ctx via RunWithContext
// directly.
func (s *Session) Group(title string, fields ...huh.Field) error {
	if err := s.ctx.Err(); err != nil {
		return ErrAborted
	}
	group := huh.NewGroup(fields...)
	if title != "" {
		group.Title(title)
	}
	form := huh.NewForm(group).WithKeyMap(keyMap()).WithTheme(s.theme())
	if s.accessible {
		form.WithAccessible(true).WithInput(s.accessibleInput())
		if s.opts.Output != nil {
			form.WithOutput(s.opts.Output)
		}
	}

	var err error
	if s.accessible {
		err = await(s.ctx, form.Run)
	} else {
		err = form.RunWithContext(s.ctx)
	}
	if errors.Is(err, huh.ErrUserAborted) || errors.Is(err, context.Canceled) {
		return ErrAborted
	}
	return err
}

// Input is a titled text field whose current value doubles as its default.
func (s *Session) Input(title string, value *string) *huh.Input {
	return huh.NewInput().Title(title).Value(value)
}

// RequiredInput refuses to advance on an empty answer. Accessible mode
// is the exception: the pre-filled current value is invisible in a line
// prompt, so an empty reply means "keep what is already stored" — but
// only when there IS such a value. Styled forms always reject blanks.
func (s *Session) RequiredInput(title string, value *string) *huh.Input {
	return s.Input(title, value).Validate(func(v string) error {
		if strings.TrimSpace(v) == "" {
			if s.accessible && *value != "" {
				return nil
			}
			return errors.New("a value is required")
		}
		return nil
	})
}

// lineReader feeds its source to consumers strictly one line per Read.
// huh's accessible runner builds a fresh bufio.Scanner for every prompt,
// which would slurp all pending pasted/pipe data into that scanner's
// internal buffer and drop everything beyond the first line. Handing
// each scanner at most one complete line keeps every answer for the
// prompt it was typed for, and one reader shared across the session
// keeps leftover lines alive between groups.
type lineReader struct {
	src     *bufio.Reader
	pending []byte
}

func newLineReader(r io.Reader) *lineReader {
	return &lineReader{src: bufio.NewReader(r)}
}

func (l *lineReader) Read(p []byte) (int, error) {
	for len(l.pending) == 0 {
		line, err := l.src.ReadBytes('\n')
		if len(line) > 0 {
			l.pending = line
			break
		}
		if err != nil {
			return 0, err
		}
	}
	n := copy(p, l.pending)
	l.pending = l.pending[n:]
	return n, nil
}

// accessibleInput lazily installs the shared line reader over the
// session's input source.
func (s *Session) accessibleInput() *lineReader {
	if s.lines == nil {
		src := s.opts.Input
		if src == nil {
			src = os.Stdin
		}
		s.lines = newLineReader(src)
	}
	return s.lines
}

// keyMap makes Enter advance fields (like a classic line wizard) — huh's
// default binds Enter to "submit form", which traps single-field sections
// behind a surprising Tab.
func keyMap() *huh.KeyMap {
	keys := huh.NewDefaultKeyMap()
	keys.Input.Next.SetKeys("enter", "tab", "down")
	keys.Input.Prev.SetKeys("shift+tab", "up")
	keys.Confirm.Next.SetKeys("enter", "tab", "down")
	keys.Confirm.Prev.SetKeys("shift+tab", "up")
	keys.Note.Next.SetKeys("enter", "tab", "down")
	keys.Note.Prev.SetKeys("shift+tab", "up")
	return keys
}

// theme builds the form theme: accessible runs stay decoration-free
// (strict ANSI output, screen-reader friendly), styled runs paint the
// palette resolved from the CLI renderer — falling back to the
// Dracula-derived defaults the wizards shipped with.
func (s *Session) theme() huh.ThemeFunc {
	if s.accessible {
		return func(isDark bool) *huh.Styles { return huh.ThemeBase(isDark) }
	}
	p := s.opts.Palette
	for _, v := range []string{p.Header, p.Info, p.Success, p.Error, p.Dim} {
		if v != "" {
			return paletteTheme(p)
		}
	}
	return akaluleTheme
}

// paletteTheme paints explicit role colors onto the base theme:
// cyan-family headers, blue-family prompts and indicators, green
// selections, red errors, muted blue descriptions.
func paletteTheme(p Palette) huh.ThemeFunc {
	picks := func(primary, fallback string) color.Color {
		if primary != "" {
			return lipgloss.Color(primary)
		}
		return lipgloss.Color(fallback)
	}
	return func(isDark bool) *huh.Styles {
		t := huh.ThemeBase(isDark)
		header := picks(p.Header, defaultPalette.Header)
		info := picks(p.Info, defaultPalette.Info)
		success := picks(p.Success, defaultPalette.Success)
		errColor := picks(p.Error, defaultPalette.Error)
		dim := picks(p.Dim, defaultPalette.Dim)

		t.Group.Title = t.Focused.Title.Foreground(header).Bold(true)
		t.Group.Description = t.Focused.Description.Foreground(dim)
		t.Focused.Title = t.Focused.Title.Foreground(header).Bold(true)
		t.Focused.Description = t.Focused.Description.Foreground(dim)
		t.Focused.Base = t.Focused.Base.BorderForeground(dim)
		t.Focused.SelectSelector = t.Focused.SelectSelector.Foreground(info)
		t.Focused.NextIndicator = t.Focused.NextIndicator.Foreground(info)
		t.Focused.PrevIndicator = t.Focused.PrevIndicator.Foreground(info)
		t.Focused.SelectedOption = t.Focused.SelectedOption.Foreground(success)
		t.Focused.SelectedPrefix = t.Focused.SelectedPrefix.Foreground(success)
		t.Focused.ErrorIndicator = t.Focused.ErrorIndicator.Foreground(errColor)
		t.Focused.ErrorMessage = t.Focused.ErrorMessage.Foreground(errColor)
		t.Focused.TextInput.Prompt = t.Focused.TextInput.Prompt.Foreground(info)
		t.Focused.FocusedButton = t.Focused.FocusedButton.Foreground(header).Background(info)
		return t
	}
}

// defaultPalette mirrors internal/ui's dark scheme — the fallback when
// the caller has no resolved theme (mage tooling, direct tests).
var defaultPalette = Palette{
	Header:  "#5CDBFF",
	Info:    "#8BE9FD",
	Success: "#50FA7B",
	Warn:    "#F1FA8C",
	Error:   "#FF5555",
	Dim:     "#6272A4",
}

// akaluleTheme follows the CLI's Dracula-derived renderer palette: cyan
// headers, blue explanatory text, green success/selection, yellow warnings,
// red errors, and muted blue descriptions.
var akaluleTheme = huh.ThemeFunc(func(isDark bool) *huh.Styles {
	return paletteTheme(defaultPalette)(isDark)
})

// await runs fn but returns ErrAborted as soon as ctx is cancelled —
// huh's accessible line reads block inside the library and never observe
// the context themselves. The abandoned goroutine dies with the process
// after Run returns; no shared state is touched afterwards.
func await(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return ErrAborted
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case <-ctx.Done():
		return ErrAborted
	case err := <-done:
		return err
	}
}
