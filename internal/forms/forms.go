// Package forms owns the interactive forms used in the setup wizards.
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

	"github.com/dazedword/domus/internal/ui"
)

// ErrAborted signals the user declined or cancelled; nothing is written.
var ErrAborted = errors.New("setup aborted")

// Palette is ui.Colors: the CLI renderer's resolved role colors as hex
// strings, shared across the presentation layers. Empty fields follow the
// dark or light scheme for the terminal background huh detects.
type Palette = ui.Colors

// Options configures a session's presentation. The caller resolves
// accessibility (render.Plain into Options.Accessible); this package
// never reads the environment.
type Options struct {
	// Accessible switches every form to huh's line-prompt mode:
	// one question per read, ANSI-free, screen-reader friendly.
	Accessible bool
	// Palette holds the theme colors the caller resolved; explicit roles
	// always paint, empty ones follow the terminal background huh detects
	// (ignored when Accessible).
	Palette ui.Colors
	// Input overrides stdin for accessible line reads (nil: os.Stdin).
	// Tests drive whole wizards through it; styled forms never consult it.
	Input io.Reader
	// Output overrides where accessible prompts are written (nil:
	// os.Stdout). Styled forms never consult it.
	Output io.Writer
}

// Session threads a cancellation context and presentation options through
// every form a wizard builds. One Session per wizard run.
type Session struct {
	ctx  context.Context
	opts Options

	// lines is the shared line-at-a-time stdin source (see lineReader).
	lines *lineReader
}

// New starts a session.
func New(ctx context.Context, opts Options) *Session {
	return &Session{ctx: ctx, opts: opts}
}

// Accessible reports whether this session runs line prompts instead of
// styled forms.
func (s *Session) Accessible() bool { return s.opts.Accessible }

// Group renders one wizard section as a single huh form. Styled forms
// drive the Bubble Tea program with ctx directly; accessible forms are
// raced against ctx by await, because huh's line reads never observe
// cancellation from the inside.
func (s *Session) Group(title string, fields ...huh.Field) error {
	if err := s.ctx.Err(); err != nil {
		return ErrAborted
	}
	group := huh.NewGroup(fields...)
	if title != "" {
		group.Title(title)
	}
	form := huh.NewForm(group).WithKeyMap(keyMap()).WithTheme(s.theme())

	var err error

	if s.opts.Accessible {
		form.WithAccessible(true).WithInput(s.accessibleInput())
		if s.opts.Output != nil {
			form.WithOutput(s.opts.Output)
		}
		err = await(s.ctx, form.Run)
	} else {
		err = form.RunWithContext(s.ctx)
	}
	if errors.Is(err, huh.ErrUserAborted) || errors.Is(err, context.Canceled) {
		return ErrAborted
	}
	return err
}

// PlainHint decorates a prompt title with what a blank Enter answers with.
// Line prompts print nothing but the title, so without this the loaded
// answers and suggestions are invisible in plain mode.
func (s *Session) PlainHint(title, value string) string {
	if s.opts.Accessible && strings.TrimSpace(value) != "" {
		return title + " [" + value + "]"
	}
	return title
}

// PlainChoice marks which option a select line prompt already holds; the
// numbered list otherwise gives no hint what Enter answers.
func (s *Session) PlainChoice(label string, current bool) string {
	if s.opts.Accessible && current {
		return label + " (current)"
	}
	return label
}

// PlainDescribe carries field text that line prompts never render: styled
// forms show each field's Description, plain runs print titles only.
func (s *Session) PlainDescribe(title, description string) string {
	if s.opts.Accessible && strings.TrimSpace(description) != "" {
		return title + "\n" + description
	}
	return title
}

// Input is a titled text field whose current value doubles as its default.
func (s *Session) Input(title string, value *string) *huh.Input {
	return huh.NewInput().Title(s.PlainHint(title, *value)).Value(value)
}

// RequiredInput refuses to advance on an empty answer — except in
// accessible mode, where the pre-filled default is invisible in a line
// prompt, so a blank reply keeps any stored value.
func (s *Session) RequiredInput(title string, value *string) *huh.Input {
	return s.Input(title, value).Validate(func(v string) error {
		if strings.TrimSpace(v) == "" {
			if s.opts.Accessible && *value != "" {
				return nil
			}
			return errors.New("a value is required")
		}
		return nil
	})
}

// accessibleInput lazily wraps the session's input source.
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

// theme paints the session's palette; accessible runs stay
// decoration-free. An empty palette (auto) follows the terminal background
// huh detects live, via paletteTheme's per-role scheme fallback.
func (s *Session) theme() huh.ThemeFunc {
	if s.opts.Accessible {
		return huh.ThemeBase
	}
	return paletteTheme(s.opts.Palette)
}

// lineReader feeds its source to consumers strictly one line per Read.
// huh's accessible runner builds a fresh bufio.Scanner per prompt, which
// would buffer all pending pasted data and drop everything after the
// first line; one reader shared across the session also keeps leftover
// lines alive between groups.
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

// keyMap binds Enter to "next field" — huh defaults it to "submit form",
// which traps single-field sections behind a surprising Tab.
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

// darkScheme and lightScheme are internal/ui's role colors, referenced
// straight from the styles package so the codebase holds exactly one copy
// of every hex value. They drive the auto path: which scheme paints a form
// is decided per render by huh's live terminal-background detection.
var (
	darkScheme  = ui.StylesFor("dark", true).Colors()
	lightScheme = ui.StylesFor("light", false).Colors()
)

// paletteTheme paints explicit role colors onto the base theme; roles the
// palette leaves empty inherit the dark or light scheme according to isDark
// — huh's actual OSC 11 terminal answer, not an environment guess. An empty
// Palette therefore renders pure auto: exactly the detected scheme.
func paletteTheme(p Palette) huh.ThemeFunc {
	picks := func(primary, fallback string) color.Color {
		if primary != "" {
			return lipgloss.Color(primary)
		}
		return lipgloss.Color(fallback)
	}
	return func(isDark bool) *huh.Styles {
		scheme := lightScheme
		if isDark {
			scheme = darkScheme
		}
		t := huh.ThemeBase(isDark)
		header := picks(p.Header, scheme.Header)
		info := picks(p.Info, scheme.Info)
		success := picks(p.Success, scheme.Success)
		errColor := picks(p.Error, scheme.Error)
		dim := picks(p.Dim, scheme.Dim)
		highlight := picks(p.Highlight, scheme.Highlight)
		onHighlight := picks(p.OnHighlight, scheme.OnHighlight)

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

		t.Focused.NoteTitle = t.Focused.NoteTitle.Foreground(info).Bold(true).
			MarginBottom(1)
		t.Blurred.NoteTitle = t.Blurred.NoteTitle.Foreground(info).Bold(true)

		// huh styles a confirm's CHOSEN answer with FocusedButton and the
		// other with BlurredButton (keyed on value, not focus): highlighted
		// vs. plain text is the "which did I pick" signal. Both sets get
		// rebuilt — Blurred is copied before themes run, and base buttons
		// carry opaque backgrounds.
		for _, f := range []*huh.FieldStyles{&t.Focused, &t.Blurred} {
			f.FocusedButton = lipgloss.NewStyle().
				Background(highlight).Foreground(onHighlight).Bold(true).
				Padding(0, 2).MarginRight(1)
			f.BlurredButton = lipgloss.NewStyle().
				Foreground(dim).
				Padding(0, 2).MarginRight(1)
		}
		return t
	}
}

// await runs fn, returning ErrAborted as soon as ctx is cancelled. The
// abandoned goroutine dies with the process; it touches no shared state.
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
