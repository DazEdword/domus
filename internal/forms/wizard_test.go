package forms

import (
	"bytes"
	"context"
	"errors"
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

func TestWizardAccessibleRunsStepsInOrderHonoringSkip(t *testing.T) {
	s, _ := lines("one\ntwo\n")

	var order []string
	err := s.Wizard(
		Step{Title: "first", Fields: func() []huh.Field {
			order = append(order, "fields:first")
			return []huh.Field{s.Input("q1", new(string))}
		}, Save: func() error { order = append(order, "save:first"); return nil }},
		Step{Title: "hidden", Skip: func() bool { return true }, Fields: func() []huh.Field {
			t.Fatal("skipped step must never build fields or prompt")
			return nil
		}, Save: func() error { t.Fatal("skipped step must never save"); return nil }},
		Step{Title: "second", Fields: func() []huh.Field {
			order = append(order, "fields:second")
			return []huh.Field{s.Input("q2", new(string))}
		}, Save: func() error { order = append(order, "save:second"); return nil }},
	)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"fields:first", "save:first",
		"fields:second", "save:second",
	}, order, "visible steps run their fields then Save, in order, skipping hidden ones")
}

func TestWizardAccessibleSkipIsJudgedAtStepEntry(t *testing.T) {
	s, _ := lines("x\n")

	hidden := false
	reached := false
	var name string
	err := s.Wizard(
		Step{Fields: func() []huh.Field {
			return []huh.Field{s.SyncInput(s.Input("name", &name), &name, func() { hidden = true })}
		}},
		Step{Skip: func() bool { return hidden }, Fields: func() []huh.Field {
			reached = true
			return nil
		}},
	)
	require.NoError(t, err)
	assert.False(t, reached, "a step hidden by earlier answers must not prompt")
}

func TestWizardSaveErrorAbortsTheFlow(t *testing.T) {
	s, _ := lines("a\n")
	boom := errors.New("stage failed")

	second := false
	err := s.Wizard(
		Step{Fields: func() []huh.Field { return []huh.Field{s.Input("q", new(string))} },
			Save: func() error { return boom }},
		Step{Fields: func() []huh.Field { second = true; return nil }},
	)
	assert.ErrorIs(t, err, boom)
	assert.False(t, second, "a failing Save stops the walk before later steps")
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

func TestWizardEOFFallsToStepGuards(t *testing.T) {
	// Line prompts answer EOF with the current value rather than erroring,
	// so a dead terminal is caught by the step's Save guard, not the form.
	s, _ := lines("")
	var value string
	err := s.Wizard(Step{
		Fields: func() []huh.Field { return []huh.Field{s.RequiredInput("q", &value)} },
		Save: func() error {
			if strings.TrimSpace(value) == "" {
				return errors.New("input closed while answering q")
			}
			return nil
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "input closed")
}

func TestSyncAccessorDerivesOnLinePromptEdits(t *testing.T) {
	// The bound pointer is written through the accessor by the line read,
	// so the sync rides along — the plain-mode half of the accessor trick.
	s, _ := lines("typed\n")
	var bound, derived string
	calls := 0
	err := s.Wizard(Step{Fields: func() []huh.Field {
		return []huh.Field{s.SyncInput(s.Input("q", &bound), &bound, func() {
			calls++
			derived = strings.ToUpper(bound)
		})}
	}})
	require.NoError(t, err)
	assert.Equal(t, "typed", bound)
	assert.Equal(t, "TYPED", derived)
	assert.Equal(t, 1, calls)
}

func TestSyncAccessorLeavesUntouchedFieldsAlone(t *testing.T) {
	s, _ := lines("\n")
	var bound, derived string
	err := s.Wizard(Step{Fields: func() []huh.Field {
		return []huh.Field{s.SyncInput(s.Input("q", &bound), &bound, func() { derived = bound })}
	}})
	require.NoError(t, err)
	// The prompt answers through the accessor even when nothing is typed.
	assert.Equal(t, "", bound)
	assert.Equal(t, "", derived)
}

func TestSyncConfirmAndSelectDriveDerivations(t *testing.T) {
	s, _ := lines("y\n2\n")
	enabled := false
	choice := "a"
	follows := ""
	err := s.Wizard(Step{Fields: func() []huh.Field {
		return []huh.Field{
			s.SyncConfirm(huh.NewConfirm().Title("on?").Value(&enabled), &enabled,
				func() { follows = "on=" + choice }),
			SyncSelect(s, huh.NewSelect[string]().Title("pick").Options(
				huh.NewOption("ay", "a"), huh.NewOption("bee", "b")).Value(&choice),
				&choice, func() { follows = "on=" + choice }),
		}
	}})
	require.NoError(t, err)
	assert.True(t, enabled)
	assert.Equal(t, "b", choice)
	assert.Equal(t, "on=b", follows, "the select's registered sync ran at step exit, seeing the settled choice")
}

func TestLiveNoteSeedsItsDescriptionForLineMode(t *testing.T) {
	subject := "alpha"
	note := LiveNote("Review", strings.ToUpper(subject), func() string { return strings.ToUpper(subject) }, &subject)

	var out bytes.Buffer
	require.NoError(t, note.RunAccessible(&out, strings.NewReader("")))
	assert.Contains(t, out.String(), "ALPHA", "the seed text prints in accessible mode even though the func never refreshes there")
}
