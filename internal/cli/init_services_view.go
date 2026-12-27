package cli

import (
	"context"
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// init_services_view is the wizard's Bubble Tea table for optional apps;
// accessible runs use line confirms instead.

const servicesHelp = "↑/↓ move · ←/→ or y/n toggle · enter next · shift+tab back · esc cancel"

const servicesNote = "Only optional apps are listed. Caddy, Authelia, LLDAP and the shared\n" +
	"data stores (PostgreSQL, Valkey, MariaDB) are created automatically as needed.\n" +
	"Architecture: " + app.DocsArchitecture

// defaultWidth sizes the page before WindowSizeMsg arrives.
const defaultWidth = 72

type servicesPage struct {
	a     *project.Answers
	theme huh.ThemeFunc

	table   table.Model
	confirm *huh.Confirm // nil on the Continue row

	rows   []project.Entry // optional apps; final cursor slot is Continue
	width  int
	height int
	styles *huh.Styles
	isDark bool

	done      bool
	cancelled bool
}

func newServicesPage(a *project.Answers, theme huh.ThemeFunc) *servicesPage {
	a.Normalize() // stable pointers for the confirm
	var rows []project.Entry
	for _, e := range project.Catalog {
		if e.Selectable() {
			rows = append(rows, e)
		}
	}
	p := &servicesPage{a: a, theme: theme, rows: rows}
	p.styles = theme(false)
	tbl := table.New(
		table.WithColumns(p.columns(defaultWidth)),
		table.WithRows(p.cellRows()),
		table.WithFocused(true),
		table.WithHeight(p.rowsHeight()),
		table.WithWidth(defaultWidth),
	)
	tbl.SetStyles(p.tableStyles())
	p.table = tbl
	p.rebind()
	return p
}

func (p *servicesPage) Init() tea.Cmd { return nil }

func (p *servicesPage) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width = msg.Width
		p.height = msg.Height
		inner := max(msg.Width-4, defaultWidth-4)
		p.table.SetColumns(p.columns(inner))
		p.table.SetWidth(inner)
		p.table.SetHeight(min(p.rowsHeight(), max(msg.Height-10, 4)))
		return p, nil
	case tea.BackgroundColorMsg:
		p.isDark = msg.IsDark()
		p.styles = p.theme(p.isDark)
		p.table.SetStyles(p.tableStyles())
		p.refreshCells()
		if p.confirm != nil {
			p.confirm = p.confirm.WithTheme(p.theme).(*huh.Confirm)
			_ = p.confirm.Focus()
		}
		return p, nil
	case tea.KeyPressMsg:
		return p.key(msg)
	}
	return p, nil
}

func (p *servicesPage) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c":
		p.cancelled = true
		return p, tea.Quit
	case "enter", "tab":
		if p.atContinue() {
			p.done = true
			return p, tea.Quit
		}
		p.move(1)
		return p, nil
	case "shift+tab":
		p.move(-1)
		return p, nil
	}
	if p.confirm != nil {
		switch msg.String() {
		case "left", "right", "h", "l", "y", "n":
			// The confirm owns the toggle keys; discard its form-navigation command.
			m, _ := p.confirm.Update(msg)
			p.confirm = m.(*huh.Confirm)
			p.refreshCells()
			return p, nil
		}
	}
	before := p.table.Cursor()
	tbl, _ := p.table.Update(msg)
	p.table = tbl
	if p.table.Cursor() != before {
		p.rebind()
	}
	return p, nil
}

// move advances or rewinds the cursor, clamped at Continue.
func (p *servicesPage) move(delta int) {
	cursor := p.table.Cursor() + delta
	cursor = max(0, min(cursor, len(p.rows)))
	p.table.SetCursor(cursor)
	p.rebind()
}

func (p *servicesPage) atContinue() bool { return p.table.Cursor() >= len(p.rows) }

// rebind points the confirm at the row under the cursor.
func (p *servicesPage) rebind() {
	p.confirm = nil
	if p.atContinue() {
		return
	}
	entry := p.rows[p.table.Cursor()]
	i := appChoiceIndex(p.a.Services, entry.ID)
	if i < 0 {
		return
	}
	c := huh.NewConfirm().
		Title("Enable " + entry.Name + "?").
		Affirmative("Yes").Negative("No").
		Inline(true).
		Value(&p.a.Services[i].On).
		WithKeyMap(huh.NewDefaultKeyMap()).
		WithTheme(p.theme)
	p.confirm = c.(*huh.Confirm)
	_ = p.confirm.Focus()
	p.refreshCells()
}

func appChoiceIndex(choices []project.ServiceChoice, id string) int {
	for i, c := range choices {
		if c.ID == id {
			return i
		}
	}
	return -1
}

func (p *servicesPage) columns(width int) []table.Column {
	desc := width - 20 - 8
	if desc < 20 {
		desc = 20
	}
	return []table.Column{
		{Title: "Service", Width: 20},
		{Title: "What it is", Width: desc},
		{Title: "Enable?", Width: 8},
	}
}

func (p *servicesPage) rowsHeight() int { return len(p.rows) + 2 } // rows, Continue, header

func (p *servicesPage) cellRows() []table.Row {
	rows := make([]table.Row, 0, len(p.rows)+1)
	for _, e := range p.rows {
		state := "No"
		if p.a.ServiceOn(e.ID) {
			state = "Yes"
		}
		rows = append(rows, table.Row{e.Name, shortDesc(e), state})
	}
	rows = append(rows, table.Row{"▶ Continue", p.dimStyle().Render("keep these picks and move on"), ""})
	return rows
}

func (p *servicesPage) refreshCells() { p.table.SetRows(p.cellRows()) }

func shortDesc(e project.Entry) string {
	if len(e.Description) > 60 {
		return e.Description[:57] + "..."
	}
	return e.Description
}

func (p *servicesPage) selectorLine() string {
	if p.atContinue() {
		return p.dimStyle().Render("press enter to keep these picks")
	}
	if p.confirm != nil {
		return p.confirm.View()
	}
	return ""
}

func (p *servicesPage) estimateLine() string {
	est := p.a.RAM()
	return "stack caps " + est.String() + " (" + est.TierName() + " tier)"
}

func (p *servicesPage) View() tea.View {
	title := p.styles.Group.Title.Render("Services")
	sub := p.styles.Group.Description.Render(servicesNote)
	header := p.table.View()
	body := strings.Join([]string{title, sub, header, p.selectorLine(), p.estimateLine(), servicesHelp}, "\n")
	return tea.NewView(lipgloss.NewStyle().Padding(0, 2).Render(body))
}

func (p *servicesPage) dimStyle() lipgloss.Style {
	return p.styles.Group.Description.Faint(true)
}

func (p *servicesPage) tableStyles() table.Styles {
	st := table.DefaultStyles()
	st.Header = p.styles.Group.Title
	st.Selected = p.styles.Focused.SelectedOption.Bold(true)
	st.Cell = lipgloss.NewStyle()
	return st
}

// runServicesPage drives the picker until Continue commits or the context aborts.
func runServicesPage(ctx context.Context, a *project.Answers, theme huh.ThemeFunc) error {
	page := newServicesPage(a, theme)
	prog := tea.NewProgram(page, tea.WithContext(ctx))
	final, err := prog.Run()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return forms.ErrAborted
		}
		return err
	}
	if p, ok := final.(*servicesPage); ok && p.done {
		return nil
	}
	return forms.ErrAborted
}
