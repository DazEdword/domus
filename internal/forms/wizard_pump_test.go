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

// pumper drives a styled form like bubbletea: messages queue, commands
// run off-line (timer blinks are out of scope), results feed back through
// Update. A self-sustaining chain never drains the queue — this is the
// deterministic render-storm detector.
type pumper struct {
	form  *huh.Form
	queue []tea.Msg
	pumps int
}

func newPumper(t *testing.T, s *Session, steps []Step) *pumper {
	t.Helper()
	form, ok := s.styledForm(steps)
	require.True(t, ok, "steps must produce a form")
	p := &pumper{form: form}
	p.run(t, form.Init())
	return p
}

func (p *pumper) run(t *testing.T, cmd tea.Cmd) {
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
			p.run(t, c)
		}
		return
	}
	p.queue = append(p.queue, msg)
}

// settle drains within a budget; exhaustion means the form feeds itself.
func (p *pumper) settle(t *testing.T, budget int) bool {
	t.Helper()
	for p.pumps < budget && len(p.queue) > 0 {
		msg := p.queue[0]
		p.queue = p.queue[1:]
		p.pumps++
		m, cmd := p.form.Update(msg)
		f, ok := m.(*huh.Form)
		require.True(t, ok)
		p.form = f
		p.run(t, cmd)
	}
	return len(p.queue) == 0
}

func (p *pumper) key(t *testing.T, msg tea.Msg) {
	t.Helper()
	p.queue = append(p.queue, msg)
	require.True(t, p.settle(t, 3000), "form must settle after a keypress")
}

func press(code rune) tea.Msg {
	return tea.KeyPressMsg{Code: code}
}

func shift(code rune) tea.Msg {
	return tea.KeyPressMsg{Code: code, Mod: tea.ModShift}
}

// TestStyledFormSettlesAfterNavigation pumps the wizard's exact field
// shapes: native-bound selects flipping per-key hides, live placeholder
// and note funcs bound to a struct the fields write through. If any eval
// fed the message loop, the pump never settles.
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

	p := newPumper(t, s, steps)

	p.key(t, press('a'))
	p.key(t, press('b'))
	p.key(t, press(tea.KeyTab))  // field: name -> slug
	p.key(t, press(tea.KeyTab))  // group: hosting select
	p.key(t, press(tea.KeyDown)) // select: cursor to vps — accessor writes through
	p.key(t, press(tea.KeyUp))   // select: cursor back
	p.key(t, press(tea.KeyTab))  // group: members select
	p.key(t, press(tea.KeyDown)) // count 2 -> 3: member 3 becomes walkable
	p.key(t, press(tea.KeyUp))   // count back to 2: member 3 hides again
	p.key(t, shift(tea.KeyTab))  // back into the previous group
	p.key(t, press(tea.KeyTab))  // forward past the hidden custom group
	p.key(t, press(tea.KeyTab))  // members -> member 2
	p.key(t, press(tea.KeyTab))  // member 2 -> review
	p.key(t, press(tea.KeyTab))  // review: submit
	assert.Equal(t, "homelab", m.Hosting, "cursor returned to the original option")
	assert.Equal(t, 2, m.Count, "the last cursor position settled the count")

	require.True(t, p.settle(t, 3000), "idle form must not self-feed")
}
