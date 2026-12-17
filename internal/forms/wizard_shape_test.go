package forms

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Shape tests pin the styled contract — group per stage, hides that track
// answers, back via PrevGroup — through huh's public navigation API only.

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?<>]*[a-zA-Z$]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// currentMarker: which field title is on screen (only the selected group
// renders, so exactly one matches).
func currentMarker(form *huh.Form, markers []string) string {
	view := stripANSI(form.View())
	for _, m := range markers {
		if strings.Contains(view, m) {
			return m
		}
	}
	return ""
}

// walkNext advances via NextGroup until the form quits, returning the
// stages visited in order.
func walkNext(t *testing.T, form *huh.Form, markers []string) []string {
	t.Helper()
	var seen []string
	for i := 0; i < 2*len(markers)+3; i++ {
		m := currentMarker(form, markers)
		if m == "" {
			return seen // view empty: form committed
		}
		seen = append(seen, m)
		pumpCmd(t, form, form.NextGroup())
	}
	t.Fatal("walk did not terminate: form feeds itself")
	return nil
}

// pumpCmd runs a navigation command's message back through the form.
func pumpCmd(t *testing.T, form *huh.Form, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		form.Update(msg)
	}
}

func TestStyledFormOneGroupPerPromptedStage(t *testing.T) {
	s := New(context.Background(), Options{})
	v := "x"
	steps := []Step{
		{Title: "A", Fields: func() []huh.Field { return []huh.Field{s.Input("q1", &v)} }},
		{Title: "no fields"},
		{Title: "empty fields", Fields: func() []huh.Field { return []huh.Field{} }},
		{Title: "B", Hide: func() bool { return true }, Fields: func() []huh.Field { return []huh.Field{s.Input("q2", &v)} }},
		{Title: "C", Fields: func() []huh.Field { return []huh.Field{s.Input("q3", &v)} }},
	}

	form, ok := s.styledForm(steps)
	require.True(t, ok)
	form.Init()

	assert.Equal(t, []string{"q1", "q3"}, walkNext(t, form, []string{"q1", "q2", "q3"}),
		"stages without fields produce no group; a hidden stage is never visited")
}

func TestStyledFormHideAndBackTrackAnswers(t *testing.T) {
	s := New(context.Background(), Options{})
	count := 2
	names := []string{"", "", "", ""}

	memberSteps := func() []Step {
		var steps []Step
		for i := range names {
			i := i
			steps = append(steps, Step{
				Title:  "member",
				Hide:   func() bool { return i >= count },
				Fields: func() []huh.Field { return []huh.Field{s.Input("m"+string(rune('0'+i)), &names[i])} },
			})
		}
		return steps
	}
	markers := []string{"m0", "m1", "m2", "m3"}

	form, ok := s.styledForm(memberSteps())
	require.True(t, ok)
	form.Init()

	// hides flip live: count 2 visits only m0-m1…
	seen := walkNext(t, form, markers)
	assert.Equal(t, []string{"m0", "m1"}, seen, "a 2-member family visits exactly two member stages")

	form, ok = s.styledForm(memberSteps())
	require.True(t, ok)
	form.Init()
	require.Equal(t, "m0", currentMarker(form, markers))

	// …raising it mid-walk makes m2 walkable without rebuilding…
	count = 4
	pumpCmd(t, form, form.NextGroup())
	pumpCmd(t, form, form.NextGroup())
	assert.Equal(t, "m2", currentMarker(form, markers), "stages revealed by the raised count are walkable")

	pumpCmd(t, form, form.PrevGroup())
	assert.Equal(t, "m1", currentMarker(form, markers), "PrevGroup goes back")

	// …and shrinking again hides them on the forward walk.
	pumpCmd(t, form, form.PrevGroup())
	assert.Equal(t, "m0", currentMarker(form, markers))
	count = 2
	seen = walkNext(t, form, markers)
	assert.Equal(t, []string{"m0", "m1"}, seen, "hidden stages are skipped again going forward")
}

func TestStyledFormFooterAdvertisesBack(t *testing.T) {
	s := New(context.Background(), Options{})
	var a, b, c string
	p := newPumper(t, s, []Step{
		{Title: "one", Fields: func() []huh.Field {
			return []huh.Field{s.Input("q1a", &a), s.Input("q1b", &b)}
		}},
		{Title: "two", Fields: func() []huh.Field { return []huh.Field{s.Input("q2", &c)} }},
	})
	p.key(t, tea.WindowSizeMsg{Width: 80, Height: 24})

	// help bindings are position-gated: mid-form says next, never submit.
	view := stripANSI(p.form.View())
	assert.Contains(t, view, "next", "the footer teaches advancing")
	assert.NotContains(t, view, "submit", "mid-form the footer never claims Enter submits")

	p.key(t, tea.KeyPressMsg{Code: tea.KeyTab}) // q1a -> q1b
	p.key(t, tea.KeyPressMsg{Code: tea.KeyTab}) // group one -> group two
	view = stripANSI(p.form.View())
	assert.Contains(t, view, "back")
	assert.Contains(t, view, "submit", "on the last field Enter means submit")
	assert.NotContains(t, view, "next")
}

func TestKeyMapFooterIsHonest(t *testing.T) {
	k := keyMap()

	check := func(what string, next, prev, submit key.Binding) {
		t.Helper()
		assert.Equal(t, []string{"enter", "tab", "down"}, next.Keys(), what+" next keys")
		assert.Contains(t, next.Keys(), next.Help().Key, what+" next help names a bound key")
		assert.Equal(t, []string{"shift+tab", "up"}, prev.Keys(), what+" prev keys")
		assert.Contains(t, prev.Keys(), prev.Help().Key, what+" prev help names a bound key")
		assert.Equal(t, "back", prev.Help().Desc, what+" advertises going back")

		// Regression guard: on the form's last field Next is
		// position-disabled — Submit must keep its Enter binding or the
		// key dies there (walk offers, wizard reviews).
		assert.True(t, submit.Enabled(), what+" submit must stay bound: it is Enter on the last field")
		assert.Contains(t, submit.Keys(), "enter", what+" submit answers Enter")
	}

	check("input", k.Input.Next, k.Input.Prev, k.Input.Submit)
	check("confirm", k.Confirm.Next, k.Confirm.Prev, k.Confirm.Submit)
	check("note", k.Note.Next, k.Note.Prev, k.Note.Submit)
}

// TestStyledFormEnterSubmitsLastField: the onboard-offer shape (single
// group, single confirm) must submit on Enter.
func TestStyledFormEnterSubmitsLastField(t *testing.T) {
	s := New(context.Background(), Options{})
	run := false
	steps := []Step{{
		Title:  "offer",
		Fields: func() []huh.Field { return []huh.Field{huh.NewConfirm().Title("do it?").Value(&run)} },
	}}

	p := newPumper(t, s, steps)
	p.key(t, tea.WindowSizeMsg{Width: 80, Height: 24})
	p.key(t, tea.KeyPressMsg{Code: tea.KeyEnter})

	assert.Equal(t, "", stripANSI(p.form.View()), "Enter submitted the form")
}
