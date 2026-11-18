package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/deploy"
)

// ErrDeclined reports a human "no": a declined gate, an aborted wizard,
// a skipped editor. Verbs end softly; the walk marks the row tried and
// walks on.
var ErrDeclined = errors.New("declined")

// DeployUp is `deploy up`'s body and the walk's Deployment action alike.
// completed=false means a declined gate (its note already printed), not an
// error. The walk never passes force: --yes accepts offers, never gates.
func DeployUp(ctx context.Context, s *Session, envName string, wait, force bool) (completed bool, err error) {
	svc := s.DeployService()
	WarnStaleScaffold(s)

	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return false, err
	}
	ok, err := s.Approve(UpRisk(envName, cfg, deploy.UsesRemote(cfg, svc.PreferLocal)), force)
	if err != nil || !ok {
		return false, err
	}
	res, err := svc.Up(ctx, envName, wait)
	if err != nil {
		return false, err
	}
	s.UI.ShowDeployOutcome(res)
	return true, nil
}

// DeployDown stops one environment's stack behind the protected-environment
// gate.
func DeployDown(ctx context.Context, s *Session, envName string, force bool) error {
	svc := s.DeployService()
	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return err
	}
	ok, err := s.Approve(DownRisk(envName, cfg), force)
	if err != nil || !ok {
		return err
	}
	return svc.Down(ctx, envName)
}

// DeployDestroy stops and wipes one environment's stack behind the gate.
func DeployDestroy(ctx context.Context, s *Session, envName string, force bool) error {
	svc := s.DeployService()
	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return err
	}
	r := DestroyRisk(envName, cfg)
	s.UI.Warn("This will delete all " + envName + " data!")
	if force {
		s.UI.ShowRisk(r)
		return svc.Destroy(ctx, envName)
	}
	ok, err := s.Approve(r, false)
	if err != nil || !ok {
		return err
	}
	return svc.Destroy(ctx, envName)
}

// DeployRestart restarts every service behind the protected-environment
// gate.
func DeployRestart(ctx context.Context, s *Session, envName string, force bool) error {
	svc := s.DeployService()
	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return err
	}
	ok, err := s.Approve(RestartRisk(envName, cfg), force)
	if err != nil || !ok {
		return err
	}
	return svc.Restart(ctx, envName)
}

// DeployPs prints the parsed container table — or, with raw, streams
// docker's own words unparsed: the escape hatch.
func DeployPs(ctx context.Context, s *Session, envName string, raw bool) error {
	svc := s.DeployService()
	if raw {
		return svc.RawPs(ctx, envName)
	}
	res, err := svc.Ps(ctx, envName)
	if err != nil {
		return err
	}
	s.UI.ShowContainers(res.Containers)
	return nil
}

// Health presents the verdict and turns it into the exit code: scripts
// and CI gate on it directly. Local and remote render identically.
func Health(ctx context.Context, s *Session, envName string) error {
	svc := s.DeployService()
	res, err := svc.Health(ctx, envName)
	if err != nil {
		return err
	}
	s.UI.ShowContainers(res.Containers)
	s.UI.ShowHealth(res.Health, envName)
	if res.Health.Status != compose.HealthRunning {
		return fmt.Errorf("environment %s is %s", envName, res.Health.Status)
	}
	return nil
}

// EnvSetup scaffolds one environment's keys and vault — `deploy setup`'s
// body and the walk's Keys action alike; the walk renders the checklist at
// its own rhythm (hence the separate SetupReceipt).
func EnvSetup(ctx context.Context, s *Session, envName string) (*deploy.SetupResult, error) {
	WarnStaleScaffold(s)
	return s.SetupService().Setup(ctx, envName)
}

// SetupReceipt presents the derived checklist verified against the files
// the run wrote — never an assertion of success.
func SetupReceipt(ctx context.Context, s *Session, res *deploy.SetupResult) {
	s.UI.Blank()
	s.UI.Success("Environment setup complete for " + res.EnvName)
	s.UI.Note("Verified against the files this run wrote:")
	rep := NewResolver(s, true).Check(ctx).ForEnv(res.EnvName)
	s.UI.ShowChecklist(rep)
	s.UI.Blank()
	s.UI.Note("Continue: domus onboard -e " + res.EnvName)
}

// Bootstrap presents the first-startup step registry for a stack that is
// up but not yet usable. stepID narrows to one step ("" = all). A step
// reporting Auto without a wired runner is a bug in this build — enforced
// here by code, not comment.
func Bootstrap(ctx context.Context, s *Session, envName, stepID string, check bool) error {
	registered := deploy.Steps()
	automatable := 0
	for _, st := range registered {
		if st.Auto {
			automatable++
		}
	}

	var shown []deploy.Step
	for _, st := range registered {
		if stepID != "" && st.ID != stepID {
			continue
		}
		shown = append(shown, st)
	}
	if stepID != "" && len(shown) == 0 {
		return fmt.Errorf("unknown bootstrap step %q — see 'domus deploy bootstrap --check -e %s'", stepID, envName)
	}

	rows := make([]BootstrapRow, 0, len(shown))
	for _, st := range shown {
		// Phase 0: probes always succeed; StepDeps grows real inputs later.
		status, err := st.Status(ctx, deploy.StepDeps{EnvName: envName})
		if err != nil {
			s.UI.Warn(fmt.Sprintf("%s: probe failed — %v", st.ID, err))
			continue
		}
		rows = append(rows, BootstrapRow{
			State:    status.String(),
			Step:     st.Service + "/" + st.ID + " — " + st.Title,
			Guidance: st.Guidance,
		})
	}
	s.UI.ShowBootstrap(envName, rows, len(registered), automatable)

	if check || len(shown) == 0 {
		return nil
	}
	if automatable == 0 {
		s.UI.Note("No steps are automatable yet — the table above is the checklist.")
		return nil
	}
	// A step flips Auto only with its runner; reaching this line is the
	// bug report that invariant was broken.
	return fmt.Errorf("%d bootstrap step(s) report Auto without a wired runner — bug in this domus build", automatable)
}
