package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- walkUI fake ---

type fakeWalkUI struct {
	answers []string // consumed one per Prompt; exhaustion ends the walk
	prompts []string
	notes   []string
	shows   int
	waits   int
	last    onboard.Report
}

func (u *fakeWalkUI) Show(rep onboard.Report) { u.shows++; u.last = rep }

func (u *fakeWalkUI) Note(text string) { u.notes = append(u.notes, text) }

func (u *fakeWalkUI) Wait(string) func() { u.waits++; return func() {} }

func (u *fakeWalkUI) Prompt(prompt string, _ ...ui.Choice) (string, error) {
	u.prompts = append(u.prompts, prompt)
	if len(u.answers) == 0 {
		return "", errors.New("input died")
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

// actions registers every stage the production walk registers, so tests
// exercise the walk's real capability-map behavior: an offered stage
// must be in the map.
func (r *fakeRunner) actions() stageActions {
	rec := func(key string) stageAction {
		return func(_ context.Context, e string) error { return r.record(key, e) }
	}
	return stageActions{
		onboard.Project:    rec("wizard"),
		onboard.Generation: rec("generate"),
		onboard.Keys:       rec("scaffold"),
		onboard.Secrets:    rec("edit"),
		onboard.Deployment: rec("deploy"),
		onboard.Bootstrap:  rec("bootstrap"),
	}
}

// --- stages seams: vault decrypt + deployment verdict under test control ---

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
}

func (p *fakePs) ps(context.Context, string) (compose.HealthReport, error) {
	p.calls++
	return compose.Health(p.containers), nil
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

type walkFixture struct {
	root   string
	ui     *fakeWalkUI
	runner *fakeRunner
	vault  *fakeVault
	ps     *fakePs
	walk   *walk
}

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
	f.walk = newWalk(f.ui, f.runner.actions(), res)
	return f
}

// advanceAll wires runner mutations to the REAL artifact producers: the
// walk's every confirmation moves the genuine derived state.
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
	f.ui.answers = []string{"y", "y", "y", "y"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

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

func TestWalkSkipOneThenStop(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)

	f.ui.answers = []string{"n"}
	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Empty(t, f.runner.calls, "the skipped stage never ran")
	assert.Len(t, f.ui.prompts, 1, "later rows are blocked, so nothing was re-asked")
	st, ok := rowStatus(f.ui.last, onboard.Secrets, "dev")
	require.True(t, ok)
	assert.Equal(t, onboard.Blocked, st)
}

func TestWalkSkipAllLeavesHonestChecklist(t *testing.T) {
	f := newWalkFixture(t)
	f.ui.answers = []string{"s"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Empty(t, f.runner.calls)
	require.NotEmpty(t, f.ui.notes)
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

	require.NoError(t, f.walk.run(context.Background(), walkOptions{Yes: true}))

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
	f.ui.answers = []string{"y", "e", "y"} // secrets offer → editor → deploy

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "POSTGRES_PASSWORD", "guidance BEFORE the editor offer")
	assert.Equal(t, []string{"edit", "deploy"}, f.runner.calls)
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
	f.ui.answers = []string{"y"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	requireRowDone(t, f.ui.last, onboard.Secrets, "dev")
}

func TestWalkStageStillOpenAfterRunIsNotReoffered(t *testing.T) {
	// "generate" succeeds but mutates nothing (conflicts, say): without
	// the tried-once rule the walk would offer the same row forever.
	f := newWalkFixture(t)
	f.write(t)
	f.ui.answers = []string{"y", "y"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Equal(t, []string{"generate", "scaffold"}, f.runner.calls, "each stage is offered at most once")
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

	require.NoError(t, f.walk.run(context.Background(), walkOptions{Only: onboard.Keys}))

	assert.Equal(t, []string{"scaffold", "scaffold"}, f.runner.calls, "both envs, no prompts")
	assert.Empty(t, f.ui.prompts, "--stage IS the confirmation")
}

func TestWalkStageAlreadyDoneNotesInsteadOfRunning(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)

	require.NoError(t, f.walk.run(context.Background(), walkOptions{Only: onboard.Project}))

	assert.Empty(t, f.runner.calls)
	require.NotEmpty(t, f.ui.notes)
	assert.Contains(t, f.ui.notes[0], "already complete")
}

func TestWalkWizardDeclineEndsQuietly(t *testing.T) {
	f := newWalkFixture(t) // no project.yaml anywhere
	f.ui.answers = []string{"y"}
	f.runner.errs = map[string]error{"wizard": ErrDeclined}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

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
	f.ui.answers = []string{"y"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{From: onboard.Deployment}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	assert.Len(t, f.ui.prompts, 1)
	assert.Contains(t, f.ui.prompts[0], "deployment for dev")
}

func TestWalkEnvFilterTouchesOneEnvironment(t *testing.T) {
	f := newWalkFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "project.yaml"), []byte(`shared:
  subdomains: {}
environments:
  dev:
    name: dev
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
	f.ui.answers = []string{"y", "y"} // keys dev, then deployment dev — dev only, never prod

	require.NoError(t, f.walk.run(context.Background(), walkOptions{Envs: []string{"dev"}}))

	assert.Equal(t, []string{"scaffold", "deploy"}, f.runner.calls)
	for _, p := range f.ui.prompts {
		assert.NotContains(t, p, "prod")
	}
}

func TestWalkInputDeathEndsWalkWithoutError(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.ui.answers = nil // the very first prompt hits "input died"

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Empty(t, f.runner.calls)
	assert.Equal(t, 2, f.ui.shows, "map + receipt even when input dies mid-walk")
}

// The "q takes ages" fix: quitting (or running out of input) must not
// re-pay a full derivation of a map nothing has changed since. The
// receipt reuses the last honest answer; only a run stage — even a
// failed one — marks the report stale.
func TestWalkQuitDoesNotRedial(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	f.ui.answers = []string{"q"} // deployment is the only open row

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Empty(t, f.runner.calls, "q runs nothing")
	assert.Equal(t, 1, f.ps.calls, "one derivation: the opening map; the receipt reuses it")
	assert.Equal(t, 1, f.ui.waits, "…and the spinner waited exactly once")
	assert.Equal(t, 2, f.ui.shows, "map + receipt still both render")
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
	f.ui.answers = []string{"y"}

	require.NoError(t, f.walk.run(context.Background(), walkOptions{}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	assert.Greater(t, f.ps.calls, 1, "after a stage ran, the walk re-dials — the receipt verifies, it does not reuse the pre-run world")
	requireRowDone(t, f.ui.last, onboard.Deployment, "dev")
}
