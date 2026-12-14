package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/notifications"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- WalkUI fake ---

type fakeWalkUI struct {
	answers []bool // consumed one per Ask; exhaustion ends the walk
	aborted error  // when set, every Ask returns it: the offer interrupted
	prompts []string
	details []string // the derived verdict each offer carried, one per Ask
	phases  []string // spinner relabels seen during derivations
	works   []string // Work texts: every animated operation announces its subject
	notes   []string
	shows   int
	waits   int
	last    onboard.Report
}

func (u *fakeWalkUI) Show(rep onboard.Report) { u.shows++; u.last = rep }

func (u *fakeWalkUI) Note(text string) { u.notes = append(u.notes, text) }

func (u *fakeWalkUI) Work(text string, fn func(step func(string))) {
	u.waits++
	u.works = append(u.works, text)
	fn(func(phase string) {
		if phase != "" {
			u.phases = append(u.phases, phase)
		}
	})
}

func (u *fakeWalkUI) Ask(q Offer) (bool, error) {
	u.prompts = append(u.prompts, q.Title)
	u.details = append(u.details, q.Detail)
	if u.aborted != nil {
		return false, u.aborted
	}
	if len(u.answers) == 0 {
		return false, errors.New("input died")
	}
	a := u.answers[0]
	u.answers = u.answers[1:]
	return a, nil
}

// --- execution fake ---

type fakeRunner struct {
	calls  []string
	errs   map[string]error
	mutate func(stage, envName string)
}

func (r *fakeRunner) record(key, envName string) error {
	r.calls = append(r.calls, key)
	if r.errs != nil {
		if e, ok := r.errs[key]; ok {
			return e
		}
	}
	if r.mutate != nil {
		r.mutate(key, envName)
	}
	return nil
}

// actions registers every production stage: offered iff in the map.
func (r *fakeRunner) actions() StageActions {
	rec := func(key string) StageAction {
		return func(_ context.Context, e string) error { return r.record(key, e) }
	}
	return StageActions{
		onboard.Project:      rec("wizard"),
		onboard.Generation:   rec("generate"),
		onboard.ControlTools: rec("control"),
		onboard.Keys:         rec("scaffold"),
		onboard.Secrets:      rec("edit"),
		onboard.Mail:         rec("mail"),
		onboard.Provision:    rec("provision"),
		onboard.Deployment:   rec("deploy"),
		onboard.Bootstrap:    rec("bootstrap"),
	}
}

// --- stage seams: vault decrypt + deployment verdict under test control ---

type fakeVault struct {
	cfg *env.EnvConfig
}

func (f *fakeVault) Load(context.Context, env.EnvName) (*env.EnvConfig, error) {
	if f.cfg == nil {
		return &env.EnvConfig{}, nil
	}
	return f.cfg, nil
}

func fullVault(empties ...string) *env.EnvConfig {
	skip := map[string]bool{}
	for _, e := range empties {
		skip[e] = true
	}
	s := env.Secrets{}
	v := reflect.ValueOf(&s).Elem()
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if !skip[t.Field(i).Tag.Get("json")] {
			v.Field(i).SetString("set")
		}
	}
	return &env.EnvConfig{Secrets: s}
}

type fakePs struct {
	containers []compose.ContainerSummary
	calls      int
	byEnv      map[string]int // per-environment dial counts: who was touched, when
}

func (p *fakePs) ps(_ context.Context, envName string) (compose.HealthReport, error) {
	p.calls++
	if p.byEnv == nil {
		p.byEnv = map[string]int{}
	}
	p.byEnv[envName]++
	return compose.Health(p.containers), nil
}

// fakeMail scripts the relay handshake seam. The report is returned
// verbatim; envs in skipProbes read as unconfigured relay (no probe,
// Missing row) the way checkMail treats an empty host before ever
// dialling.
type fakeMail struct {
	rep   notifications.Report
	err   error
	calls int
}

func (m *fakeMail) verify(_ context.Context, _ string) (notifications.Report, error) {
	m.calls++
	if m.err != nil {
		return notifications.Report{}, m.err
	}
	return m.rep, nil
}

// verifiedRelay lays out a full passed ladder for the fixture relay.
func verifiedRelay() notifications.Report {
	rep := notifications.NewReport(notifications.Relay{Host: "smtp.example.test", Port: 587, User: "hello@example.test"})
	for _, s := range []notifications.Step{notifications.Resolve, notifications.Connect,
		notifications.Secure, notifications.Capabilities, notifications.Authenticate} {
		rep.Set(s, notifications.Passed, "scripted")
	}
	return rep
}

// --- fixture ---

const seqProjectYAML = `shared:
  branding:
    project_name: Walk Home
    project_slug: walkhome
  subdomains: {}
environments:
  dev:
    name: dev
    compose:
      mailpit: true
`

// twoEnvProjectYAML ships the trial environment alongside a real
// deployment: the local-trial fork exists exactly for this shape. The
// homelab relay is verified by the fixture's default mail probe (see
// fakeMail), so mail reads Done and does not perturb the sequencing
// tests; mail-specific tests rewrite the verdict or clear the relay.
const twoEnvProjectYAML = `shared:
  subdomains: {}
environments:
  dev:
    name: dev
    compose:
      mailpit: true
  homelab:
    name: homelab
    smtp:
      host: smtp.example.test
      port: 587
      user: hello@example.test
      from: hello@example.test
`

type walkFixture struct {
	root   string
	ui     *fakeWalkUI
	runner *fakeRunner
	vault  *fakeVault
	ps     *fakePs
	mail   *fakeMail
	// control is the scripted control-node verdict the resolver sees: the
	// walk's cascade must never depend on the machine's real mise install
	// (the seam NewResolver wires to internal/control in production).
	control control.Report
	// dialErr, dials and targets script the prod entry: which
	// environments are remote, and how their endpoint answers. Both
	// default to "all local, nothing to prove" so walks never see the
	// entry ritual unless a test opts in.
	dialErr error
	dials   int // how often the entry proof dialled
	targets func(envName string) string
	// scriptProvision wires the resolver's host-answers seam; unwired
	// builds leave the provision row unverified, as everywhere else.
	res  *onboard.Resolver
	walk *walk
}

func readyControl() control.Report {
	return control.Report{Rows: []control.Row{{Tool: "mise", Status: control.Ready, Found: "2026.11.14"}}}
}

func missingControl() control.Report {
	return control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Missing, Detail: "not found on PATH — the pinned tools it owns are unmet", Hint: "install mise"},
	}}
}

// scriptedControl is the onboard.ControlChecker seam for the app: it
// reports whatever the fixture currently holds, so no test ever shells
// out to this host's mise.
type scriptedControl struct{ rep func() control.Report }

func (c scriptedControl) Check(context.Context) control.Report { return c.rep() }

func newWalkFixture(t *testing.T) *walkFixture {
	t.Helper()

	root := t.TempDir()
	f := &walkFixture{
		root:   root,
		ui:     &fakeWalkUI{},
		runner: &fakeRunner{},
		vault:  &fakeVault{},
		ps:     &fakePs{},
	}
	res := onboard.NewResolver(project.At(root), filepath.Join(t.TempDir(), "config.yaml"))
	res.Loader = f.vault
	res.LookPath = func(string) (string, error) { return "/usr/bin/sops", nil }
	// The fake probe answers directly — no dials, no fast-skip policy
	// to test here (that wiring lives in deploymentProbe's own test).
	res.PsProbe = f.ps.ps
	// Default mail verdict: a relay that verifies. Sequencing tests are
	// about WHEN the walk runs stages, not the mail check itself; the
	// mail-specific tests override f.mail to script open verdicts.
	f.mail = &fakeMail{rep: verifiedRelay()}
	res.MailProbe = f.mail.verify
	// Same isolation for the control node: scripted ready unless a test
	// swaps f.control, so the toolchain row never shells out to mise.
	f.control = readyControl()
	res.Control = scriptedControl{rep: func() control.Report { return f.control }}
	res.Targets = func(e string) string {
		if f.targets == nil {
			return ""
		}
		return f.targets(e)
	}
	res.Dial = func(context.Context, string) error {
		f.dials++
		return f.dialErr
	}
	f.res = res
	f.walk = newWalk(f.ui, f.runner.actions(), res)
	return f
}

// scriptProvision answers the provision stage's live question with
// scripted host info.
func (f *walkFixture) scriptProvision(info func(envName string) deploy.HostInfo) {
	f.res.ProvisionProbe = func(_ context.Context, envName string) (deploy.HostInfo, error) {
		return info(envName), nil
	}
}

// advanceAll wires runner mutations to the real artifact producers, so
// every confirmation moves genuine derived state.
func (f *walkFixture) advanceAll(t *testing.T) {
	t.Helper()
	f.runner.mutate = func(stage, e string) {
		switch stage {
		case "wizard":
			require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(seqProjectYAML), 0o600))
		case "generate":
			svc := render.NewService(project.At(f.root), console.Nop)
			_, err := svc.GenerateAll(render.ApplyOptions{})
			require.NoError(t, err)
		case "scaffold":
			paths := project.At(f.root)
			fm := file.NewFileManager()
			require.NoError(t, fm.MkdirAll(filepath.Dir(paths.SopsKeysFile(e)), 0o700))
			require.NoError(t, fm.WriteFile(paths.SopsKeysFile(e),
				[]byte("# Public key: age1walk\nAGE-SECRET-KEY-WALK\n"), 0o600))
			require.NoError(t, env.UpdateSopsConfig(fm, paths.SopsConfigFile(), e, "age1walk"))
			require.NoError(t, fm.WriteFile(paths.SecretsFile(e), []byte("enc\n"), 0o600))
		case "deploy":
			f.ps.containers = []compose.ContainerSummary{
				{Name: "walk-caddy-1", Service: "caddy", Status: "Up 2 minutes"},
			}
		}
	}
}

func (f *walkFixture) write(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(seqProjectYAML), 0o600))
}

func (f *walkFixture) writeTwo(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(twoEnvProjectYAML), 0o600))
}

// captureAttempted records "stage/env" for every runner call on top of
// whatever mutations the fixture already wires.
func captureAttempted(f *walkFixture) *[]string {
	var attempted []string
	behind := f.runner.mutate
	f.runner.mutate = func(stage, e string) {
		attempted = append(attempted, stage+"/"+e)
		if behind != nil {
			behind(stage, e)
		}
	}
	return &attempted
}

func (f *walkFixture) generate(t *testing.T) {
	t.Helper()
	svc := render.NewService(project.At(f.root), console.Nop)
	_, err := svc.GenerateAll(render.ApplyOptions{})
	require.NoError(t, err)
}

func (f *walkFixture) keys(t *testing.T, e string) {
	t.Helper()
	paths := project.At(f.root)
	fm := file.NewFileManager()
	require.NoError(t, fm.MkdirAll(filepath.Dir(paths.SopsKeysFile(e)), 0o700))
	require.NoError(t, fm.WriteFile(paths.SopsKeysFile(e),
		[]byte("# Public key: age1walk\nAGE-SECRET-KEY-WALK\n"), 0o600))
	require.NoError(t, env.UpdateSopsConfig(fm, paths.SopsConfigFile(), e, "age1walk"))
	require.NoError(t, fm.WriteFile(paths.SecretsFile(e), []byte("enc\n"), 0o600))
}

func rowStatus(rep onboard.Report, id onboard.ID, envName string) (onboard.Status, bool) {
	for _, res := range rep {
		if res.Stage == id && res.Env == envName {
			return res.Status, true
		}
	}
	return 0, false
}

func rowFor(rep onboard.Report, id onboard.ID, envName string) onboard.Result {
	res, _ := reportRow(rep, id, envName)
	return res
}

func requireRowDone(t *testing.T, rep onboard.Report, id onboard.ID, envName string) {
	t.Helper()
	st, ok := rowStatus(rep, id, envName)
	require.True(t, ok, "no %s/%s row in %+v", id, envName, rep)
	assert.Equal(t, onboard.Done, st, "%s/%s", id, envName)
}

// --- the walk ---

func TestWalkFullHappyWalk(t *testing.T) {
	f := newWalkFixture(t)
	f.advanceAll(t)
	f.vault.cfg = fullVault()
	f.ui.answers = []bool{true, true, true, true}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"wizard", "generate", "scaffold", "deploy"}, f.runner.calls)
	assert.Len(t, f.ui.prompts, 4, "one confirmation each")

	for _, tc := range []struct {
		id  onboard.ID
		env string
	}{
		{onboard.Project, ""}, {onboard.Generation, ""}, {onboard.Keys, "dev"},
		{onboard.Secrets, "dev"}, {onboard.Deployment, "dev"},
	} {
		requireRowDone(t, f.ui.last, tc.id, tc.env)
	}
	assert.GreaterOrEqual(t, f.ui.shows, 2, "opening map and closing receipt")
}

// The control node is a walkable gate: with the toolchain absent the vault
// rows block behind it; saying yes runs the install once, the row renews,
// and the rows under it reopen.
func TestWalkControlToolsGateOpensVaultRows(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.advanceAll(t)
	f.control = missingControl()
	behind := f.runner.mutate
	f.runner.mutate = func(stage, e string) {
		if stage == "control" {
			f.control = readyControl() // the install realized the pins
			return
		}
		behind(stage, e)
	}
	f.vault.cfg = fullVault()
	f.ui.answers = []bool{true, true, true} // control → vault(dev) → deploy

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"control", "scaffold", "deploy"}, f.runner.calls,
		"the toolchain is asked first; nothing behind it was reachable before it")
	assert.Equal(t, []string{
		"Prepare this control node?",
		"Set up the vault for dev?",
		"Bring up the dev stack?",
	}, f.ui.prompts, "each row confirms once, in cascade order")
	requireRowDone(t, f.ui.last, onboard.ControlTools, "")
	requireRowDone(t, f.ui.last, onboard.Keys, "dev")
}

// Declining the control node leaves the vault rows honestly blocked in the
// receipt — the decline skips nothing else, it just can't unblock them.
func TestWalkControlToolsDeclineBlocksVaultRows(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.control = missingControl()
	f.ui.answers = []bool{false} // decline the control node; later rows are blocked, never asked

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Empty(t, f.runner.calls, "a declined gate runs nothing")
	// The walk declines one row at a time: control was said no to, the
	// walk moved on, and the second offer met "input died" — a soft end.
	assert.Equal(t, []string{"Prepare this control node?", "Bring up the dev stack?"}, f.ui.prompts)
	st, ok := rowStatus(f.ui.last, onboard.Keys, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st)
	assert.Contains(t, rowFor(f.ui.last, onboard.Keys, "dev").Detail, "waiting on control-tools")
}

func TestWalkSkipOneThenStop(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)

	f.ui.answers = []bool{false}
	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Empty(t, f.runner.calls, "the skipped stage never ran")
	assert.Len(t, f.ui.prompts, 1, "later rows are blocked, so nothing was re-asked")
	st, ok := rowStatus(f.ui.last, onboard.Secrets, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st)
}

// Declining everything means one no per open row: "no" never skips the rest.
func TestWalkDeclineEveryRowLeavesHonestChecklist(t *testing.T) {
	f := newWalkFixture(t)
	f.ui.answers = []bool{false} // project is the only offer; all later rows are blocked

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Empty(t, f.runner.calls, "nothing ran")
	assert.Len(t, f.ui.prompts, 1, "one row, asked once")
	st, ok := rowStatus(f.ui.last, onboard.Generation, "")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st, "the receipt still reports what remains")
}

func TestWalkYesAcceptsOffersButNeverGates(t *testing.T) {
	f := newWalkFixture(t)
	f.advanceAll(t)
	f.vault.cfg = fullVault()
	f.ui.answers = nil
	// The deploy runner simulates the risk gate declining — --yes can
	// never swallow THAT confirmation.
	f.runner.errs = map[string]error{"deploy": ErrDeclined}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{Yes: true}))

	assert.Empty(t, f.ui.prompts, "--yes asks nothing of the walk…")
	assert.Equal(t, []string{"wizard", "generate", "scaffold", "deploy"}, f.runner.calls,
		"…yet every stage ran, gate included")
	st, ok := rowStatus(f.ui.last, onboard.Deployment, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Missing, st, "a declined gate keeps the row honest")
}

func TestWalkSecretsLoopReaudits(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault("POSTGRES_PASSWORD")

	editDone := false
	f.runner.mutate = func(stage, _ string) {
		if stage == "edit" && !editDone {
			editDone = true
			f.vault.cfg = fullVault() // the human filled the vault
		}
	}
	f.ui.answers = []bool{true, true} // editor offer → deploy

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "POSTGRES_PASSWORD", "guidance BEFORE the editor offer")
	assert.Equal(t, []string{"edit", "deploy"}, f.runner.calls)
	assert.Len(t, f.ui.prompts, 2, "one confirmation each: the secrets row confirms inside its own stage")
	requireRowDone(t, f.ui.last, onboard.Secrets, "dev")
}

func TestWalkSecretsSkipLeavesOpenGuidance(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault("DESEC_TOKEN") // mailpit env: DESEC not required → clean!

	// mailpit + no-desec + no-b2: nothing is open for dev even though
	// one table key is empty — requiredness, not presence, decides.
	// The probe answers EMPTY, so deployment is the walk's only offer.
	f.ui.answers = []bool{true}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	requireRowDone(t, f.ui.last, onboard.Secrets, "dev")
}

func TestWalkStageStillOpenAfterRunIsNotReoffered(t *testing.T) {
	// "generate" succeeds but mutates nothing (conflicts, say): without
	// the tried-once rule the walk would offer the same row forever —
	// and the env rows now wait on it, so nothing behind it is offered
	// with a doomed hint either.
	f := newWalkFixture(t)
	f.write(t)
	f.ui.answers = []bool{true}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"generate"}, f.runner.calls, "each stage is offered at most once")
	requireRowDone(t, f.ui.last, onboard.Project, "")
	st, ok := rowStatus(f.ui.last, onboard.Keys, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st, "keys waits on the still-open generation")
}

func TestWalkStageFlagRunsOneStageEverywhere(t *testing.T) {
	f := newWalkFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(`shared:
  subdomains: {}
environments:
  dev:
    name: dev
  homelab:
    name: homelab
`), 0o600))
	f.generate(t)
	f.runner.mutate = func(stage, e string) {
		if stage == "scaffold" {
			f.keys(t, e)
		}
	}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{Only: onboard.Keys}))

	assert.Equal(t, []string{"scaffold", "scaffold"}, f.runner.calls, "both envs, no prompts")
	assert.Empty(t, f.ui.prompts, "--stage IS the confirmation")
}

func TestWalkStageAlreadyDoneNotesInsteadOfRunning(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{Only: onboard.Project}))

	assert.Empty(t, f.runner.calls)
	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "already complete")
}

func TestWalkWizardDeclineEndsQuietly(t *testing.T) {
	f := newWalkFixture(t) // no project.yaml anywhere
	f.ui.answers = []bool{true}
	f.runner.errs = map[string]error{"wizard": ErrDeclined}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"wizard"}, f.runner.calls)
	st, ok := rowStatus(f.ui.last, onboard.Generation, "")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st, "everything downstream stayed honestly blocked")
}

func TestWalkFromGateStartsWhereTold(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	// The probe answers empty: deployment is Missing, so From has
	// something to walk — and earlier stages are honored, not re-run.
	f.ui.answers = []bool{true}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{From: onboard.Deployment}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	assert.Len(t, f.ui.prompts, 1)
	assert.Equal(t, "Bring up the dev stack?", f.ui.prompts[0],
		"--from walks on to the stage's own question, not the row label")
}

func TestWalkEnvFilterTouchesOneEnvironment(t *testing.T) {
	f := newWalkFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(`shared:
  subdomains: {}
environments:
  dev:
    name: dev
    compose:
      mailpit: true
  prod:
    name: prod
`), 0o600))
	f.generate(t)
	f.runner.mutate = func(stage, e string) {
		if stage == "scaffold" {
			f.keys(t, e)
		}
	}
	f.vault.cfg = fullVault()
	f.ui.answers = []bool{true, true} // keys dev, then deployment dev — dev only, never prod

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{Envs: []string{"dev"}}))

	assert.Equal(t, []string{"scaffold", "deploy"}, f.runner.calls)
	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "prod")
	}
}

// --- the local-trial fork ---

// Dev is offered, never assumed: declining the trial skips every dev row
// and the walk goes straight to the environment the user deploys for
// real — while the receipt still reports the dev rows honestly open.
func TestWalkLocalTrialDeclineWalksOntoRealEnvs(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	attempted := captureAttempted(f)
	f.ui.answers = []bool{false, true, true} // no trial → vault homelab → deploy homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Set up the vault for homelab?",
		"Bring up the homelab stack?",
	}, f.ui.prompts, "one no at the fork skips the dev rows; no dev question follows")
	assert.Equal(t, []string{"scaffold/homelab", "deploy/homelab"}, *attempted,
		"nothing behind the declined trial ran")
	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "Skipping the dev trial")
	st, ok := rowStatus(f.ui.last, onboard.Keys, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Missing, st, "skipped is not done: the receipt keeps dev open")
	requireRowDone(t, f.ui.last, onboard.Deployment, "homelab")
}

// Saying yes walks dev exactly as it always did — and the fork is posed
// once, carrying the derived deployment verdict as its detail.
func TestWalkLocalTrialYesWalksDevFirst(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	f.ui.answers = []bool{true, true, true} // trial → deploy dev → vault homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Bring up the dev stack?",
		"Set up the vault for homelab?",
	}, f.ui.prompts, "accepted once, then dev's rows in cascade order, then the real env")
	require.NotEmpty(t, f.ui.details)
	assert.Equal(t, "no containers — the stack is not deployed here", f.ui.details[0],
		"the fork shows the derived deployment verdict, not a paraphrase")
}

// A trial already walked — dev's vault in place and its stack up — is a
// fact, not an offer: the journey opens straight on the real environment.
func TestWalkLocalTrialSilentWhenDevAlreadyDeployed(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.ps.containers = []compose.ContainerSummary{
		{Name: "dev-caddy-1", Service: "caddy", Status: "Up 2 minutes"},
	}
	f.ui.answers = []bool{false}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	require.NotEmpty(t, f.ui.prompts)
	assert.Equal(t, "Set up the vault for homelab?", f.ui.prompts[0],
		"dev is complete, so the walk opens on the deployment that is not")
	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "locally")
	}
}

// Selections that already answer the question bypass the fork: --yes
// accepts it (scripted walks keep taking dev), -e and --stage name what
// to run directly.
func TestWalkLocalTrialBypassedBySelections(t *testing.T) {
	cases := []struct {
		name string
		opts WalkOptions
	}{
		{"yes accepts the offer itself", WalkOptions{Yes: true}},
		{"-e pins the environment", WalkOptions{Envs: []string{"dev"}}},
		{"--stage names the row", WalkOptions{Only: onboard.Keys}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFixture(t)
			f.writeTwo(t)
			f.generate(t)
			f.vault.cfg = fullVault()
			f.advanceAll(t)

			require.NoError(t, f.walk.run(context.Background(), tc.opts))

			for _, p := range f.ui.prompts {
				assert.NotContains(t, p, "locally", "the fork never interrupts an explicit selection")
			}
		})
	}

	t.Run("--yes still walks dev before the real env", func(t *testing.T) {
		f := newWalkFixture(t)
		f.writeTwo(t)
		f.generate(t)
		f.vault.cfg = fullVault()
		f.advanceAll(t)

		require.NoError(t, f.walk.run(context.Background(), WalkOptions{Yes: true}))

		assert.Empty(t, f.ui.prompts, "--yes asks nothing")
		assert.Equal(t, []string{"scaffold", "deploy", "scaffold"}, f.runner.calls,
			"dev's cascade ran first, exactly as before the fork existed")
	})
}

func TestWalkInputDeathEndsWalkWithoutError(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.ui.answers = nil // the very first prompt hits "input died"

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Empty(t, f.runner.calls)
	assert.Equal(t, 1, f.ui.shows, "the map is still on screen and still true: no receipt is repeated")
}

// An interrupted walk must not re-pay a derivation nothing changed: the
// receipt reuses the last honest answer; only a run marks it stale.
func TestWalkStopDoesNotRedial(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.ui.aborted = errors.New("aborted") // deployment is the only open row

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Empty(t, f.runner.calls, "stopping runs nothing")
	assert.Equal(t, 1, f.ps.calls, "one derivation: the opening map; the receipt reuses it")
	assert.Equal(t, 1, f.ui.waits, "…and the spinner ran exactly once")
	assert.Equal(t, 1, f.ui.shows, "one map: it is still the truth, so the walk does not print it twice")
	st, ok := rowStatus(f.ui.last, onboard.Deployment, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Missing, st, "the receipt is the map it reuses — still true")
}

func TestWalkRunStageReDerives(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.advanceAll(t) // the deploy runner lands a running container
	f.ui.answers = []bool{true}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	assert.Greater(t, f.ps.calls, 1, "after a stage ran, the walk re-dials — the receipt verifies, it does not reuse the pre-run world")
	requireRowDone(t, f.ui.last, onboard.Deployment, "dev")
}

// Dev-first is a promise: once a real deployment started, the fork is
// retired with a note — never re-asked, never walked behind prod.
func TestWalkTrialStaleOnceRealDeployStarted(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "homelab") // the real deployment is underway
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	f.ui.answers = []bool{true} // deployment homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "locally", "the stale fork is never re-posed")
	}
	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "trial moment has passed")
	assert.Contains(t, f.ui.notes[0], "domus onboard -e dev", "the escape hatch is named")
	assert.Equal(t, []string{"deploy"}, f.runner.calls, "dev rows retired; the real env walks on")
	st, ok := rowStatus(f.ui.last, onboard.Keys, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Missing, st, "retired is not done: the receipt keeps dev open")
}

// --- the checklist's live voice ---

// Every slow probe announces its row label on the live line; checks that
// never run announce nothing.
func TestWalkCheckAnnouncesTheProbeItRuns(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	f.ui.answers = []bool{true} // deployment dev

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Contains(t, f.ui.phases, "Checking control-tools…")
	assert.Contains(t, f.ui.phases, "Checking secrets dev…")
	assert.Contains(t, f.ui.phases, "Checking deployment dev…")
	assert.NotContains(t, f.ui.phases, "Checking keys dev…",
		"a pure filesystem check is no announcement")
	assert.NotContains(t, f.ui.phases, "Checking bootstrap dev…",
		"an unwired seam announces no work it will not do")
}

// A deploy offer names its destination: "on root@203.0.113.7", not a
// mystery machine — the human confirms the WHERE with the yes.
func TestWalkDeploymentOfferNamesTheTarget(t *testing.T) {
	res := &onboard.Resolver{Targets: func(string) string { return "cloud-admin@203.0.113.7" }}
	w := newWalk(&fakeWalkUI{}, StageActions{}, res)

	q := w.questionFor(onboard.Result{Stage: onboard.Deployment, Env: "prod",
		Status: onboard.Missing, Detail: "no containers on cloud-admin@203.0.113.7 — the stack is not deployed there"})

	assert.Equal(t, "Bring up the prod stack?", q.Title)
	assert.Equal(t, "Pulls the images and starts the services on cloud-admin@203.0.113.7.", q.Purpose)
	assert.Contains(t, q.Detail, "no containers on cloud-admin@203.0.113.7 — the stack is not deployed there",
		"the row's own verdict rides along")
	assert.Contains(t, q.Detail, "What the first deploy should have proven: "+DocsDeploy,
		"the guide is on the confirm screen")
}

// A local stack deploys HERE: no endpoint is invented when there is none.
func TestWalkDeploymentOfferStaysQuietAboutLocalTargets(t *testing.T) {
	w := newWalk(&fakeWalkUI{}, StageActions{}, &onboard.Resolver{})

	q := w.questionFor(onboard.Result{Stage: onboard.Deployment, Env: "dev",
		Status: onboard.Missing, Detail: "no containers — the stack is not deployed here"})

	assert.Equal(t, "Pulls the images and starts the services.", q.Purpose)
}

func TestWalkNoEntryWhileFrontChainBlocked(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t) // no generate, no keys — the fresh-checkout state
	f.targets = remoteHomelab
	f.ui.aborted = errors.New("aborted")

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	require.NotEmpty(t, f.ui.prompts)
	assert.Equal(t, "Run project generation?", f.ui.prompts[0],
		"the first offer is the blocked-front stage, not a prod entry")
	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "Getting ready to deploy", "the entry waits for its environment's turn")
	}
	assert.Zero(t, f.dials, "nothing remote is dialled on the way")
	assert.Zero(t, f.ps.byEnv["homelab"])
}

func TestWalkOrderGenerateThenTrialThenEntry(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.advanceAll(t)
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.ui.answers = []bool{true, false} // yes generate → no trial → (entry asked, answers spent)

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Run project generation?",
		"Try the dev stack locally first?",
		"Getting ready to deploy homelab on cloud-admin@203.0.113.7 — continue?",
	}, f.ui.prompts)
	assert.Equal(t, []string{"generate"}, f.runner.calls, "the declined fork and unconfirmed entry ran nothing")
	assert.Zero(t, f.dials, "the entry was posed; its proof runs only on a yes")
}

func TestWalkDefersProbesUntilEntry(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev")
	f.keys(t, "homelab") // vaults in place: the deployment rows dial, if dialed at all
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.ui.aborted = errors.New("aborted") // the trial question is never answered

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Zero(t, f.ps.byEnv["homelab"], "prod is never dialled before the walk arrives")
	assert.NotZero(t, f.ps.byEnv["dev"], "the front environment reads live truth")
	row := rowFor(f.ui.last, onboard.Deployment, "homelab")
	assert.Equal(t, onboard.Deferred, row.Status)
	assert.Contains(t, row.Detail, "when the walk enters")
	assert.Empty(t, row.Hint, "a verdict it never read advertises no command")
	assert.Zero(t, f.dials, "the entry's proof dial waits for the entry itself")
}

func remoteHomelab(envName string) string {
	if envName == "dev" {
		return ""
	}
	return "cloud-admin@203.0.113.7"
}

func TestWalkProdEntryAnnouncesTargetThenProbes(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	f.targets = remoteHomelab
	f.ui.answers = []bool{false, true, true, true} // no trial → entry yes → vault homelab → deploy homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Getting ready to deploy homelab on cloud-admin@203.0.113.7 — continue?",
		"Set up the vault for homelab?",
		"Bring up the homelab stack?",
	}, f.ui.prompts)
	require.Greater(t, len(f.ui.details), 1)
	assert.Contains(t, f.ui.details[1], "domuscloud.cc/docs", "entry carries the docs link")
	assert.Contains(t, f.ui.notes, "ssh access proven for homelab — walking its rows.")
	assert.Equal(t, 1, f.dials, "the proof dial ran, after the yes")
	assert.Equal(t, []string{"scaffold", "deploy"}, f.runner.calls, "entry asked first; rows run after it")
}

func TestWalkProdEntryConnectivityFaultEndsOnboard(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.dialErr = errors.New("cloud-admin@203.0.113.7 did not answer over ssh within 10s — the proofs before the first deploy: https://domuscloud.cc/docs/how-to/deploy-an-environment/")
	f.ui.answers = []bool{false, true} // no trial → continue at entry → the dial says no

	err := f.walk.run(context.Background(), WalkOptions{})

	require.Error(t, err, "an unreachable destination is a fault, not a declined offer")
	assert.Contains(t, err.Error(), "did not answer over ssh")
	assert.Contains(t, err.Error(), "domuscloud.cc/docs")
	assert.Contains(t, f.ui.works, "Checking ssh access to cloud-admin@203.0.113.7…",
		"the ten-second proof runs under a spinner, not in silence")
	assert.Contains(t, f.ui.phases, "Dialling cloud-admin@203.0.113.7 (up to 10s)…")
	assert.Empty(t, f.runner.calls, "nothing behind the fault runs")
}

func TestWalkProdEntryDeclineSkipsEnv(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.targets = remoteHomelab
	f.ui.answers = []bool{false, false} // no trial → no entry

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Getting ready to deploy homelab on cloud-admin@203.0.113.7 — continue?",
	}, f.ui.prompts)
	assert.Contains(t, f.ui.notes[1], "Skipping homelab")
	assert.Zero(t, f.dials, "a declined entry never dials")
	assert.Empty(t, f.runner.calls)
	st, ok := rowStatus(f.ui.last, onboard.Keys, "homelab")
	require.True(t, ok)
	assert.Equal(t, onboard.Missing, st, "skipped is not done")
}

func TestWalkProdEntryYesStillDials(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.dialErr = errors.New("cloud-admin@203.0.113.7 did not answer over ssh within 10s")

	err := f.walk.run(context.Background(), WalkOptions{Yes: true})

	require.Error(t, err)
	assert.Empty(t, f.ui.prompts, "--yes asks nothing, yet the fault speaks for itself")
	assert.Contains(t, err.Error(), "did not answer over ssh")
}

var envStages = []onboard.ID{onboard.Keys, onboard.Secrets, onboard.Mail, onboard.Deployment, onboard.Bootstrap}

// Every walkable stage gets prose in its own terms; unlisted stages fall
// back to the row label.
func TestStageAskQuestionsAreProse(t *testing.T) {
	for id, shape := range stageAsk {
		assert.True(t, strings.HasSuffix(shape.title, "?"), "%s: %q is not a question", id, shape.title)
		assert.NotEmpty(t, shape.purpose, "%s: a question without a description says nothing", id)
	}
	for _, id := range envStages {
		shape, ok := stageAsk[id]
		require.True(t, ok, "%s has no question written for it", id)
		assert.Contains(t, shape.title, "%s", "%s: an env-scoped question must name the environment", id)
	}

	titles := map[string]bool{}
	for _, shape := range stageAsk {
		titles[shape.title] = true
	}
	assert.Len(t, titles, len(stageAsk), "no two stages ask the same question")
}

func TestWalkQuestionNamesTheEnvironment(t *testing.T) {
	w := newWalk(&fakeWalkUI{}, StageActions{}, nil)

	q := w.questionFor(onboard.Result{
		Stage:  onboard.Deployment,
		Env:    "dev",
		Detail: "stack is not running",
		Hint:   "domus deploy up -e dev",
	})

	assert.Equal(t, "Bring up the dev stack?", q.Title)
	assert.Equal(t, "Pulls the images and starts the services.", q.Purpose)
	assert.Equal(t, "stack is not running\nWhat the first deploy should have proven: "+DocsDeploy,
		q.Detail, "the derived verdict is shown, not paraphrased, above the guide line")
	assert.Equal(t, "Run", q.Affirm)
	assert.NotContains(t, q.Purpose, "%!", "no stray format verb survives the substitution")
}

// An unlisted stage is still askable: the fallback reads like a row
// label, but it is never wrong.
func TestWalkQuestionFallsBackForAnUnlistedStage(t *testing.T) {
	w := newWalk(&fakeWalkUI{}, StageActions{}, nil)

	q := w.questionFor(onboard.Result{
		Stage:  onboard.ID("future"),
		Env:    "dev",
		Detail: "not checked by this build",
		Hint:   "domus future -e dev",
	})

	assert.Equal(t, "Run future for dev?", q.Title)
	assert.Equal(t, "Runs domus future -e dev.", q.Purpose)
}

// A fresh VPS that answers ssh must NOT end the walk on a docker fault:
// provisioning is the open row, it is offered before the deploy, and the
// deploy row reads "waiting on provision" until the playbook runs.
func TestWalkProvisionsFreshHostBeforeDeploy(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev") // homelab's vault is still open: the trial fork is live
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.advanceAll(t)

	docker := false
	f.scriptProvision(func(e string) deploy.HostInfo {
		if e == "dev" {
			return deploy.HostInfo{} // local: nothing to dial
		}
		return deploy.HostInfo{Remote: true, SSH: true, Docker: docker}
	})
	behind := f.runner.mutate
	f.runner.mutate = func(stage, e string) {
		if stage == "provision" {
			docker = true // the playbook converged the machine
		}
		if behind != nil {
			behind(stage, e)
		}
	}
	f.ui.answers = []bool{false, true, true, true, true} // no trial → entry → vault → provision → deploy

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Getting ready to deploy homelab on cloud-admin@203.0.113.7 — continue?",
		"Set up the vault for homelab?",
		"Provision the homelab host?",
		"Bring up the homelab stack?",
	}, f.ui.prompts)
	assert.Equal(t, []string{"scaffold", "provision", "deploy"}, f.runner.calls,
		"the machine is prepared before its stack is brought up")
}

// Declining the playbook leaves both rows honest: the provision row stays
// Missing (skipped is not done), and the deploy row says WHY it waits.
func TestWalkProvisionDeclineLeavesDeployBlocked(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.targets = remoteHomelab
	f.advanceAll(t)
	f.scriptProvision(func(e string) deploy.HostInfo {
		if e == "dev" {
			return deploy.HostInfo{} // local trial: nothing to provision
		}
		return deploy.HostInfo{Remote: true, SSH: true}
	})
	// no trial → entry → vault → no playbook
	f.ui.answers = []bool{false, true, true, false}

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	assert.Equal(t, []string{
		"Try the dev stack locally first?",
		"Getting ready to deploy homelab on cloud-admin@203.0.113.7 — continue?",
		"Set up the vault for homelab?",
		"Provision the homelab host?",
	}, f.ui.prompts)
	assert.Equal(t, []string{"scaffold"}, f.runner.calls, "a declined playbook runs nothing")

	prov := rowFor(f.ui.last, onboard.Provision, "homelab")
	assert.Equal(t, onboard.Missing, prov.Status)
	dep := rowFor(f.ui.last, onboard.Deployment, "homelab")
	assert.Equal(t, onboard.Blocked, dep.Status)
	assert.Contains(t, dep.Detail, "waiting on provision homelab")
}

// The provisioning offer says WHERE the playbook runs and links the
// guide — an informed yes names the endpoint and the sshd rewrite.
func TestWalkProvisionOfferNamesHostAndGuide(t *testing.T) {
	f := newWalkFixture(t)
	f.targets = remoteHomelab

	q := f.walk.questionFor(onboard.Result{
		Stage:  onboard.Provision,
		Env:    "homelab",
		Detail: "no docker on cloud-admin@203.0.113.7 — the machine is not provisioned",
		Hint:   "domus provision homelab",
	})

	assert.Equal(t, "Provision the homelab host?", q.Title)
	assert.True(t, strings.HasSuffix(q.Purpose, "root SSH on port 22 on cloud-admin@203.0.113.7."),
		"the WHERE lands in the sentence, not stacked punctuation: %q", q.Purpose)
	assert.Contains(t, q.Description(), "Prerequisites and proofs: "+DocsProvision)
	assert.Contains(t, q.Description(), "no docker on cloud-admin@203.0.113.7",
		"the derived verdict rides untouched")
}

// --- the mandatory mail stage ---

// An environment whose relay refuses the credentials keeps the mail row
// open: the walk offers verification before the stack work (table order),
// and running the action leaves the row honest — the action reports, the
// checklist records. Homelab's vault is already in place, so the dev
// trial is stale and the walk opens on the real environment's mail row.
func TestWalkMailOfferedBeforeDeploy(t *testing.T) {
	f := newWalkFixture(t)
	f.writeTwo(t)
	f.generate(t)
	f.keys(t, "dev")
	f.keys(t, "homelab")
	f.vault.cfg = fullVault()
	// The relay answers — and says no.
	bad := verifiedRelay()
	bad.Set(notifications.Authenticate, notifications.Failed, "relay refused the credentials (535 invalid)")
	f.mail.rep = bad
	f.advanceAll(t)
	f.ui.answers = []bool{true, true} // run mail → deploy homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	require.Len(t, f.ui.prompts, 2)
	assert.Equal(t, "Verify homelab's mail config?", f.ui.prompts[0],
		"the mandatory relay is asked before the stack is brought up")
	assert.Contains(t, f.ui.details[0], "authenticate: relay refused the credentials",
		"the offer carries the derived rung, not a paraphrase")
	assert.Equal(t, []string{"mail", "deploy"}, f.runner.calls)
	mail := rowFor(f.ui.last, onboard.Mail, "homelab")
	assert.Equal(t, onboard.Missing, mail.Status, "running the probe is not a pass — the verdict re-derives")
	assert.Equal(t, "domus secrets edit -e homelab", mail.Hint, "a credential refusal is vault work")
}

// The relay-missing half is stated from project.yaml alone: the row is
// Missing even before any dial, the hint is the wizard, and the probe is
// never consulted for a relay that does not exist. Declining the offer
// keeps the row open — skipped is not done.
func TestWalkMailMissingStatesTheWizardRoute(t *testing.T) {
	f := newWalkFixture(t)
	// Homelab without a relay (the fixture default carries one).
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(`shared:
  subdomains: {}
environments:
  dev:
    name: dev
    compose:
      mailpit: true
  homelab:
    name: homelab
`), 0o600))
	f.generate(t)
	f.keys(t, "dev")
	f.keys(t, "homelab")
	f.vault.cfg = fullVault()
	f.advanceAll(t)
	f.ui.answers = []bool{false, true} // defer mail → deploy homelab

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	require.NotEmpty(t, f.ui.prompts)
	assert.Equal(t, "Verify homelab's mail config?", f.ui.prompts[0])
	assert.Contains(t, f.ui.details[0], "no SMTP relay")
	mail := rowFor(f.ui.last, onboard.Mail, "homelab")
	assert.Equal(t, onboard.Missing, mail.Status)
	assert.Equal(t, "domus init", mail.Hint)
	assert.Zero(t, f.mail.calls, "an unconfigured relay is a fact; the probe never dialled")
}

// Mailpit dev mail passes without a dial — the trial never meets a mail
// question.
func TestWalkMailpitMailNeedsNoDial(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t) // seqProjectYAML: dev only, mailpit
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.ui.answers = []bool{true} // just the deploy

	require.NoError(t, f.walk.run(context.Background(), WalkOptions{}))

	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "mail config")
	}
	requireRowDone(t, f.ui.last, onboard.Mail, "dev")
	assert.Zero(t, f.mail.calls, "mailpit answers from the config alone")
}

// signOffNotes are the four fixed outro lines; the sign-off names no
// environment — the checklist above it already does.
func signOffNotes() []string {
	return []string{
		"Domus has performed all automated checks.",
		"You can now validate the deployment.",
		"Read more: " + DocsSignOff,
		"Invite family members: " + DocsInvite,
	}
}

func TestSignOff(t *testing.T) {
	doneDeploy := func(envName string) onboard.Result {
		return onboard.Result{Stage: onboard.Deployment, Env: envName, Status: onboard.Done}
	}

	t.Run("fires once the machine work is proven done", func(t *testing.T) {
		ui := &fakeWalkUI{}
		w := newWalk(ui, StageActions{}, &onboard.Resolver{})
		w.last = onboard.Report{
			{Stage: onboard.Generation, Status: onboard.Done},
			doneDeploy("homelab"),
			{Stage: onboard.Bootstrap, Env: "homelab", Status: onboard.Done},
			// A vacuous bootstrap (unwired elsewhere) still reads Done.
		}
		w.signOff()

		assert.Equal(t, signOffNotes(), ui.notes)
	})

	t.Run("stays silent while anything is open", func(t *testing.T) {
		ui := &fakeWalkUI{}
		w := newWalk(ui, StageActions{}, &onboard.Resolver{})
		w.last = onboard.Report{
			doneDeploy("homelab"),
			{Stage: onboard.Bootstrap, Env: "homelab", Status: onboard.Missing, Detail: "1 of 4 steps open"},
		}
		w.signOff()
		assert.Empty(t, ui.notes, "an open required stage is not the outro moment")
	})

	t.Run("an open mail row gates the outro", func(t *testing.T) {
		ui := &fakeWalkUI{}
		w := newWalk(ui, StageActions{}, &onboard.Resolver{})
		w.last = onboard.Report{
			doneDeploy("homelab"),
			{Stage: onboard.Bootstrap, Env: "homelab", Status: onboard.Done},
			{Stage: onboard.Mail, Env: "homelab", Status: onboard.Missing, Detail: "no SMTP relay"},
		}
		w.signOff()
		assert.Empty(t, ui.notes, "mail is mandatory: the journey is not finished without it")
	})

	t.Run("a stack that never came up is nobody's sign-off", func(t *testing.T) {
		ui := &fakeWalkUI{}
		w := newWalk(ui, StageActions{}, &onboard.Resolver{})
		w.last = onboard.Report{
			{Stage: onboard.Bootstrap, Env: "homelab", Status: onboard.Unverified, Detail: "probe unavailable"},
		}
		w.signOff()
		assert.Empty(t, ui.notes, "no Done deployment, no outro")
	})

	t.Run("the outro is the same however many stacks came up", func(t *testing.T) {
		ui := &fakeWalkUI{}
		w := newWalk(ui, StageActions{}, &onboard.Resolver{})
		w.last = onboard.Report{
			doneDeploy("dev"), doneDeploy("homelab"),
			{Stage: onboard.Bootstrap, Env: "dev", Status: onboard.Done},
			{Stage: onboard.Bootstrap, Env: "homelab", Status: onboard.Done},
		}
		w.signOff()
		assert.Equal(t, signOffNotes(), ui.notes)
	})
}
