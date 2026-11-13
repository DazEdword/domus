package ui

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlainRendererLines(t *testing.T) {
	var out bytes.Buffer
	r := NewPlain(&out, nil)

	r.Header("head")
	r.Step("doing")
	r.Success("done")
	r.Warn("careful")
	r.Error("boom")
	r.Note("note")

	got := out.String()
	assert.NotContains(t, got, "\x1b[", "plain output must contain no ANSI codes")
	assert.Contains(t, got, "head\n")
	assert.Contains(t, got, "==> doing\n")
	assert.Contains(t, got, "OK: done\n")
	assert.Contains(t, got, "WARN: careful\n")
	assert.Contains(t, got, "ERROR: boom\n")
	assert.Contains(t, got, "note\n")
}

func TestStyledRendererLines(t *testing.T) {
	var out bytes.Buffer
	r := NewStyled(&out, nil)

	r.Step("doing")
	r.Success("done")
	r.Warn("careful")
	r.Error("boom")

	got := out.String()
	assert.Contains(t, got, "==> doing")
	assert.Contains(t, got, "\u2713 done")
	assert.Contains(t, got, "\u26a0 careful")
	assert.Contains(t, got, "\u2717 boom")
}

func TestStyledRendererEmitsANSIWhenForced(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	var out bytes.Buffer
	r := NewStyled(&out, nil)

	r.Success("done")
	assert.Contains(t, out.String(), "\x1b[", "styled output should emit ANSI when color profile is active")
}

func TestPlainTable(t *testing.T) {
	var out bytes.Buffer
	r := NewPlain(&out, nil)

	r.Table(Table{
		Headers: []string{"NAME", "STATUS"},
		Rows: [][]string{
			{"testproject-auth-1", "running"},
			{"akalule-db-1", "exited"},
		},
		StatusCol: 1,
	})

	got := out.String()
	assert.NotContains(t, got, "\x1b[")
	lines := strings.Split(strings.TrimSpace(got), "\n")
	require.Len(t, lines, 3)
	assert.Contains(t, lines[0], "NAME")
	assert.Contains(t, lines[0], "STATUS")
	assert.Contains(t, lines[1], "testproject-auth-1")
	assert.Contains(t, lines[2], "exited")
}

func TestStyledTable(t *testing.T) {
	var out bytes.Buffer
	r := NewStyled(&out, nil)

	r.Table(Table{
		Headers: []string{"NAME", "SERVICE", "STATUS", "PORTS"},
		Rows: [][]string{
			{"testproject-auth-1", "authelia", "running", "9091"},
		},
		StatusCol: 2,
	})

	got := out.String()
	assert.Contains(t, got, "NAME")
	assert.Contains(t, got, "authelia")
	assert.Contains(t, got, "running")
}

func TestConfirm(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		confirm func(r Renderer) (bool, error)
		want    bool
	}{
		{"yes lowercase", "y\n", func(r Renderer) (bool, error) { return r.ConfirmYesNo("Proceed? ") }, true},
		{"yes uppercase", "Y\n", func(r Renderer) (bool, error) { return r.ConfirmYesNo("Proceed? ") }, true},
		{"yes word", "yes\n", func(r Renderer) (bool, error) { return r.ConfirmYesNo("Proceed? ") }, true},
		{"no", "n\n", func(r Renderer) (bool, error) { return r.ConfirmYesNo("Proceed? ") }, false},
		{"empty declines", "\n", func(r Renderer) (bool, error) { return r.ConfirmYesNo("Proceed? ") }, false},
		{"destroy exact", "destroy\n", func(r Renderer) (bool, error) { return r.ConfirmText("Type 'destroy': ", "destroy") }, true},
		{"destroy mismatch", "yes\n", func(r Renderer) (bool, error) { return r.ConfirmText("Type 'destroy': ", "destroy") }, false},
	}

	for _, renderers := range []struct {
		name string
		new  func(out io.Writer, in io.Reader) Renderer
	}{
		{"plain", NewPlain},
		{"styled", NewStyled},
	} {
		for _, tc := range cases {
			t.Run(renderers.name+"/"+tc.name, func(t *testing.T) {
				var out bytes.Buffer
				r := renderers.new(&out, strings.NewReader(tc.input))

				got, err := tc.confirm(r)
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	}
}

func TestConfirmNilReaderDeclines(t *testing.T) {
	var out bytes.Buffer
	r := NewPlain(&out, nil)

	ok, err := r.ConfirmYesNo("Proceed? ")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestIsPlain(t *testing.T) {
	cases := []struct {
		name    string
		plain   bool
		noColor string
		want    bool
	}{
		{"flag plain", true, "", true},
		{"no color", false, "1", true},
		{"default non-tty writer", false, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := viper.New()
			cfg.Set("plain", tc.plain)
			if tc.noColor != "" {
				t.Setenv("NO_COLOR", tc.noColor)
			}

			var out bytes.Buffer
			assert.Equal(t, tc.want, IsPlain(cfg, &out))
		})
	}
}

// TestIsInteractiveRequiresTerminalStreams pins the gate that keeps the huh
// wizard off scripted paths: neither byte-backed streams nor ordinary files
// (here /dev/null, deterministic even when `go test` runs in a terminal)
// count as a terminal.
func TestIsInteractiveRequiresTerminalStreams(t *testing.T) {
	cases := []struct {
		name string
		file bool // use /dev/null (a non-terminal *os.File) for both streams
	}{
		{"byte streams", false},
		{"files but not a terminal", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in io.Reader
			var out io.Writer
			if tc.file {
				f, err := os.Open(os.DevNull)
				require.NoError(t, err)
				t.Cleanup(func() { _ = f.Close() })
				in, out = f, f
			} else {
				in, out = strings.NewReader("y\n"), &bytes.Buffer{}
			}
			assert.False(t, IsInteractive(in, out))
		})
	}
}

func TestNewSelectsRenderer(t *testing.T) {
	cfg := viper.New()
	cfg.Set("plain", true)
	var out bytes.Buffer

	assert.True(t, New(cfg, &out, nil).Plain())

	cfg.Set("plain", false)
	t.Setenv("NO_COLOR", "")
	// bytes.Buffer is not a terminal, so styled falls back to plain.
	assert.True(t, New(cfg, &out, nil).Plain())
}

// TestPromptsAbortOnInterrupt pins the Ctrl+C contract: once an interrupt
// context is wired (the CLI does this in PersistentPreRunE), every prompt
// must fail with ErrInterrupted instead of hanging on blocked stdin. The
// main binary traps SIGINT via signal.NotifyContext, so without this the
// default "kill the process" behavior never fires and interactive commands
// become unkillable.
func TestPromptsAbortOnInterrupt(t *testing.T) {
	cases := []struct {
		name string
		ask  func(r Renderer) error
	}{
		{"ConfirmYesNo", func(r Renderer) error { _, err := r.ConfirmYesNo("q"); return err }},
		{"ConfirmText", func(r Renderer) error { _, err := r.ConfirmText("q", "destroy"); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The write half stays open: the read must block on input, not
			// hit EOF, so only the interrupt can release it.
			in, keep, err := os.Pipe()
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = in.Close()
				_ = keep.Close()
			})

			ctx, cancel := context.WithCancel(context.Background())
			r := NewPlain(io.Discard, in)
			r.(Interruptible).WithContext(ctx)

			errCh := make(chan error, 1)
			go func() { errCh <- tc.ask(r) }()

			cancel()
			select {
			case err := <-errCh:
				require.ErrorIs(t, err, ErrInterrupted)
			case <-time.After(2 * time.Second):
				t.Fatal("prompt still blocked after interrupt")
			}
		})
	}
}
