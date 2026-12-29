package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/state"
)

// ErrDeclined means the human said no (declined gate, aborted wizard,
// skipped editor). Not a failure: callers skip the action and continue.
var ErrDeclined = errors.New("declined")

// DeployUpOptions configures deploy up. Wait polls for healthy containers;
// Force skips the protected-environment.
type DeployUpOptions struct {
	Wait  bool
	Force bool
}

// DeployUp brings up the environment's stack, shared by `deploy up` and the
// walk's Deployment action. completed=false means a declined gate, not an
// error.
func DeployUp(ctx context.Context, s *Session, envName string, opts DeployUpOptions) (completed bool, err error) {
	svc := s.DeployService()
	WarnStaleScaffold(s)

	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return false, err
	}
	remote := deploy.UsesRemote(cfg, svc.PreferLocal)
	ok, err := s.Approve(UpRisk(envName, cfg, remote), opts.Force)
	if err != nil || !ok {
		return false, err
	}
	if remote {
		if err := checkDependencies(ctx, svc, envName, cfg); err != nil {
			return false, err
		}
	}
	if err := resourcePreflight(ctx, s, svc, cfg); err != nil {
		return false, err
	}
	res, err := svc.Up(ctx, envName, opts.Wait)
	if err != nil {
		return false, err
	}
	s.UI.ShowDeployOutcome(res)
	// A waited deploy ends with the edge's checks
	if failed := deploy.FailingDomains(res.Domains); len(failed) > 0 {
		names := make([]string, 0, len(failed))
		for _, c := range failed {
			names = append(names, fmt.Sprintf("%s → %s (%s)", c.Label, c.URL, c.Answer()))
		}
		return true, fmt.Errorf("%s deployed, but %d domain(s) fail behind the proxy: %s — the containers report healthy, the route does not serve; inspect: domus deploy logs -e %s",
			envName, len(failed), strings.Join(names, "; "), envName)
	}
	return true, nil
}

// resourcePreflight grades the environment's memory limits against the
// target host before any container starts. A guaranteed-OOM stack fails the
// deploy with the numbers named; a merely oversubscribed one warns and
// proceeds, because limits are caps, not reservations. A host that cannot
// answer the probe is no verdict at all — the deploy continues, and the
// health tail keeps its own honest deadline.
func resourcePreflight(ctx context.Context, s *Session, svc *deploy.Service, cfg *config.Deployment) error {
	mem, err := svc.HostMemory(ctx, cfg.Name)
	if err != nil {
		// A host with no meminfo to read (non-Linux dev box) is nothing to
		// report; anything stranger deserves one honest line.
		if !errors.Is(err, os.ErrNotExist) {
			s.UI.Note("resource preflight unavailable — " + err.Error() + " (continuing)")
		}
		return nil
	}
	warnings, fatal := deploy.AssessResourceFit(cfg, mem)
	for _, w := range warnings {
		s.UI.Warn(w)
	}
	return fatal
}

// DeployDown stops the environment's stack behind the protected-environment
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

// DeployDestroy stops and deletes the environment's stack behind the gate.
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

// DeployRestart restarts all services behind the protected-environment gate.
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

// DeployPs prints the parsed container table; raw prints docker's unparsed
// ps output instead.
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

// Health shows the health verdict and returns an error when unhealthy, so
// scripts and CI can gate on the exit code.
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

// EnvSetup scaffolds the environment's keys and vault, shared by `deploy
// setup` and the walk's Keys action. Checklist rendering is left to
// SetupReceipt so each caller shows it at its own pace.
func EnvSetup(ctx context.Context, s *Session, envName string) (*deploy.SetupResult, error) {
	WarnStaleScaffold(s)
	return s.SetupService().Setup(ctx, envName)
}

// SetupReceipt prints the derived checklist verified against the files the
// run wrote — never an assertion of success.
func SetupReceipt(ctx context.Context, s *Session, res *deploy.SetupResult) {
	s.UI.Blank()
	s.UI.Success("Environment setup complete for " + res.EnvName)
	s.UI.Note("Verified against the files this run wrote:")
	rep := NewResolver(s, true).Check(ctx).ForEnv(res.EnvName)
	s.UI.ShowChecklist(rep)
	s.UI.Blank()
	s.UI.Note("Continue: domus onboard -e " + res.EnvName)
}

// BootstrapOptions configures bootstrap. Step limits to one step id ("" =
// all); Check prints the table without offers (CI-safe); Run (--yes) skips
// the offer to run but never the risk gate; Force (--force) skips the gate.
type BootstrapOptions struct {
	Step  string
	Check bool
	Run   bool
	Force bool
}

// probedStep couples a registry step with its current derived verdict.
type probedStep struct {
	step   deploy.Step
	status deploy.StepStatus
}

// Bootstrap prints the first-startup step registry for an environment whose
// stack is up but not yet usable, and runs the open steps once the human
// agrees. `deploy up` never calls it.
func Bootstrap(ctx context.Context, s *Session, envName string, opts BootstrapOptions) error {
	registered := deploy.Steps(nil)
	deps, depsErr := bootstrapDeps(ctx, s, envName)
	if depsErr == nil {
		registered = deploy.Steps(deps.Cfg)
	}
	return bootstrapFlow(ctx, s, envName, registered, deps, depsErr, opts)
}

// bootstrapFlow is Bootstrap's body, split from the deps builder so tests
// drive offers and runs through the same seams as production.
func bootstrapFlow(ctx context.Context, s *Session, envName string, registered []deploy.Step, deps deploy.StepDeps, depsErr error, opts BootstrapOptions) error {
	var shown []deploy.Step
	for _, st := range registered {
		if opts.Step != "" && st.ID != opts.Step {
			continue
		}
		shown = append(shown, st)
	}
	if opts.Step != "" && len(shown) == 0 {
		return fmt.Errorf("unknown bootstrap step %q — see 'domus deploy bootstrap --check -e %s'", opts.Step, envName)
	}

	probe := func(set []deploy.Step) []probedStep {
		out := make([]probedStep, 0, len(set))
		for _, st := range set {
			pctx, cancel := context.WithTimeout(ctx, stepProbeBudget)
			status, err := st.Status(pctx, deps)
			cancel()
			if err != nil {
				s.UI.Warn(fmt.Sprintf("%s: probe could not answer — %v", st.ID, err))
				status = deploy.StepUnknown
			}
			out = append(out, probedStep{step: st, status: status})
		}
		return out
	}

	var states []probedStep
	if depsErr != nil {
		// Without the deployment/vault there is no verdict and nothing to
		// run: print unverified rows and a warning naming the repair.
		// --check still exits 0; a run fails with the same reason.
		s.UI.Warn("Step status unavailable — " + depsErr.Error())
		states = make([]probedStep, 0, len(shown))
		for _, st := range shown {
			states = append(states, probedStep{step: st, status: deploy.StepUnknown})
		}
	} else {
		states = probe(shown)
	}
	rows := make([]BootstrapRow, 0, len(states))
	for _, p := range states {
		rows = append(rows, BootstrapRow{
			State:    p.status.String(),
			Step:     p.step.Service + "/" + p.step.ID + " — " + p.step.Title,
			Guidance: p.step.Guidance,
		})
	}
	s.UI.ShowBootstrap(envName, rows, len(registered))

	if opts.Check || len(shown) == 0 {
		return nil
	}
	if depsErr != nil {
		// Nothing can run without the deployment and vault; the warning
		// above already named the repair.
		return fmt.Errorf("first-startup steps for %s need the deployment and vault: %w", envName, depsErr)
	}

	// Whatever already verified on the live stack is worth recording, even
	// if the operator declines to run the rest.
	verified := map[string]bool{}
	for _, p := range states {
		if p.status == deploy.StepDone {
			verified[p.step.ID] = true
		}
	}
	recordBootstrapSteps(s, envName, verified)

	// The run set is the steps that are open or unknown: running an
	// unknown one is how it becomes verifiable.
	var toRun []probedStep
	for _, p := range states {
		if p.status == deploy.StepOpen || p.status == deploy.StepUnknown {
			toRun = append(toRun, p)
		}
	}
	if len(toRun) == 0 {
		s.UI.Note("Nothing open — the automated steps are converged. Human validation lives in the sign-off guide: " + DocsSignOff)
		return nil
	}

	if !opts.Run {
		ok, err := s.UI.ConfirmYesNo(fmt.Sprintf("Run %d open first-startup step(s) for %s? [y/N] ", len(toRun), envName))
		if err != nil || !ok {
			return nil // declining is not an error
		}
	}
	proceed, err := s.Approve(BootstrapRisk(envName, deps.Cfg), opts.Force)
	if err != nil || !proceed {
		return err
	}

	// The photos step runs as a named user, so settle the account first.
	// The password is NOT asked here: the step prompts only when the API
	// confirms signup is open. A decline drops that row and continues.
	for _, p := range toRun {
		if p.step.ID != "photos-admin" {
			continue
		}
		admin, prompt, err := resolveImmichAdmin(s, deps.Cfg)
		if errors.Is(err, ErrDeclined) {
			s.UI.Note("Immich admin onboarding skipped — the row stays open.")
			toRun = withoutStep(toRun, "photos-admin")
			break
		}
		if err != nil {
			return err
		}
		deps.Admin = admin
		deps.PromptAdminPassword = prompt
		break
	}

	var failed []string
	for _, p := range toRun {
		s.UI.Step(p.step.Title)
		rctx, cancel := context.WithTimeout(ctx, stepRunBudget)
		runErr := p.step.Run(rctx, deps)
		cancel()
		if runErr != nil {
			failed = append(failed, p.step.ID)
			s.UI.Warn(fmt.Sprintf("%s failed: %v", p.step.ID, runErr))
			s.UI.Note("Fallback: " + p.step.Guidance)
			continue
		}
		// Verify by re-probing, not by the run's exit code.
		vctx, vcancel := context.WithTimeout(ctx, stepProbeBudget)
		status, err := p.step.Status(vctx, deps)
		vcancel()
		switch {
		case err != nil:
			s.UI.Warn(fmt.Sprintf("%s ran but is still unverifiable: %v", p.step.ID, err))
		case status == deploy.StepDone:
			verified[p.step.ID] = true
			s.UI.Success(p.step.ID + " verified done")
		default:
			failed = append(failed, p.step.ID)
			s.UI.Warn(fmt.Sprintf("%s ran but still reports %s", p.step.ID, status))
		}
	}
	recordBootstrapSteps(s, envName, verified)
	if len(failed) > 0 {
		return fmt.Errorf("%d first-startup step(s) incomplete for %s — the checklist re-derives the truth", len(failed), envName)
	}
	return nil
}

func withoutStep(set []probedStep, id string) []probedStep {
	out := make([]probedStep, 0, len(set))
	for _, p := range set {
		if p.step.ID != id {
			out = append(out, p)
		}
	}
	return out
}

const stepProbeBudget = 30 * time.Second
const stepRunBudget = 5 * time.Minute

func recordBootstrapSteps(s *Session, envName string, verified map[string]bool) {
	ids := make([]string, 0, len(verified))
	for id := range verified {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	slices.Sort(ids)
	st, err := state.Load(s.Paths.StateFile)
	if err != nil {
		return
	}
	if st.BootstrapSteps == nil {
		st.BootstrapSteps = map[string][]string{}
	}
	st.BootstrapSteps[envName] = ids
	_ = st.Save(s.Paths.StateFile)
}

// resolveImmichAdmin picks the Immich instance admin from the manifest's
// admin-group users: a single candidate wins, admin_email breaks ties, an
// ambiguous set asks the human. Identity is settled here; the PASSWORD is
// returned as a prompter the step invokes only once the API confirms
// signup is open — a cold server or an already-owned instance never earns
// a secret request. A manifest password (dev creds) skips prompting
// entirely; domus stores nothing.
func resolveImmichAdmin(s *Session, cfg *config.Deployment) (*deploy.ImmichAdmin, func() (string, error), error) {
	cands := cfg.AdminCandidates()
	if len(cands) == 0 {
		return nil, nil, fmt.Errorf("no lldap.users entry is in the admin group — declare the instance admin in project.yaml (lldap.users) or complete Immich's first sign-in by hand")
	}
	pick := cands[0]
	if len(cands) > 1 {
		for _, c := range cands {
			if c.Email == cfg.AdminEmail {
				pick = c
				break
			}
		}
		if pick.Email != cfg.AdminEmail {
			names := make([]string, 0, len(cands))
			for _, c := range cands {
				names = append(names, c.ID)
			}
			choice, err := s.UI.SelectOne("More than one manifest user is in the admin group — which owns the Immich instance?", names)
			if err != nil {
				return nil, nil, err
			}

			if choice == "" {
				return nil, nil, ErrDeclined
			}

			for _, c := range cands {
				if c.ID == choice {
					pick = c
				}
			}
		}
	}
	admin := &deploy.ImmichAdmin{
		Username: pick.ID,
		Email:    pick.Email,
		Name:     pick.DisplayName,
		Password: pick.Password,
	}
	if admin.Password != "" {
		return admin, nil, nil // dev creds from the manifest: nothing to ask
	}
	prompt := func() (string, error) {
		return s.UI.PromptSecret(fmt.Sprintf(
			"Set the FIRST admin password for %s in Immich — this creates the account now (a new password, not an existing one); later sign-ins ride Authelia SSO",
			pick.Email))
	}
	return admin, prompt, nil
}
