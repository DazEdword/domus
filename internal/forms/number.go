package forms

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// number is a bare integer line prompt: in plain mode typing "7" beats a
// twelve-item menu the reader has to translate through. It answers
// RunAccessible only — callers hand it to accessible groups, never a
// styled form (Run and the Model methods keep it a valid huh.Field, not a
// styled widget).
type number struct {
	title string
	value *int
	max   int
}

var _ huh.Field = (*number)(nil)

// Number prompts an integer in [1, max] in plain mode, carrying the
// current value and the field description in the title like every other
// line prompt.
func (s *Session) Number(title, description string, value *int, max int) huh.Field {
	return &number{
		title: s.PlainDescribe(s.PlainHint(title, fmt.Sprint(*value)), description),
		value: value,
		max:   max,
	}
}

func (n *number) RunAccessible(w io.Writer, r io.Reader) error {
	_, _ = fmt.Fprintln(w, n.title)
	scanner := bufio.NewScanner(r)
	for {
		_, _ = fmt.Fprintf(w, "Enter a number between 1 and %d: ", n.max)
		if !scanner.Scan() {
			_, _ = fmt.Fprintln(w)
			return nil // EOF: keep the current value, as every line field does
		}
		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			return nil // Enter keeps the pre-filled count
		}
		v, err := strconv.Atoi(input)
		if err != nil || v < 1 || v > n.max {
			_, _ = fmt.Fprintf(w, "Invalid: must be a number between 1 and %d\n", n.max)
			continue
		}
		*n.value = v
		return nil
	}
}

func (n *number) Init() tea.Cmd                            { return nil }
func (n *number) Update(tea.Msg) (huh.Model, tea.Cmd)      { return n, nil }
func (n *number) View() string                             { return "" }
func (n *number) Focus() tea.Cmd                           { return nil }
func (n *number) Blur() tea.Cmd                            { return nil }
func (n *number) Error() error                             { return nil }
func (n *number) Skip() bool                               { return false }
func (n *number) Zoom() bool                               { return false }
func (n *number) KeyBinds() []key.Binding                  { return nil }
func (n *number) GetKey() string                           { return "" }
func (n *number) GetValue() any                            { return *n.value }
func (n *number) WithTheme(huh.Theme) huh.Field            { return n }
func (n *number) WithKeyMap(*huh.KeyMap) huh.Field         { return n }
func (n *number) WithWidth(int) huh.Field                  { return n }
func (n *number) WithHeight(int) huh.Field                 { return n }
func (n *number) WithPosition(huh.FieldPosition) huh.Field { return n }

func (n *number) Run() error {
	return errors.New("forms: number fields run only in accessible groups")
}
