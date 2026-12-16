package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/colorprofile"
	"github.com/dazedword/domus/internal/console"
	"golang.org/x/term"
)

// ErrInterrupted reports a prompt aborted by Ctrl+C. Without it a blocked
// stdin read hangs forever: signal.NotifyContext captures the signal, so
// the default kill never fires.
var ErrInterrupted = errors.New("interrupted")

// Interruptible is implemented by renderers whose prompts honor context
// cancellation; the CLI wires Ctrl+C through WithContext.
type Interruptible interface {
	WithContext(ctx context.Context)
}

// ColorProfileSetter pins the output color profile, bypassing detection.
type ColorProfileSetter interface {
	SetColorProfile(p colorprofile.Profile)
}

// The terminal renderers satisfy the services' console.Progress contract
// structurally, so the CLI hands its Renderer straight to services.
var (
	_ console.Progress = (*styled)(nil)
	_ console.Progress = (*plain)(nil)
)

// Table describes tabular data rendered by Renderer.Table.
type Table struct {
	Headers   []string
	Rows      [][]string
	StatusCol int // column index to color by container status, -1 for none
}

// NoStatusCol disables status coloring.
const NoStatusCol = -1

// Renderer abstracts all user-facing output so commands can run in either
// styled (lipgloss) or plain (ANSI-free, pipeable) mode.
type Renderer interface {
	Header(text string)
	Step(text string)
	Success(text string)
	Warn(text string)
	Error(text string)
	Note(text string)
	// Info and Faint paint text instead of writing a line: they compose
	// colored spans inside one line, where the line roles cannot reach.
	Info(text string) string
	Faint(text string) string
	Blank()
	Table(t Table)
	// Checklist renders derived status rows (the onboard.Report mapping
	// lives in internal/ui/views).
	Checklist(rows []CheckRow)
	// ConfirmText requires the user to type expected verbatim (e.g. "destroy").
	ConfirmText(prompt, expected string) (bool, error)
	// ConfirmYesNo accepts y/yes (case-insensitive); anything else declines.
	ConfirmYesNo(prompt string) (bool, error)
	// SelectOne asks for exactly one of options by number
	SelectOne(title string, options []string) (string, error)
	// PromptSecret reads one hidden line (a password)
	PromptSecret(title string) (string, error)
	// Plain reports whether output is ANSI-free.
	Plain() bool
	// Out exposes the writer for streaming subprocess output.
	Out() io.Writer
	// In exposes the reader for interactive subprocesses.
	In() io.Reader
}

// Best-effort output writes: renderers never fail on IO because
// subprocesses stream to the same writers.
func writeLine(w io.Writer, s string) { _, _ = fmt.Fprintln(w, s) }

func write(w io.Writer, s string) { _, _ = fmt.Fprint(w, s) }

// Settings carries caller-resolved presentation config; ui never reads
// flags, env or config files.
type Settings struct {
	// Plain forces ANSI-free output (the CLI maps --plain / DOMUS_PLAIN /
	// the user config key onto it).
	Plain bool
	// Theme is "light", "dark" or "auto"; anything else (including "")
	// means auto: paint from terminal background detection.
	Theme string
}

// ColorEnv declares the environment variables color detection reads;
// undeclared ones go unheard, so the zero value means "strip to proven".
type ColorEnv struct {
	Term      string
	ColorTerm string
	NoColor   string
	CliColor  string
	CliForce  string
	TTYForce  string
	Tmux      string
}

// ColorEnvFrom collects the variables through getenv, at the edge.
func ColorEnvFrom(getenv func(string) string) ColorEnv {
	return ColorEnv{
		Term:      getenv("TERM"),
		ColorTerm: getenv("COLORTERM"),
		NoColor:   getenv("NO_COLOR"),
		CliColor:  getenv("CLICOLOR"),
		CliForce:  getenv("CLICOLOR_FORCE"),
		TTYForce:  getenv("TTY_FORCE"),
		Tmux:      getenv("TMUX"),
	}
}

// environ rebuilds the KEY=value list detection reads, skipping unset fields.
func (e ColorEnv) environ() []string {
	var out []string
	for _, kv := range [...]struct{ key, val string }{
		{"TERM", e.Term},
		{"COLORTERM", e.ColorTerm},
		{"NO_COLOR", e.NoColor},
		{"CLICOLOR", e.CliColor},
		{"CLICOLOR_FORCE", e.CliForce},
		{"TTY_FORCE", e.TTYForce},
		{"TMUX", e.Tmux},
	} {
		if kv.val != "" {
			out = append(out, kv.key+"="+kv.val)
		}
	}
	return out
}

// New builds a Renderer from s; ForcePlain's signals apply on top.
func New(s Settings, out io.Writer, in io.Reader, env ColorEnv) Renderer {
	if s.Plain || ForcePlain(out, env) {
		return NewPlain(out, in)
	}
	// Only auto pays for a live terminal-background query.
	darkBG := false
	if !ExplicitTheme(s.Theme) {
		darkBG = DetectDarkBackground(in, out)
	}
	return NewStyledWithStyles(out, in, StylesFor(s.Theme, darkBG), env)
}

// IsInteractive reports whether both streams are terminals; it gates
// raw-mode UIs like the huh wizards.
func IsInteractive(in io.Reader, out io.Writer) bool {
	inf, ok := in.(*os.File)
	if !ok {
		return false
	}
	outf, ok := out.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(inf.Fd())) && term.IsTerminal(int(outf.Fd()))
}

// IsTerminalReader reports whether in is a terminal — enough for the
// line-prompt accessibility mode even with stdout redirected.
func IsTerminalReader(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// ForcePlain reports whether the declared environment plus the stream
// leave no choice but plain: NO_COLOR set, or out is not a terminal.
func ForcePlain(out io.Writer, env ColorEnv) bool {
	if env.NoColor != "" {
		return true
	}
	if f, ok := out.(*os.File); ok {
		return !term.IsTerminal(int(f.Fd()))
	}
	return true
}

type styled struct {
	out    io.Writer
	cw     *colorprofile.Writer
	in     io.Reader
	br     *bufio.Reader
	ctx    context.Context // nil: prompt reads block until EOF (tests, pipes)
	styles Styles
}

// SetColorProfile pins the writer's color profile, bypassing detection.
func (r *styled) SetColorProfile(p colorprofile.Profile) { r.cw.Profile = p }

// NewStyled returns a lipgloss Renderer with auto palette detection.
func NewStyled(out io.Writer, in io.Reader, env ColorEnv) Renderer {
	return NewStyledWithStyles(out, in, DetectStyles(), env)
}

// NewStyledWithStyles returns a styled Renderer with explicit styles; env
// decides the writer's color profile.
func NewStyledWithStyles(out io.Writer, in io.Reader, s Styles, env ColorEnv) Renderer {
	return &styled{out: out, cw: colorprofile.NewWriter(out, env.environ()), in: in, br: lineReader(in), styles: s}
}

// WithContext wires the interrupt context into prompt reads.
func (r *styled) WithContext(ctx context.Context) { r.ctx = ctx }
func (r *plain) WithContext(ctx context.Context)  { r.ctx = ctx }

var (
	_ Interruptible      = (*styled)(nil)
	_ Interruptible      = (*plain)(nil)
	_ ColorProfileSetter = (*styled)(nil)
)

func (r *styled) Header(text string)       { writeLine(r.cw, r.styles.Header.Render(text)) }
func (r *styled) Step(text string)         { writeLine(r.cw, r.styles.Info.Render("==> "+text)) }
func (r *styled) Success(text string)      { writeLine(r.cw, r.styles.Success.Render("\u2713 "+text)) }
func (r *styled) Warn(text string)         { writeLine(r.cw, r.styles.Warn.Render("\u26a0 "+text)) }
func (r *styled) Error(text string)        { writeLine(r.cw, r.styles.Error.Render("\u2717 "+text)) }
func (r *styled) Note(text string)         { writeLine(r.cw, r.styles.Dim.Render(text)) }
func (r *styled) Info(text string) string  { return r.styles.Info.Render(text) }
func (r *styled) Faint(text string) string { return r.styles.Dim.Render(text) }
func (r *styled) Blank()                   { writeLine(r.cw, "") }
func (r *styled) Plain() bool              { return false }
func (r *styled) Out() io.Writer           { return r.cw }
func (r *styled) In() io.Reader            { return r.in }

func (r *styled) Table(t Table) {
	rows := t.Rows
	tbl := table.New().
		Headers(t.Headers...).
		Rows(rows...).
		Border(lipgloss.NormalBorder()).
		BorderStyle(r.styles.Border).
		Wrap(true).
		StyleFunc(func(row, col int) lipgloss.Style {
			switch {
			case row == table.HeaderRow:
				return r.styles.Header.Bold(true)
			case t.StatusCol >= 0 && col == t.StatusCol && row < len(rows):
				return lipgloss.NewStyle().Foreground(lipgloss.Color(r.styles.pal.statusColor(rows[row][col])))
			default:
				return lipgloss.NewStyle()
			}
		})

	if f, ok := r.out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil {
			tbl.Width(w)
		}
	}

	r.Blank()
	writeLine(r.cw, tbl.Render())
	r.Blank()
}

func (r *styled) ConfirmText(prompt, expected string) (bool, error) {
	write(r.cw, r.styles.Warn.Render(prompt))
	return readConfirm(r.br, r.ctx, expected)
}

func (r *styled) ConfirmYesNo(prompt string) (bool, error) {
	write(r.cw, r.styles.Warn.Render(prompt))
	return readConfirm(r.br, r.ctx, "y", "yes")
}

func (r *styled) SelectOne(title string, options []string) (string, error) {
	writeLine(r.cw, r.styles.Header.Render(title))
	return selectOne(r.cw, r.br, r.ctx, options)
}

func (r *styled) PromptSecret(title string) (string, error) {
	return readSecret(r.cw, r.in, r.br, r.ctx, title)
}

type plain struct {
	out io.Writer
	in  io.Reader
	br  *bufio.Reader
	ctx context.Context // nil: prompt reads block until EOF (tests, pipes)
}

// NewPlain returns an ANSI-free Renderer suitable for scripts, CI, and pipes.
func NewPlain(out io.Writer, in io.Reader) Renderer {
	return &plain{out: out, in: in, br: lineReader(in)}
}

func (r *plain) Header(text string)       { writeLine(r.out, text) }
func (r *plain) Step(text string)         { writeLine(r.out, "==> "+text) }
func (r *plain) Success(text string)      { writeLine(r.out, "OK: "+text) }
func (r *plain) Warn(text string)         { writeLine(r.out, "WARN: "+text) }
func (r *plain) Error(text string)        { writeLine(r.out, "ERROR: "+text) }
func (r *plain) Note(text string)         { writeLine(r.out, text) }
func (r *plain) Info(text string) string  { return text }
func (r *plain) Faint(text string) string { return text }
func (r *plain) Blank()                   { writeLine(r.out, "") }
func (r *plain) Plain() bool              { return true }
func (r *plain) Out() io.Writer           { return r.out }
func (r *plain) In() io.Reader            { return r.in }

func (r *plain) Table(t Table) {
	w := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	writeLine(w, strings.Join(t.Headers, "\t"))
	for _, row := range t.Rows {
		writeLine(w, strings.Join(row, "\t"))
	}
	w.Flush() //nolint:errcheck // best-effort output
}

func (r *plain) ConfirmText(prompt, expected string) (bool, error) {
	write(r.out, prompt)
	return readConfirm(r.br, r.ctx, expected)
}

func (r *plain) ConfirmYesNo(prompt string) (bool, error) {
	write(r.out, prompt)
	return readConfirm(r.br, r.ctx, "y", "yes")
}

func (r *plain) SelectOne(title string, options []string) (string, error) {
	writeLine(r.out, title)
	return selectOne(r.out, r.br, r.ctx, options)
}

func (r *plain) PromptSecret(title string) (string, error) {
	return readSecret(r.out, r.in, r.br, r.ctx, title)
}

// selectOne lists options numbered and reads one choice. Enter takes the
// first; a name matches case-insensitively; anything else (including EOF)
// answers "" so the caller declines rather than guessing.
func selectOne(w io.Writer, br *bufio.Reader, ctx context.Context, options []string) (string, error) {
	if len(options) == 0 {
		return "", nil
	}
	for i, opt := range options {
		writeLine(w, fmt.Sprintf("  %d) %s", i+1, opt))
	}
	write(w, fmt.Sprintf("Choose [1-%d] (Enter for 1): ", len(options)))
	line, ok, err := awaitLine(br, ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	if line == "" {
		return options[0], nil
	}
	for _, opt := range options {
		if strings.EqualFold(line, opt) {
			return opt, nil
		}
	}
	n, cerr := strconv.Atoi(line)
	if cerr != nil || n < 1 || n > len(options) {
		return "", nil
	}
	return options[n-1], nil
}

// readSecret prompts for one hidden line. On a terminal stdin it uses
// term.ReadPassword; anywhere else (pipes, tests) it degrades to a normal
// line read — the plain-mode contract already trusts the caller's stream.
func readSecret(w io.Writer, in io.Reader, br *bufio.Reader, ctx context.Context, title string) (string, error) {
	write(w, title+" (hidden): ")
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				writeLine(w, "")
				return "", ErrInterrupted
			}
		}
		pw, err := term.ReadPassword(int(f.Fd()))
		writeLine(w, "")
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(pw)), nil
	}
	line, _, err := awaitLine(br, ctx)
	return line, err
}

// lineReader wraps in for prompt reads; nil means "no interactive input"
// and prompts keep their default.
func lineReader(in io.Reader) *bufio.Reader {
	if in == nil {
		return nil
	}
	return bufio.NewReader(in)
}

// readLine returns the next trimmed line; ok=false at EOF or without an
// input stream.
func readLine(br *bufio.Reader) (string, bool) {
	if br == nil {
		return "", false
	}
	line, err := br.ReadString('\n')
	if line == "" && err != nil {
		return "", false
	}
	return strings.TrimSpace(line), true
}

// awaitLine is readLine with interrupt awareness; without a context the
// synchronous path keeps "EOF means default" for scripts and tests.
func awaitLine(br *bufio.Reader, ctx context.Context) (string, bool, error) {
	if br == nil {
		return "", false, nil
	}
	if ctx == nil {
		line, ok := readLine(br)
		return line, ok, nil
	}
	if err := ctx.Err(); err != nil {
		return "", false, ErrInterrupted
	}
	type answer struct {
		line string
		ok   bool
	}
	ch := make(chan answer, 1)
	go func() {
		line, ok := readLine(br)
		ch <- answer{line, ok}
	}()
	select {
	case <-ctx.Done():
		return "", false, ErrInterrupted
	case a := <-ch:
		return a.line, a.ok, nil
	}
}

// readConfirm matches one line against expected; EOF never confirms.
func readConfirm(br *bufio.Reader, ctx context.Context, expected ...string) (bool, error) {
	line, ok, err := awaitLine(br, ctx)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	for _, want := range expected {
		if strings.EqualFold(line, want) {
			return true, nil
		}
	}
	return false, nil
}
