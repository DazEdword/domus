package app

// Shared test doubles: a scripted recording UI and the fake project.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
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

func newSession(ui UI, root string) *Session {
	return &Session{Paths: project.At(root), EnvName: "dev", UI: ui}
}

// recordingUI captures rendered lines (plain-renderer prefixes) and
// answers confirmations from a queue; an empty queue declines like EOF.
type recordingUI struct {
	NopUI

	lines   []string
	replies []string

	// showChecklist records the last checklist for assertions.
	checklists [][]string
	plans      []string
	risks      []Risk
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
