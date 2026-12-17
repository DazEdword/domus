package forms

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// driver runs a styled form like bubbletea would: messages queue, commands
// run off-line (timer blinks are out of scope), results feed back through
// Update. A self-sustaining chain never drains the queue — the budget is
// the deterministic render-storm detector.
type driver struct {
	form   *huh.Form
	queue  []tea.Msg
	cycles int
}

func newDriver(t *testing.T, s *Session, steps []Step) *driver {
	t.Helper()
	form, ok := s.styledForm(steps)
	require.True(t, ok, "steps must produce a form")
	d := &driver{form: form}
	d.run(t, form.Init())
	return d
}

func (d *driver) run(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	ready := make(chan tea.Msg, 1)
	go func() { ready <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ready:
	case <-time.After(10 * time.Millisecond):
		return // timer command: legitimate, not part of any synchronous chain
	}
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			d.run(t, c)
		}
		return
	}
	d.queue = append(d.queue, msg)
}

// settle drains within a budget; exhaustion means the form feeds itself.
func (d *driver) settle(t *testing.T, budget int) bool {
	t.Helper()
	for d.cycles < budget && len(d.queue) > 0 {
		msg := d.queue[0]
		d.queue = d.queue[1:]
		d.cycles++
		m, cmd := d.form.Update(msg)
		f, ok := m.(*huh.Form)
		require.True(t, ok)
		d.form = f
		d.run(t, cmd)
	}
	return len(d.queue) == 0
}

func (d *driver) key(t *testing.T, msg tea.Msg) {
	t.Helper()
	d.queue = append(d.queue, msg)
	require.True(t, d.settle(t, 3000), "form must settle after a keypress")
}

func press(code rune) tea.Msg {
	return tea.KeyPressMsg{Code: code}
}

func shift(code rune) tea.Msg {
	return tea.KeyPressMsg{Code: code, Mod: tea.ModShift}
}

// TestStyledFormSettlesAfterNavigation drives the wizard's exact field
// shapes: native selects flipping per-key hides, live funcs bound to a
// struct the fields write through.
func TestStyledFormSettlesAfterNavigation(t *testing.T) {
	s := New(context.Background(), Options{})

	type model struct {
		Hosting string
		Name    string
		Slug    string
		Count   int
	}
	m := &model{Hosting: "homelab", Name: "Existing", Slug: "existing", Count: 2}

	slugSuggestion := func() string { return strings.ToLower(m.Name) }
	summary := func() string { return m.Hosting + " " + m.Name }

	steps := []Step{
		{Title: "Your project", Fields: func() []huh.Field {
			return []huh.Field{
				s.Input("Project name", &m.Name),
				huh.NewInput().Title("Project Slug").Value(&m.Slug).
					Placeholder(slugSuggestion()).PlaceholderFunc(slugSuggestion, m),
			}
		}},
		{Title: "Hosting", Fields: func() []huh.Field {
			return []huh.Field{
				huh.NewSelect[string]().Title("where?").
					Options(huh.NewOption("homelab", "homelab"), huh.NewOption("vps", "vps")).
					Value(&m.Hosting),
			}
		}},
		{Title: "Members", Fields: func() []huh.Field {
			return []huh.Field{
				huh.NewSelect[int]().Title("how many?").
					Options(huh.NewOption("1", 1), huh.NewOption("2", 2), huh.NewOption("3", 3)).
					Value(&m.Count),
			}
		}},
		{Title: "Custom", Hide: func() bool { return m.Hosting == "homelab" }, Fields: func() []huh.Field {
			return []huh.Field{s.Input("label", new(string))}
		}},
		{Title: "member 2", Hide: func() bool { return m.Count < 2 }, Fields: func() []huh.Field {
			return []huh.Field{s.Input("m2", new(string))}
		}},
		{Title: "member 3", Hide: func() bool { return m.Count < 3 }, Fields: func() []huh.Field {
			return []huh.Field{s.Input("m3", new(string))}
		}},
		{Title: "Review", Fields: func() []huh.Field {
			return []huh.Field{
				LiveNote("Review", summary(), summary, m),
				huh.NewConfirm().Title("write?").Value(new(bool)),
			}
		}},
	}

	d := newDriver(t, s, steps)

	d.key(t, press('a'))
	d.key(t, press('b'))
	d.key(t, press(tea.KeyTab))  // field: name -> slug
	d.key(t, press(tea.KeyTab))  // group: hosting select
	d.key(t, press(tea.KeyDown)) // select: cursor to vps — accessor writes through
	d.key(t, press(tea.KeyUp))   // select: cursor back
	d.key(t, press(tea.KeyTab))  // group: members select
	d.key(t, press(tea.KeyDown)) // count 2 -> 3: member 3 becomes walkable
	d.key(t, press(tea.KeyUp))   // count back to 2: member 3 hides again
	d.key(t, shift(tea.KeyTab))  // back into the previous group
	d.key(t, press(tea.KeyTab))  // forward past the hidden custom group
	d.key(t, press(tea.KeyTab))  // members -> member 2
	d.key(t, press(tea.KeyTab))  // member 2 -> review
	d.key(t, press(tea.KeyTab))  // review: submit
	assert.Equal(t, "homelab", m.Hosting, "cursor returned to the original option")
	assert.Equal(t, 2, m.Count, "the last cursor position settled the count")

	require.True(t, d.settle(t, 3000), "idle form must not self-feed")
}
