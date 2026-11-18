// The use cases behind `domus config`: the policies the commands enforce —
// never clobbering an existing file on init, seeding-then-editing-then-
// validating on edit — expressed as results the CLI edge renders. This is
// the half that decides; internal/cli/config.go is the half that talks.
// The store primitives they build on (Read/Write/Exists/Validate) live in
// userconfig.go; single-key edits are Set in set.go.

package config

import (
	"context"

	"github.com/dazedword/domus/internal/console"
)

// Editor opens a file in place for the user — implemented by
// internal/editor.Open at the CLI edge, injectable with a fake in tests:
// this package never spawns processes itself.
type Editor func(ctx context.Context, streams console.Streams, path string) error

// InitAction reports what Init did with the file, so the caller renders the
// matching receipt without re-implementing the clobber policy.
type InitAction int

const (
	// InitCreated means no file existed and documented defaults were written.
	InitCreated InitAction = iota
	// InitUnchanged means a file was already there and was left alone.
	InitUnchanged
	// InitOverwritten means an existing file was replaced on purpose (force).
	InitOverwritten
)

// Init creates the user config file with documented defaults. An existing
// file is never clobbered unless force is set — that is 'domus config
// init's contract, stated here once so the CLI only decides how to say it.
func (s *Store) Init(path string, force bool) (InitAction, error) {
	existed := s.Exists(path)
	if existed && !force {
		return InitUnchanged, nil
	}
	if err := s.Write(path, Defaults()); err != nil {
		return InitCreated, err
	}
	if existed {
		return InitOverwritten, nil
	}
	return InitCreated, nil
}

// EditResult reports what an edit round did, so the CLI can render the
// outcome after the editor handed the screen back.
type EditResult struct {
	// Seeded means the file was absent and got documented defaults first.
	Seeded bool
	// Invalid is the schema error of the saved file, or nil when it is
	// sound. It travels as a value, not an error: the user must still see
	// the guidance lines, and the CLI decides the exit status.
	Invalid error
}

// Edit runs 'domus config edit': seed an absent file with documented
// defaults (announced through prog), open it with the user's editor, then
// validate what came back — a typo or unknown key left in the editor is
// reported instead of surviving to break every later run. Launch failures
// return an error; a failed validation does not, it rides in the result.
func (s *Store) Edit(ctx context.Context, path string, prog console.Progress, streams console.Streams, open Editor) (EditResult, error) {
	seeded, err := s.EnsureAt(path)
	if err != nil {
		return EditResult{}, err
	}
	res := EditResult{Seeded: seeded}
	if seeded {
		prog.Note("Created " + path + " with documented defaults — opening it.")
	}

	prog.Step("Editing " + path)
	if err := open(ctx, streams, path); err != nil {
		return res, err
	}

	res.Invalid = s.Validate(path)
	return res, nil
}
