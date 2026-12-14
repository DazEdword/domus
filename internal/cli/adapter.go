package cli

// The terminal front end: app.UI / app.WalkUI implemented over
// ui.Renderer, the views, and huh. Everything else in internal/cli is
// cobra plumbing; another front end ships its own adapter here.

import (
	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/provision"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
	"github.com/dazedword/domus/internal/ui/views"
)

// terminalUI implements app.UI on the active renderer: events and
// confirmations pass through, outcomes go through the views.
type terminalUI struct {
	render ui.Renderer
}

func (u terminalUI) Header(text string)  { u.render.Header(text) }
func (u terminalUI) Step(text string)    { u.render.Step(text) }
func (u terminalUI) Success(text string) { u.render.Success(text) }
func (u terminalUI) Warn(text string)    { u.render.Warn(text) }
func (u terminalUI) Note(text string)    { u.render.Note(text) }
func (u terminalUI) Blank()              { u.render.Blank() }

func (u terminalUI) ConfirmYesNo(prompt string) (bool, error) {
	return u.render.ConfirmYesNo(prompt)
}

func (u terminalUI) ConfirmText(prompt, expected string) (bool, error) {
	return u.render.ConfirmText(prompt, expected)
}

func (u terminalUI) SelectOne(title string, options []string) (string, error) {
	return u.render.SelectOne(title, options)
}

func (u terminalUI) PromptSecret(title string) (string, error) {
	return u.render.PromptSecret(title)
}

func (u terminalUI) ShowChecklist(rep onboard.Report) { views.RenderChecklist(u.render, rep) }

func (u terminalUI) ShowControlReport(rep control.Report) { views.RenderControlReport(u.render, rep) }

func (u terminalUI) ShowStatusHeader(proj *config.Project, active string) {
	if line := views.StatusHeader(proj, active); line != "" {
		u.render.Header(line)
	}
}

func (u terminalUI) ShowDeployOutcome(res *deploy.UpResult) { views.RenderDeployOutcome(u.render, res) }
func (u terminalUI) ShowContainers(containers []compose.ContainerSummary) {
	views.RenderContainers(u.render, containers)
}
func (u terminalUI) ShowHealth(rep compose.HealthReport, envName string) {
	views.RenderHealth(u.render, rep, envName)
}
func (u terminalUI) ShowAccess(cfg *config.Deployment) { views.RenderAccessInfo(u.render, cfg) }
func (u terminalUI) ShowRestorePlan(plan *backup.RestorePlan) {
	views.RenderRestorePlan(u.render, plan)
}
func (u terminalUI) ShowDestroyPlan(target *backup.DestroyTarget) {
	views.RenderDestroyPlan(u.render, target)
}

func (u terminalUI) ShowBootstrap(envName string, rows []app.BootstrapRow, total int) {
	views.RenderBootstrapTable(u.render, envName, rows, total)
}

func (u terminalUI) ShowMailVerify(envName string, res app.MailVerifySummary) {
	views.RenderMailVerify(u.render, envName, res)
}

func (u terminalUI) ShowSecretsAudit(envName string, rep *env.SecretsReport) {
	views.RenderSecretsAudit(u.render, envName, rep)
}

func (u terminalUI) ShowSecretsBackup(res *secrets.BackupResult) {
	views.RenderSecretsBackup(u.render, res)
}

func (u terminalUI) ShowUpgradeSummary(res *render.ApplyResult) {
	views.RenderUpgradeSummary(u.render, res)
}

func (u terminalUI) ShowConflicts(conflicts []render.Conflict) {
	views.RenderConflicts(u.render, conflicts)
}

func (u terminalUI) ShowProvisionPlan(plan provision.Plan) { views.RenderProvisionPlan(u.render, plan) }

func (u terminalUI) ShowRisk(r app.Risk) { views.RenderRisk(u.render, r) }

// Work: plain output never animates, so the phases arrive as ordinary
// note lines; styled runs own one self-overwriting spinner line.
func (u terminalUI) Work(text string, fn func(step func(string))) {
	animateWork(u.render, text, fn)
}

// animateWork is the shared Work implementation for terminalUI and
// terminalWalk.
func animateWork(r ui.Renderer, text string, fn func(step func(string))) {
	if r.Plain() {
		r.Note(text)
		fn(func(phase string) {
			if phase != "" {
				r.Note(phase)
			}
		})
		return
	}
	ui.Spin(r.Out(), text, fn)
}

// terminalWalk is the walk's WalkUI: output is the renderer's, questions
// are huh through the same forms.Session the wizards use.
type terminalWalk struct {
	render ui.Renderer
	forms  *forms.Session
}

func (s terminalWalk) Show(rep onboard.Report) {
	// The map is a block: blank lines frame the offers that follow it.
	s.render.Blank()
	views.RenderChecklist(s.render, rep)
	s.render.Blank()
}

func (s terminalWalk) Note(text string) {
	s.render.Note(text)
}

func (s terminalWalk) Ask(q app.Offer) (bool, error) {
	desc := q.Description()
	// Line prompts render titles only, so supporting text goes out as
	// ordinary output there; styled forms show it inside the field.
	if s.forms.Accessible() && desc != "" {
		s.render.Note(desc)
	}
	// Default no, never yes: a line prompt answers EOF with the default,
	// so absence of input must decline — running takes a deliberate
	// keystroke, same law as the risk gates.
	run := false
	if err := s.forms.Group("", huh.NewConfirm().
		Title(q.Title).
		Description(desc).
		Affirmative(q.Affirm).
		Negative("Skip").
		Value(&run)); err != nil {
		return false, err
	}
	return run, nil
}

// Work animates the spinner around a blocking derivation; plain output
// notes the phases instead (shared with terminalUI).
func (s terminalWalk) Work(text string, fn func(step func(string))) {
	animateWork(s.render, text, fn)
}
