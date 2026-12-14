// Package editor resolves the user's editor — $VISUAL then $EDITOR, falling
// back to vi (the universal convention) — and opens a file in it. The
// resolution is shared by every domus flow that hands a file to a human:
// `config edit` launches the editor itself (Open), while flows that delegate
// launching to a subprocess (sops) take the resolved value via Value so the
// answer is identical everywhere. Known GUI editors are normalized with
// their wait flag so every flow blocks until the file is actually closed.
package editor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
)

var guiWaitFlags = map[string]string{
	"code":              "--wait",
	"code-insiders":     "--wait",
	"codium":            "--wait",
	"codium-insiders":   "--wait",
	"vscodium":          "--wait",
	"subl":              "--wait",
	"sublime_text":      "--wait",
	"atom":              "--wait",
	"gedit":             "--wait",
	"gnome-text-editor": "--wait",
	"bbedit":            "--wait",
}

// Command returns the editor as program plus arguments: $VISUAL then
// $EDITOR (whitespace-split, so multi-word editors like "code -w" work),
// falling back to vi.
func Command() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return withWaitFlag(strings.Fields(v))
		}
	}
	return []string{"vi"}
}

// withWaitFlag appends the wait flag for known GUI editors that do not
// already carry one.
func withWaitFlag(words []string) []string {
	flag, isGUI := guiWaitFlags[filepath.Base(words[0])]
	if !isGUI || hasWaitFlag(words[1:]) {
		return words
	}
	return append(words, flag)
}

func hasWaitFlag(args []string) bool {
	for _, a := range args {
		if a == "-w" || a == "--wait" {
			return true
		}
	}
	return false
}

// Value returns the resolved editor as a single string, for subprocesses
// that parse the EDITOR/VISUAL variables themselves (e.g. sops).
func Value() string {
	return strings.Join(Command(), " ")
}

// Open runs the resolved editor on path, wired to the caller's streams so
// a terminal editor takes over the screen and Ctrl+C reaches it.
func Open(ctx context.Context, streams console.Streams, path string) error {
	words := Command()
	runner := &command.Manager{}
	if err := runner.RunStream(ctx, command.StreamOptions{
		Stdin:  streams.In(),
		Stdout: streams.Out(),
		Stderr: streams.Err(),
	}, words[0], append(words[1:], path)...); err != nil {
		return fmt.Errorf("failed to run editor %q: %w", words[0], err)
	}
	return nil
}
