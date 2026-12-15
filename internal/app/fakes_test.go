package app

// Shared test doubles: a scripted recording UI and the fake project.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/provision"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/stretchr/testify/require"
)

// remoteDir mirrors the remote_dir used by the fixtures below; assertions
// build their expectations from it.
const remoteDir = "/opt/testproject"

// fakeProject: dev is local, prod is protected and remote.
func fakeProject(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  dev:\n    name: dev\n  prod:\n    name: prod\n    display_name: production\n    remote_host: \"2001:db8::1\"\n    remote_user: testuser\n    remote_port: \"2222\"\n    remote_dir: "+remoteDir+"\n"), 0o600))
	return root
}

// nopUI is the silent base a UI double embeds so it satisfies the whole UI
// port while overriding only the verbs it observes. It is a test-seam
// implementation: a concrete UI belongs in the test layer, not the headless
// app package, which exposes only the interface.
type nopUI struct{}

var _ UI = nopUI{}

func (nopUI) Step(string)    {}
func (nopUI) Success(string) {}
func (nopUI) Warn(string)    {}
func (nopUI) Note(string)    {}
func (nopUI) Blank()         {}
func (nopUI) Header(string)  {}

func (nopUI) ConfirmYesNo(string) (bool, error)         { return false, nil }
func (nopUI) ConfirmText(string, string) (bool, error)  { return false, nil }
func (nopUI) Work(_ string, fn func(step func(string))) { fn(func(string) {}) }
func (nopUI) SelectOne(string, []string) (string, error) {
	return "", nil
}
func (nopUI) PromptSecret(string) (string, error) { return "", nil }

func (nopUI) ShowChecklist(onboard.Report)                {}
func (nopUI) ShowControlReport(control.Report)            {}
func (nopUI) ShowStatusHeader(*config.Project, string)    {}
func (nopUI) ShowDeployOutcome(*deploy.UpResult)          {}
func (nopUI) ShowContainers([]compose.ContainerSummary)   {}
func (nopUI) ShowHealth(compose.HealthReport, string)     {}
func (nopUI) ShowAccess(*config.Deployment)               {}
func (nopUI) ShowBootstrap(string, []BootstrapRow, int)   {}
func (nopUI) ShowMailVerify(string, MailVerifySummary)    {}
func (nopUI) ShowRestorePlan(*backup.RestorePlan)         {}
func (nopUI) ShowDestroyPlan(*backup.DestroyTarget)       {}
func (nopUI) ShowSecretsAudit(string, *env.SecretsReport) {}
func (nopUI) ShowSecretsBackup(*secrets.BackupResult)     {}
func (nopUI) ShowUpgradeSummary(*render.ApplyResult)      {}
func (nopUI) ShowConflicts([]render.Conflict)             {}
func (nopUI) ShowProvisionPlan(provision.Plan)            {}
func (nopUI) ShowRisk(Risk)                               {}

// recordingUI captures rendered lines (plain-renderer prefixes) and
// answers confirmations from a queue; an empty queue declines like EOF.
type recordingUI struct {
	nopUI

	lines   []string
	replies []string

	plans          []string
	provisionPlans []provision.Plan
	risks          []Risk
}

var _ UI = (*recordingUI)(nil)

// ShowProvisionPlan records the plan a provision run showed before its
// gate, so tests can read the detected mode instead of parsing rendered
// text.
func (u *recordingUI) ShowProvisionPlan(plan provision.Plan) {
	u.provisionPlans = append(u.provisionPlans, plan)
}

func (u *recordingUI) line(text string) { u.lines = append(u.lines, text) }

func (u *recordingUI) output() string { return strings.Join(u.lines, "\n") }

func (u *recordingUI) Step(text string)    { u.line("==> " + text) }
func (u *recordingUI) Success(text string) { u.line("OK: " + text) }
func (u *recordingUI) Warn(text string)    { u.line("WARN: " + text) }
func (u *recordingUI) Note(text string)    { u.line(text) }
func (u *recordingUI) Blank()              { u.line("") }
func (u *recordingUI) Header(text string)  { u.line(text) }

func (u *recordingUI) pop() string {
	if len(u.replies) == 0 {
		return ""
	}
	r := u.replies[0]
	u.replies = u.replies[1:]
	return r
}

func (u *recordingUI) ConfirmYesNo(string) (bool, error) {
	r := strings.ToLower(strings.TrimSpace(u.pop()))
	return r == "y" || r == "yes", nil
}

func (u *recordingUI) ConfirmText(_, expected string) (bool, error) {
	return strings.EqualFold(strings.TrimSpace(u.pop()), expected), nil
}

// SelectOne consumes one reply: an option name or number picks it, an
// empty reply declines like EOF.
func (u *recordingUI) SelectOne(_ string, options []string) (string, error) {
	r := strings.TrimSpace(u.pop())
	if r == "" || len(options) == 0 {
		return "", nil
	}
	for _, opt := range options {
		if strings.EqualFold(r, opt) {
			return opt, nil
		}
	}
	if n, err := strconv.Atoi(r); err == nil && n >= 1 && n <= len(options) {
		return options[n-1], nil
	}
	return "", nil
}

// PromptSecret consumes one reply verbatim ("" = no answer).
func (u *recordingUI) PromptSecret(string) (string, error) {
	return u.pop(), nil
}

func (u *recordingUI) ShowRisk(r Risk) {
	u.risks = append(u.risks, r)
	if !r.Protected {
		return
	}
	u.line("WARN: Protected environment: " + r.Title)
	u.line("  Operation: " + r.Operation)
	if r.Target != "" {
		u.line("  Target:    " + r.Target)
	}
	u.line("  Effect:    " + r.Effect)
}

// Markers the restore/risk assertions read.
func (u *recordingUI) ShowRestorePlan(plan *backup.RestorePlan) {
	u.line(fmt.Sprintf("Restore plan: %s → %s", plan.Source, plan.Destination))
	u.plans = append(u.plans, string(plan.VolumeSuffix))
}

func (u *recordingUI) ShowDestroyPlan(target *backup.DestroyTarget) {
	u.line(fmt.Sprintf("Destroy plan: %d volumes with suffix _%s", len(target.Volumes), target.Suffix))
	u.plans = append(u.plans, string(target.Suffix))
}

func (u *recordingUI) ShowAccess(cfg *config.Deployment) {
	u.line("Environment: " + cfg.Name)
}

func (u *recordingUI) ShowDeployOutcome(res *deploy.UpResult) {
	u.line("Deployment Complete")
}
