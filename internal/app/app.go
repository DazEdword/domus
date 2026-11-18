// Package app is the workflow layer: performers, the guided walk, risk
// policy, and the service composition behind every verb. It is headless:
// no presenters, no cobra/viper — humans are reached through the UI and
// WalkUI ports, which each front end implements (internal/cli ships the
// terminal one). See docs/ONBOARDING.md.
package app

import (
	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/provision"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/secrets"
)

// UI is the human surface workflows drive: the service event stream, the
// two confirmation primitives, and the typed outcome views. A front end
// implements it once; nothing here knows how answers are collected.
type UI interface {
	console.Progress
	Header(text string)

	// ConfirmYesNo accepts y/yes; absence of an answer never approves.
	ConfirmYesNo(prompt string) (bool, error)
	// ConfirmText requires expected verbatim (e.g. "destroy").
	ConfirmText(prompt, expected string) (bool, error)

	ShowChecklist(rep onboard.Report)
	ShowStatusHeader(proj *config.Project, active string)
	ShowDeployOutcome(res *deploy.UpResult)
	ShowContainers(containers []compose.ContainerSummary)
	ShowHealth(rep compose.HealthReport, envName string)
	ShowAccess(cfg *config.Deployment)
	ShowBootstrap(envName string, rows []BootstrapRow, total, automatable int)
	ShowRestorePlan(plan *backup.RestorePlan)
	ShowDestroyPlan(target *backup.DestroyTarget)
	ShowSecretsAudit(envName string, rep *env.SecretsReport)
	ShowUpgradeSummary(res *render.ApplyResult)
	ShowConflicts(conflicts []render.Conflict)
	ShowProvisionPlan(plan provision.Plan)
	ShowRisk(r Risk)
}

// BootstrapRow is one probed first-startup step: workflows run the
// registry's probes, the UI only draws the verdict.
type BootstrapRow struct {
	State    string
	Step     string // "service/id — title"
	Guidance string
}

// NopUI is a silent UI whose confirmations decline. Embed it and override
// only the verbs a test observes.
type NopUI struct{}

func (NopUI) Step(string)    {}
func (NopUI) Success(string) {}
func (NopUI) Warn(string)    {}
func (NopUI) Note(string)    {}
func (NopUI) Blank()         {}
func (NopUI) Header(string)  {}

func (NopUI) ConfirmYesNo(string) (bool, error)        { return false, nil }
func (NopUI) ConfirmText(string, string) (bool, error) { return false, nil }

func (NopUI) ShowChecklist(onboard.Report)                   {}
func (NopUI) ShowStatusHeader(*config.Project, string)       {}
func (NopUI) ShowDeployOutcome(*deploy.UpResult)             {}
func (NopUI) ShowContainers([]compose.ContainerSummary)      {}
func (NopUI) ShowHealth(compose.HealthReport, string)        {}
func (NopUI) ShowAccess(*config.Deployment)                  {}
func (NopUI) ShowBootstrap(string, []BootstrapRow, int, int) {}
func (NopUI) ShowRestorePlan(*backup.RestorePlan)            {}
func (NopUI) ShowDestroyPlan(*backup.DestroyTarget)          {}
func (NopUI) ShowSecretsAudit(string, *env.SecretsReport)    {}
func (NopUI) ShowUpgradeSummary(*render.ApplyResult)         {}
func (NopUI) ShowConflicts([]render.Conflict)                {}
func (NopUI) ShowProvisionPlan(provision.Plan)               {}
func (NopUI) ShowRisk(Risk)                                  {}

// Session is one resolved command run: project, target environment,
// preferences, streams, and the UI. The front end builds it; workflows
// never see cobra or viper.
type Session struct {
	Paths   project.Paths
	EnvName string
	// EnvPinned: -e/--env or DOMUS_ENV explicitly named the environment.
	EnvPinned bool
	// PreferLocal forces local execution even for remote environments.
	PreferLocal bool
	// Version is the running build, stamped into managed files.
	Version string
	// UserConfigPath is the resolved user config file ("" = none yet).
	UserConfigPath string
	// VCSAdvisory gates the version-control warning (warnings.vcs).
	VCSAdvisory bool

	UI      UI
	Streams console.Streams
}

// DeployService builds the deploy service on the session's streams.
func (s *Session) DeployService() *deploy.Service {
	svc := deploy.NewService(s.Paths, s.UI, s.Streams)
	svc.PreferLocal = s.PreferLocal
	return svc
}

// SetupService builds the environment scaffolder.
func (s *Session) SetupService() *deploy.SetupService {
	return deploy.NewSetupService(s.Paths, s.UI, s.Streams)
}

// SecretsService builds the SOPS vault operations.
func (s *Session) SecretsService() *secrets.Service {
	return secrets.NewService(s.Paths, s.UI, s.Streams)
}

// RenderService builds the deploy/ generator, version-stamped.
func (s *Session) RenderService() *render.Service {
	svc := render.NewService(s.Paths, s.UI)
	svc.Version = s.Version
	return svc
}

// ProvisionService builds the Ansible playbook runner.
func (s *Session) ProvisionService() *provision.Service {
	return provision.NewService(s.Paths, s.Streams)
}

// RestoreService builds the daemon-backed restore engine.
func (s *Session) RestoreService() (RestoreService, error) {
	return NewRestoreService(s.Paths)
}
