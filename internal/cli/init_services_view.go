package cli

import (
	"context"
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// init_services_view is the wizard's advanced Bubble Tea screen for optional
// apps and their hostnames; accessible runs use line prompts instead.

const servicesHelp = "↑/↓ move · ←/→ or y/n toggle · e hostname · enter next · shift+tab back · esc cancel"

const servicesNote = "Toggle optional apps and customize their subdomains. Caddy, Authelia, LLDAP and the shared\n" +
	"data stores (PostgreSQL, Valkey, MariaDB) are created automatically as needed.\n" +
	"Architecture: " + app.DocsArchitecture

// defaultWidth sizes the page before WindowSizeMsg arrives.
const defaultWidth = 72

type serviceRow struct {
	id          string
	name        string
	description string
	hostnames   []string
	toggle      bool
}

type servicesPage struct {
	a     *project.Answers
	theme huh.ThemeFunc

	table   table.Model
	confirm *huh.Confirm
	input   *huh.Input
	editKey string
	queue   []string

	rows   []serviceRow
	width  int
	height int
	styles *huh.Styles
	isDark bool

	done      bool
	cancelled bool
}

func newServicesPage(a *project.Answers, theme huh.ThemeFunc) *servicesPage {
	a.Normalize()
	rows := make([]serviceRow, 0, len(project.Catalog)+1)
	for _, e := range project.Catalog {
		if e.Selectable() {
			rows = append(rows, serviceRow{
				id: e.ID, name: e.Name, description: e.Description,
				hostnames: config.ServiceSubdomains(e.ID), toggle: true,
			})
		}
	}
	rows = append(rows, serviceRow{
		id: "auth", name: "Auth portal",
		description: "Single sign-on login hostname; always enabled.",
		hostnames:   []string{"auth"},
	})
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
		if p.input != nil {
			p.input = p.input.WithTheme(p.theme).(*huh.Input)
			_ = p.input.Focus()
		}
		return p, nil
	case tea.KeyPressMsg:
		return p.key(msg)
	}
	return p, nil
}

func (p *servicesPage) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if p.input != nil {
		switch msg.String() {
		case "esc", "ctrl+c":
			p.cancelled = true
			return p, tea.Quit
		case "enter":
			p.commitHostname()
			return p, nil
		default:
			m, _ := p.input.Update(msg)
			p.input = m.(*huh.Input)
			p.refreshCells()
			return p, nil
		}
	}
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
	case "e":
		p.startCurrentEdit()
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

func (p *servicesPage) move(delta int) {
	cursor := p.table.Cursor() + delta
	cursor = max(0, min(cursor, len(p.rows)))
	p.table.SetCursor(cursor)
	p.rebind()
}

func (p *servicesPage) atContinue() bool { return p.table.Cursor() >= len(p.rows) }

func (p *servicesPage) rebind() {
	p.confirm = nil
	if p.atContinue() {
		return
	}
	row := p.rows[p.table.Cursor()]
	if !row.toggle {
		return
	}
	i := appChoiceIndex(p.a.Services, row.id)
	if i < 0 {
		return
	}
	c := huh.NewConfirm().
		Title("Enable " + row.name + "?").
		Affirmative("Yes").Negative("No").
		Inline(true).
		Value(&p.a.Services[i].On).
		WithKeyMap(huh.NewDefaultKeyMap()).
		WithTheme(p.theme)
	p.confirm = c.(*huh.Confirm)
	_ = p.confirm.Focus()
	p.refreshCells()
}

func (p *servicesPage) startCurrentEdit() bool {
	if p.atContinue() {
		return false
	}
	row := p.rows[p.table.Cursor()]
	if !p.canEditRow(row) {
		return false
	}
	return p.startEdit(row.hostnames)
}

func (p *servicesPage) canEditRow(row serviceRow) bool {
	return !row.toggle || p.a.ServiceOn(row.id)
}

func (p *servicesPage) startEdit(keys []string) bool {
	if len(keys) == 0 {
		return false
	}
	key := keys[0]
	row := subdomainRow(p.a, key)
	if row == nil {
		return false
	}
	desc := " · blank uses " + key
	if p.a.Domain != "" {
		desc += "." + p.a.Domain
	}
	desc += " "
	in := huh.NewInput().
		Title("Hostname for " + key).
		Description(desc).
		Inline(true).
		Value(&row.Label).
		WithKeyMap(huh.NewDefaultKeyMap()).
		WithTheme(p.theme)
	p.input = in.(*huh.Input)
	p.editKey = key
	p.queue = append([]string(nil), keys[1:]...)
	_ = p.input.Focus()
	p.refreshCells()
	return true
}

func (p *servicesPage) commitHostname() {
	if row := subdomainRow(p.a, p.editKey); row != nil {
		row.Label = strings.TrimSpace(row.Label)
	}
	if p.input != nil {
		_ = p.input.Blur()
		p.input = nil
	}
	p.editKey = ""
	if len(p.queue) > 0 {
		next := p.queue
		p.queue = nil
		if p.startEdit(next) {
			return
		}
	}
	p.refreshCells()
}

func subdomainRow(a *project.Answers, key string) *project.SubdomainRow {
	for i := range a.Subdomains {
		if a.Subdomains[i].Service == key {
			return &a.Subdomains[i]
		}
	}
	return nil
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
	const serviceWidth, hostWidth, toggleWidth = 21, 19, 7
	desc := width - serviceWidth - hostWidth - toggleWidth - 4
	if desc < 16 {
		desc = 16
	}
	return []table.Column{
		{Title: "Service", Width: serviceWidth},
		{Title: "Hostname", Width: hostWidth},
		{Title: "What it is", Width: desc},
		{Title: "Enable?", Width: toggleWidth},
	}
}

func (p *servicesPage) rowsHeight() int { return len(p.rows) + 2 } // rows, Continue, header

func (p *servicesPage) cellRows() []table.Row {
	rows := make([]table.Row, 0, len(p.rows)+1)
	for _, r := range p.rows {
		state := "always"
		if r.toggle {
			state = "No"
			if p.a.ServiceOn(r.id) {
				state = "Yes"
			}
		}
		hostnames := make([]string, 0, len(r.hostnames))
		for _, key := range r.hostnames {
			hostnames = append(hostnames, p.hostnameLabel(key))
		}
		rows = append(rows, table.Row{r.name, strings.Join(hostnames, ", "), shortDesc(r.description), state})
	}
	rows = append(rows, table.Row{"▶ Continue", "", p.dimStyle().Render("keep these picks and move on"), ""})
	return rows
}

func (p *servicesPage) hostnameLabel(key string) string {
	if row := subdomainRow(p.a, key); row != nil && row.Label != "" {
		return row.Label
	}
	return key
}

func (p *servicesPage) refreshCells() { p.table.SetRows(p.cellRows()) }

func shortDesc(desc string) string {
	if len(desc) > 60 {
		return desc[:57] + "..."
	}
	return desc
}

func (p *servicesPage) selectorLine() string {
	if p.input != nil {
		return p.input.View()
	}
	if p.atContinue() {
		return p.dimStyle().Render("press enter to keep these picks")
	}
	if p.confirm != nil {
		hint := "  e edit hostname"
		if !p.canEditRow(p.rows[p.table.Cursor()]) {
			hint = "  enable to edit hostname"
		}
		return p.confirm.View() + p.dimStyle().Render(hint)
	}
	if p.canEditRow(p.rows[p.table.Cursor()]) {
		return p.dimStyle().Render("press e to edit hostname")
	}
	return p.dimStyle().Render("enable this app to customize its hostname")
}

func (p *servicesPage) estimateLine() string {
	est := p.a.RAM()
	return "stack caps " + est.String() + " (" + est.TierName() + " tier)"
}

func (p *servicesPage) View() tea.View {
	title := p.styles.Group.Title.Render("Service configuration")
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
