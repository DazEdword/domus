package cli

// The terminal walk adapter: how the terminal asks and prints. The walk
// core itself is tested in internal/app against a scripted WalkUI.

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stageOffer is the generation row's offer shape.
func stageOffer() app.Offer {
	return app.Offer{
		Title:   "Run project generation?",
		Purpose: "Rebuilds the deploy/ tree from project.yaml.",
		Detail:  "56 generated file(s) drift from project.yaml/payload",
		Affirm:  "Run",
	}
}

// y runs, n skips, enter (like EOF) declines.
func TestTerminalWalkAskAnswers(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want bool
	}{
		{"no skips", "n\n", false},
		{"yes runs", "y\n", true},
		{"enter never runs", "\n", false},
		{"eof never runs", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := terminalWalk{
				render: ui.NewPlain(&out, strings.NewReader(tc.in)),
				forms: forms.New(context.Background(), forms.Options{
					Accessible: true,
					Input:      strings.NewReader(tc.in),
					Output:     &out,
				}),
			}

			got, err := w.Ask(stageOffer())
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Contains(t, out.String(), "Run project generation?",
				"the question carries its own meaning, not a bracket of keys")
		})
	}
}

// Line prompts print the offer's supporting text as ordinary output.
func TestTerminalWalkAskAccessibleKeepsTheDetail(t *testing.T) {
	var out bytes.Buffer
	w := terminalWalk{
		render: ui.NewPlain(&out, strings.NewReader("y\n")),
		forms: forms.New(context.Background(), forms.Options{
			Accessible: true,
			Input:      strings.NewReader("y\n"),
			Output:     &out,
		}),
	}

	run, err := w.Ask(stageOffer())
	require.NoError(t, err)
	require.True(t, run)
	got := out.String()
	assert.Contains(t, got, "Rebuilds the deploy/ tree from project.yaml.",
		"what saying yes does, in human terms")
	assert.Contains(t, got, "56 generated file(s) drift from project.yaml/payload",
		"and what the checker actually found")
}

// The map is a block: the offers that follow it must not sit flush
// against its last row.
func TestTerminalWalkShowLeavesRoomAfterTheMap(t *testing.T) {
	var out bytes.Buffer
	w := terminalWalk{render: ui.NewPlain(&out, strings.NewReader(""))}

	w.Show(onboard.Report{{Stage: onboard.Project, Status: onboard.Done, Detail: "project.yaml loads"}})

	got := out.String()
	assert.True(t, strings.HasPrefix(got, "\n"), "and room before it")
	assert.Contains(t, got, "project.yaml loads\n")
	assert.True(t, strings.HasSuffix(got, "\n\n"), "the map closes with a blank line")
}

// Ctrl+C at an offer is the walk's stop, never a reported error.
func TestTerminalWalkAskInterruptedAborts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out bytes.Buffer
	w := terminalWalk{
		render: ui.NewPlain(&out, strings.NewReader("")),
		forms:  forms.New(ctx, forms.Options{Accessible: true, Input: strings.NewReader(""), Output: &out}),
	}

	run, err := w.Ask(stageOffer())
	assert.False(t, run, "an interrupted offer is never a yes")
	assert.ErrorIs(t, err, forms.ErrAborted)
}
