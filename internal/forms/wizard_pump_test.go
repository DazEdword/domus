package forms

import (
	"context"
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
	form     *huh.Form
	queue    []tea.Msg
	syncRuns int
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
	for p.syncRuns < budget && len(p.queue) > 0 {
		msg := p.queue[0]
		p.queue = p.queue[1:]
		p.syncRuns++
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

// TestStyledFormSettlesAfterNavigation pumps the wizards' exact field
// shapes: deriving accessors, per-key hides, evals bound to a struct the
// syncs mutate. If any fed the message loop, the pump never settles.
func TestStyledFormSettlesAfterNavigation(t *testing.T) {
	s := New(context.Background(), Options{})

	type model struct {
		Hosting string
		Name    string
		Slug    string
	}
	m := &model{Hosting: "homelab", Name: "Existing", Slug: "existing"}

	hosting := m.Hosting
	name := m.Name
	slug := m.Slug
	write := true

	syncHosting := func() { m.Hosting = hosting }
	syncName := func() {
		if m.Slug == slug {
			m.Slug = m.Name
		}
		slug = name
	}

	steps := []Step{
		{Title: "Your project", Fields: func() []huh.Field {
			return []huh.Field{
				s.SyncInput(s.Input("Project name", &name), &name, func() { m.Name = name; syncName() }),
				s.Input("Project Slug", &slug),
			}
		}},
		{Title: "Hosting", Fields: func() []huh.Field {
			return []huh.Field{
				SyncSelect(s, huh.NewSelect[string]().Title("where?").
					Options(huh.NewOption("homelab", "homelab"), huh.NewOption("vps", "vps")).
					Value(&hosting), &hosting, syncHosting),
			}
		}},
		{Title: "Custom", Skip: func() bool { return m.Hosting == "homelab" }, Fields: func() []huh.Field {
			return []huh.Field{s.Input("label", new(string))}
		}},
		{Title: "Review", Fields: func() []huh.Field {
			return []huh.Field{
				LiveNote("Review", m.Hosting+m.Name, func() string { return m.Hosting + " " + m.Name }, m),
				huh.NewConfirm().Title("write?").Value(&write),
			}
		}},
	}

	p := newPumper(t, s, steps)

	p.key(t, press('a'))
	p.key(t, press('b'))
	p.key(t, press(tea.KeyTab))  // field: name -> slug
	p.key(t, press(tea.KeyTab))  // group: hosting select
	p.key(t, press(tea.KeyDown)) // select: cursor to vps — Set fires the sync
	p.key(t, press(tea.KeyUp))   // select: cursor back — Set fires again
	p.key(t, shift(tea.KeyTab))  // back into the previous group
	p.key(t, press(tea.KeyTab))  // forward past the select into review (custom hidden)
	p.key(t, press(tea.KeyTab))  // review: submit
	assert.Equal(t, "homelab", m.Hosting, "cursor returned to the original option")

	require.True(t, p.settle(t, 3000), "idle form must not self-feed")
}
