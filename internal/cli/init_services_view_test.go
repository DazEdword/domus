package cli

import (
	"testing"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/project"
)

// cellColumn strips style from one column.
func cellColumn(rows []table.Row, col int) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if col < len(r) {
			out = append(out, ansi.Strip(r[col]))
		}
	}
	return out
}

func testServicesPage(t *testing.T, a *project.Answers) *servicesPage {
	t.Helper()
	return newServicesPage(a, huh.ThemeBase)
}

func press(p *servicesPage, keys ...string) {
	for _, k := range keys {
		msg := keyMsg(k)
		m, _ := p.Update(msg)
		*p = *m.(*servicesPage)
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	default:
		return tea.KeyPressMsg{Code: []rune(k)[0]}
	}
}

func TestServicesPageListsOnlyOptionalApps(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)

	require.Len(t, p.rows, 6, "mandatory and automatic services are not table rows")
	for _, e := range p.rows {
		assert.True(t, e.Selectable(), "%s must be toggleable", e.ID)
	}
	assert.Equal(t, []string{
		"Calendar & Contacts", "Photos", "Drive", "Wiki", "Accounting", "Shopping", "▶ Continue",
	}, cellColumn(p.table.Rows(), 0))
	assert.Equal(t, []string{"Yes", "Yes", "Yes", "Yes", "Yes", "Yes", ""},
		cellColumn(p.table.Rows(), 2))
}

func TestServicesPageNavigationRebindsSelector(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)

	require.Equal(t, 0, p.table.Cursor())
	require.NotNil(t, p.confirm, "the cursor opens on the first optional app")
	assert.Contains(t, ansi.Strip(p.selectorLine()), "Enable Calendar & Contacts?")

	press(p, "down", "down") // drive (index 2)
	require.Equal(t, 2, p.table.Cursor())
	require.NotNil(t, p.confirm)
	assert.Contains(t, ansi.Strip(p.selectorLine()), "Enable Drive?")

	press(p, "end") // Continue
	assert.True(t, p.atContinue())
	assert.Nil(t, p.confirm)
}

func TestServicesPageToggleWritesThroughTheBoundAnswer(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)

	press(p, "j", "j") // to drive (index 2)
	require.NotNil(t, p.confirm)
	require.True(t, a.ServiceOn(config.ServiceDrive))

	press(p, "left")
	assert.False(t, a.ServiceOn(config.ServiceDrive), "the confirm writes through its bound pointer")
	assert.Equal(t, "No", cellColumn(p.table.Rows(), 2)[2])

	press(p, "right")
	assert.True(t, a.ServiceOn(config.ServiceDrive))
	assert.Equal(t, "Yes", cellColumn(p.table.Rows(), 2)[2])
}

func TestServicesPageEnterWalksAndContinues(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)

	press(p, "enter", "enter")
	assert.Equal(t, 2, p.table.Cursor(), "enter advances like the down arrow")

	press(p, "end") // Continue
	assert.True(t, p.atContinue())
	assert.Contains(t, p.selectorLine(), "press enter")

	press(p, "enter")
	assert.True(t, p.done)
}

func TestServicesPageCancelPaths(t *testing.T) {
	for _, key := range []string{"esc", "ctrl+c"} {
		t.Run(key, func(t *testing.T) {
			a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
			p := testServicesPage(t, a)
			press(p, key)
			assert.True(t, p.cancelled)
			assert.False(t, p.done)
		})
	}
}

func TestServicesPageEstimateLineIsCapsAndTierOnly(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	line := testServicesPage(t, a).estimateLine()
	assert.Contains(t, line, "stack caps ≈ ")
	assert.Contains(t, line, "small tier")
	assert.NotContains(t, line, "host", "the control node's memory says nothing about a remote target")
}

func TestServicesPageViewRenders(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)
	press(p, "enter") // move off the first row before resizing
	m, _ := p.Update(tea.WindowSizeMsg{Width: 90, Height: 40})
	p = m.(*servicesPage)

	view := ansi.Strip(string(p.View().Content))
	assert.Contains(t, view, "Services")
	assert.Contains(t, view, "Calendar & Contacts")
	assert.Contains(t, view, "Shopping")
	assert.Contains(t, view, "▶ Continue")
	assert.Contains(t, view, "stack caps")
	assert.Contains(t, view, "created automatically")
	assert.Contains(t, view, "Architecture: "+app.DocsArchitecture,
		"the note points at the architecture guide for the hidden foundation")
}

func TestServicesPageShiftTabReturns(t *testing.T) {
	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	p := testServicesPage(t, a)
	press(p, "enter", "enter", "enter", "shift+tab")
	assert.Equal(t, 2, p.table.Cursor())
	assert.False(t, p.done, "shift+tab navigates, it never submits")
}
