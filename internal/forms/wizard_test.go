package forms

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"charm.land/huh/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lines is an accessible session driven by script.
func lines(script string) (*Session, *bytes.Buffer) {
	var out bytes.Buffer
	return New(context.Background(), Options{
		Accessible: true,
		Input:      strings.NewReader(script),
		Output:     &out,
	}), &out
}

func TestWizardAccessibleRunsStepsInOrderHonoringHide(t *testing.T) {
	s, _ := lines("one\ntwo\n")

	var order []string
	err := s.Wizard(
		Step{Title: "first", Fields: func() []huh.Field {
			order = append(order, "fields:first")
			return []huh.Field{s.Input("q1", new(string))}
		}},
		Step{Title: "hidden", Hide: func() bool { return true }, Fields: func() []huh.Field {
			t.Fatal("hidden step must never build fields or prompt")
			return nil
		}},
		Step{Title: "second", Fields: func() []huh.Field {
			order = append(order, "fields:second")
			return []huh.Field{s.Input("q2", new(string))}
		}},
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"fields:first", "fields:second"}, order,
		"visible steps prompt in order, hidden ones never render")
}

func TestWizardAccessibleHideIsJudgedAtStepEntry(t *testing.T) {
	// A plain-bound input answers step one; step two's Hide reads that
	// value at entry. No change hook involved: line mode settles each
	// group before the next is judged.
	s, _ := lines("yes\n")

	reached := false
	var answer string
	err := s.Wizard(
		Step{Fields: func() []huh.Field { return []huh.Field{s.Input("name", &answer)} }},
		Step{Hide: func() bool { return answer == "yes" }, Fields: func() []huh.Field {
			reached = true
			return nil
		}},
	)
	require.NoError(t, err)
	assert.False(t, reached, "a step hidden by the settled answer must not prompt")
}

func TestWizardAbortsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := New(ctx, Options{Accessible: true, Output: io.Discard})

	err := s.Wizard(Step{Fields: func() []huh.Field {
		t.Fatal("no fields on a dead session")
		return nil
	}})
	assert.ErrorIs(t, err, ErrAborted)
}

func TestWizardWithoutPromptedStepsIsANoOp(t *testing.T) {
	s, _ := lines("")

	err := s.Wizard(
		Step{Title: "no fields"},
		Step{Title: "empty", Fields: func() []huh.Field { return nil }},
		Step{Title: "hidden", Hide: func() bool { return true },
			Fields: func() []huh.Field { return []huh.Field{s.Input("q", new(string))} }},
	)
	require.NoError(t, err, "nothing to prompt means nothing to answer")
}

func TestLiveNoteSeedsItsDescriptionForLineMode(t *testing.T) {
	subject := "alpha"
	note := LiveNote("Review", strings.ToUpper(subject), func() string { return strings.ToUpper(subject) }, &subject)

	var out bytes.Buffer
	require.NoError(t, note.RunAccessible(&out, strings.NewReader("")))
	assert.Contains(t, out.String(), "ALPHA", "the seed text prints in accessible mode even though the func never refreshes there")
}
