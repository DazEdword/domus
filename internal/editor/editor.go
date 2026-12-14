// Package editor resolves the user's editor — $VISUAL then $EDITOR, falling
// back to vi (the universal convention) — and opens a file in it. The
// resolution is shared by every domus flow that hands a file to a human:
// `config edit` launches the editor itself (Open), while flows that delegate
// launching to a subprocess (sops) take the resolved value via Value so the
// answer is identical everywhere.
//
// The resolved value is passed through verbatim: the editor's arguments are
// the user's business. One consequence for GUI editors — relays like VS Code
// hand the file to a running instance and return immediately, so the caller
// sees an untouched file and any later edits are lost when the temp file is
// deleted. Configure the wait flag yourself:
//
//	export EDITOR="code --wait"   # likewise codium, subl, atom, gedit, bbedit
package editor

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
)

// Command returns the editor as program plus arguments: $VISUAL then
// $EDITOR (whitespace-split, so multi-word editors like "code --wait" work),
// falling back to vi.
func Command() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return strings.Fields(v)
		}
	}
	return []string{"vi"}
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
