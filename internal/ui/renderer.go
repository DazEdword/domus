package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"github.com/dazedword/domus/internal/console"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

// ErrInterrupted reports that a prompt was aborted by Ctrl+C (the process
// interrupt context was cancelled). Without it a blocked stdin read would
// hang the CLI forever: the signal is captured by signal.NotifyContext, so
// the default "kill the process" action never fires.
var ErrInterrupted = errors.New("interrupted")

// Interruptible is implemented by renderers whose prompt reads honor context
// cancellation. The CLI wires the process interrupt (Ctrl+C / SIGTERM)
// through WithContext so interactive commands exit on the first press.
type Interruptible interface {
	WithContext(ctx context.Context)
}

// The terminal renderers satisfy the services' presentation-agnostic
// progress contract, so the CLI can hand its active Renderer straight to
// internal services without an adapter.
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
	Blank()
	Table(t Table)
	// Checklist renders derived status rows: marker, label, detail and an
	// indented completing-command hint per open row (see internal/onboard
	// for the verdict semantics; the mapping lives in the CLI).
	Checklist(rows []CheckRow)
	// ConfirmText requires the user to type expected verbatim (e.g. "destroy").
	ConfirmText(prompt, expected string) (bool, error)
	// ConfirmYesNo accepts y/yes (case-insensitive); anything else declines.
	ConfirmYesNo(prompt string) (bool, error)
	// Choose asks a bracketed multi-choice question. The default choice
	// answers an empty line; input that dies reports ErrNoInput, a
	// cancelled context ErrInterrupted, and unrecognised answers are
	// simply re-asked.
	Choose(prompt string, choices ...Choice) (Choice, error)
	// Plain reports whether this renderer emits ANSI-free output.
	Plain() bool
	// Out exposes the underlying writer for streaming subprocess output.
	Out() io.Writer
	// In exposes the underlying reader for interactive subprocesses.
	In() io.Reader
}

// writeLine and write perform best-effort output writes; renderers never
// fail on IO errors because subprocesses stream to the same writers.
func writeLine(w io.Writer, s string) { _, _ = fmt.Fprintln(w, s) }

func write(w io.Writer, s string) { _, _ = fmt.Fprint(w, s) }

// New builds a Renderer honoring the plain-mode settings in cfg: the plain
// key (flag/env/config), the NO_COLOR environment variable, or a non-TTY
// output writer all force plain mode. The theme key ("light"/"dark"/"auto")
// overrides terminal background detection for styled output.
func New(cfg *viper.Viper, out io.Writer, in io.Reader) Renderer {
	if IsPlain(cfg, out) {
		return NewPlain(out, in)
	}
	theme := ""
	if cfg != nil {
		theme = cfg.GetString("theme")
	}
	return NewStyledWithStyles(out, in, StylesFor(theme))
}

// IsInteractive reports whether BOTH streams are attached to a terminal.
// It gates interactive-only UIs: the init wizard (huh forms) needs a real
// input file for raw keypresses, so without one `domus init` refuses to
// run and points at hand-editing project.yaml instead.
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

// IsTerminalReader reports whether in is attached to a terminal. The
// wizard's accessibility mode prompts line-by-line and never paints raw
// forms, so a terminal stdin (plus --plain) is enough to run it even
// when stdout is redirected; a pipe cannot answer questions.
func IsTerminalReader(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// IsPlain reports whether output should be plain for the given config/writer.
func IsPlain(cfg *viper.Viper, out io.Writer) bool {
	if cfg != nil && cfg.GetBool("plain") {
		return true
	}
	if os.Getenv("NO_COLOR") != "" {
		return true
	}
	if f, ok := out.(*os.File); ok {
		return !term.IsTerminal(int(f.Fd()))
	}
	return true
}

type styled struct {
	out    io.Writer
	in     io.Reader
	br     *bufio.Reader
	ctx    context.Context // nil: prompt reads block until EOF (tests, pipes)
	styles Styles
}

// NewStyled returns a lipgloss-rendered Renderer using terminal background
// auto-detection for the palette.
func NewStyled(out io.Writer, in io.Reader) Renderer {
	return NewStyledWithStyles(out, in, DetectStyles())
}

// NewStyledWithStyles returns a lipgloss-rendered Renderer with explicit
// styles, as resolved from the CLI theme config.
func NewStyledWithStyles(out io.Writer, in io.Reader, s Styles) Renderer {
	return &styled{out: out, in: in, br: lineReader(in), styles: s}
}

// WithContext wires an interrupt context into the renderer's prompt reads,
// so Ctrl+C surfaces ErrInterrupted instead of hanging on blocked stdin.
func (r *styled) WithContext(ctx context.Context) { r.ctx = ctx }
func (r *plain) WithContext(ctx context.Context)  { r.ctx = ctx }

var (
	_ Interruptible = (*styled)(nil)
	_ Interruptible = (*plain)(nil)
)

func (r *styled) Header(text string)  { writeLine(r.out, r.styles.Header.Render(text)) }
func (r *styled) Step(text string)    { writeLine(r.out, r.styles.Info.Render("==> "+text)) }
func (r *styled) Success(text string) { writeLine(r.out, r.styles.Success.Render("\u2713 "+text)) }
func (r *styled) Warn(text string)    { writeLine(r.out, r.styles.Warn.Render("\u26a0 "+text)) }
func (r *styled) Error(text string)   { writeLine(r.out, r.styles.Error.Render("\u2717 "+text)) }
func (r *styled) Note(text string)    { writeLine(r.out, r.styles.Dim.Render(text)) }
func (r *styled) Blank()              { writeLine(r.out, "") }
func (r *styled) Plain() bool         { return false }
func (r *styled) Out() io.Writer      { return r.out }
func (r *styled) In() io.Reader       { return r.in }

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
			case row == -1:
				return r.styles.Header.Bold(true)
			case t.StatusCol >= 0 && col == t.StatusCol && row < len(rows):
				return lipgloss.NewStyle().Foreground(r.styles.pal.statusColor(rows[row][col]))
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
	writeLine(r.out, tbl.Render())
	r.Blank()
}

func (r *styled) ConfirmText(prompt, expected string) (bool, error) {
	write(r.out, r.styles.Warn.Render(prompt))
	return readConfirm(r.br, r.ctx, expected)
}

func (r *styled) ConfirmYesNo(prompt string) (bool, error) {
	write(r.out, r.styles.Warn.Render(prompt))
	return readConfirm(r.br, r.ctx, "y", "yes")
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

func (r *plain) Header(text string)  { writeLine(r.out, text) }
func (r *plain) Step(text string)    { writeLine(r.out, "==> "+text) }
func (r *plain) Success(text string) { writeLine(r.out, "OK: "+text) }
func (r *plain) Warn(text string)    { writeLine(r.out, "WARN: "+text) }
func (r *plain) Error(text string)   { writeLine(r.out, "ERROR: "+text) }
func (r *plain) Note(text string)    { writeLine(r.out, text) }
func (r *plain) Blank()              { writeLine(r.out, "") }
func (r *plain) Plain() bool         { return true }
func (r *plain) Out() io.Writer      { return r.out }
func (r *plain) In() io.Reader       { return r.in }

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

// lineReader wraps in for prompt reads; nil passes through as nil, which
// prompts treat as "no interactive input" (they return their default).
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

// awaitLine is readLine with interrupt awareness: when a context is wired
// (see Interruptible) Ctrl+C aborts the blocked read with ErrInterrupted
// instead of hanging the prompt forever. Without a context the synchronous
// path is kept, preserving "EOF means default" for scripts and tests. The
// buffered channel lets the spawned reader finish even after we give up.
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

// readConfirm reads one line and matches it against expected
// (case-insensitive). EOF or missing input means "not confirmed" so CI and
// piped runs never hang or approve implicitly.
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
