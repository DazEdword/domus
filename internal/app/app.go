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
	"github.com/dazedword/domus/internal/control"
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

	Work(text string, fn func(step func(string)))

	// ConfirmYesNo accepts y/yes; absence of an answer never approves.
	ConfirmYesNo(prompt string) (bool, error)
	// ConfirmText requires expected verbatim (e.g. "destroy").
	ConfirmText(prompt, expected string) (bool, error)
	SelectOne(title string, options []string) (string, error)
	PromptSecret(title string) (string, error)

	ShowChecklist(rep onboard.Report)
	ShowControlReport(rep control.Report)
	ShowStatusHeader(proj *config.Project, active string)
	ShowDeployOutcome(res *deploy.UpResult)
	ShowContainers(containers []compose.ContainerSummary)
	ShowHealth(rep compose.HealthReport, envName string)
	ShowAccess(cfg *config.Deployment)
	ShowBootstrap(envName string, rows []BootstrapRow, total int)
	ShowMailVerify(envName string, res MailVerifySummary)
	ShowRestorePlan(plan *backup.RestorePlan)
	ShowDestroyPlan(target *backup.DestroyTarget)
	ShowSecretsAudit(envName string, rep *env.SecretsReport)
	ShowSecretsBackup(res *secrets.BackupResult)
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

// ConfigService builds the raw project.yaml reader for workflows that need
// the loaded project (or one environment's Deployment) without a service
// wrapper — the one wiring point for it, like the services above.
func (s *Session) ConfigService() *config.Manager {
	return &config.Manager{}
}

// ProvisionService builds the Ansible playbook runner.
func (s *Session) ProvisionService() *provision.Service {
	return provision.NewService(s.Paths, s.Streams)
}

// ControlService builds the control-node toolchain service for this
// session's project root, wired to the session's streams and confirm
// prompts. One construction point, like every other service.
func (s *Session) ControlService() *control.Service {
	svc := control.NewService(s.Paths.ProjectRoot)
	svc.Stdin = s.Streams.In()
	svc.Stdout = s.Streams.Out()
	svc.Confirm = func(prompt string) (bool, error) { return s.UI.ConfirmYesNo(prompt) }
	return svc
}
