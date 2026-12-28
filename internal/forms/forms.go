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

// Palette is ui.Colors, with empty roles following the terminal scheme.
type Palette = ui.Colors

// Options configures presentation; callers resolve accessibility.
type Options struct {
	// Accessible uses ANSI-free line prompts.
	Accessible bool
	// Palette holds the resolved theme colors.
	Palette ui.Colors
	// Input overrides stdin for accessible reads.
	Input io.Reader
	// Output overrides stdout for accessible prompts.
	Output io.Writer
}

// Session carries cancellation and presentation options across forms.
type Session struct {
	ctx  context.Context
	opts Options

	lines *lineReader
}

// New starts a session.
func New(ctx context.Context, opts Options) *Session {
	return &Session{ctx: ctx, opts: opts}
}

// Accessible reports whether the session uses line prompts.
func (s *Session) Accessible() bool { return s.opts.Accessible }

// Context exposes the session cancellation scope.
func (s *Session) Context() context.Context { return s.ctx }

// FieldTheme returns the session theme for standalone huh fields.
func (s *Session) FieldTheme() huh.ThemeFunc { return s.theme() }

// Group renders one wizard section as a huh form.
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

// PlainHint appends the blank-Enter value to a plain title.
func (s *Session) PlainHint(title, value string) string {
	if s.opts.Accessible && strings.TrimSpace(value) != "" {
		return title + " [" + value + "]"
	}
	return title
}

// PlainChoice marks the current option in a plain select prompt.
func (s *Session) PlainChoice(label string, current bool) string {
	if s.opts.Accessible && current {
		return label + " (current)"
	}
	return label
}

// PlainDescribe appends field description text for plain prompts.
func (s *Session) PlainDescribe(title, description string) string {
	if s.opts.Accessible && strings.TrimSpace(description) != "" {
		return title + "\n" + description
	}
	return title
}

// Input renders a titled text field defaulting to its current value.
func (s *Session) Input(title string, value *string) *huh.Input {
	return huh.NewInput().Title(s.PlainHint(title, *value)).Value(value)
}

// RequiredInput rejects empty input unless an accessible default exists.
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

// theme returns the session's huh theme.
func (s *Session) theme() huh.ThemeFunc {
	if s.opts.Accessible {
		return huh.ThemeBase
	}
	return paletteTheme(s.opts.Palette)
}

// lineReader exposes one line per Read across the session.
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

// keyMap binds Enter to advance rather than submit.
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

// darkScheme and lightScheme mirror internal/ui's role colors.
var (
	darkScheme  = ui.StylesFor("dark", true).Colors()
	lightScheme = ui.StylesFor("light", false).Colors()
)

// paletteTheme overlays explicit palette roles on the detected scheme.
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

		// Highlight the chosen confirm button in both focused and blurred sets.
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

// await runs fn and returns ErrAborted when ctx is cancelled.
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
