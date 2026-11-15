package onboard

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
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/stages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- presentation fake ---

type fakeShell struct {
	answers []string // consumed one per Prompt; exhaustion ends the walk
	prompts []string
	notes   []string
	shows   int
	last    stages.Report
}

func (s *fakeShell) Show(rep stages.Report) { s.shows++; s.last = rep }

func (s *fakeShell) Note(text string) { s.notes = append(s.notes, text) }

func (s *fakeShell) Prompt(prompt string, _ ...Choice) (string, error) {
	s.prompts = append(s.prompts, prompt)
	if len(s.answers) == 0 {
		return "", errors.New("input died")
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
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

func (r *fakeRunner) Wizard(context.Context) error                  { return r.record("wizard", "") }
func (r *fakeRunner) Generate(context.Context) error                { return r.record("generate", "") }
func (r *fakeRunner) Scaffold(_ context.Context, e string) error    { return r.record("scaffold", e) }
func (r *fakeRunner) EditSecrets(_ context.Context, e string) error { return r.record("edit", e) }
func (r *fakeRunner) Deploy(_ context.Context, e string) error      { return r.record("deploy", e) }
func (r *fakeRunner) Bootstrap(_ context.Context, e string) error   { return r.record("bootstrap", e) }

// --- stages seams: vault decrypt + deployment listing under test control ---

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
}

func (p *fakePs) ps(context.Context, string) ([]compose.ContainerSummary, error) {
	return p.containers, nil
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
	shell  *fakeShell
	runner *fakeRunner
	vault  *fakeVault
	ps     *fakePs
	deps   Deps
}

func newWalkFixture(t *testing.T) *walkFixture {
	t.Helper()

	root := t.TempDir()
	f := &walkFixture{
		root:   root,
		shell:  &fakeShell{},
		runner: &fakeRunner{},
		vault:  &fakeVault{},
		ps:     &fakePs{},
	}
	res := stages.New(project.At(root), filepath.Join(t.TempDir(), "config.yaml"))
	res.Loader = f.vault
	res.LookPath = func(string) (string, error) { return "/usr/bin/sops", nil }
	res.PsProbe = f.ps.ps
	// fast=true keeps remote dials out of walk tests entirely; local
	// listings (dev is local) still run, which is what we're testing.
	res.Fast = true
	f.deps = Deps{Shell: f.shell, Runner: f.runner, Resolver: res}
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

func rowStatus(rep stages.Report, id stages.ID, envName string) (stages.Status, bool) {
	for _, res := range rep {
		if res.Stage == id && res.Env == envName {
			return res.Status, true
		}
	}
	return 0, false
}

func requireRowDone(t *testing.T, rep stages.Report, id stages.ID, envName string) {
	t.Helper()
	st, ok := rowStatus(rep, id, envName)
	require.True(t, ok, "no %s/%s row in %+v", id, envName, rep)
	assert.Equal(t, stages.Done, st, "%s/%s", id, envName)
}

// --- the walk ---

func TestSequenceFullHappyWalk(t *testing.T) {
	f := newWalkFixture(t)
	f.advanceAll(t)
	f.vault.cfg = fullVault()
	f.shell.answers = []string{"y", "y", "y", "y"}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Equal(t, []string{"wizard", "generate", "scaffold", "deploy"}, f.runner.calls)
	assert.Len(t, f.shell.prompts, 4, "one confirmation each")

	for _, tc := range []struct {
		id  stages.ID
		env string
	}{
		{stages.Project, ""}, {stages.Generation, ""}, {stages.Keys, "dev"},
		{stages.Secrets, "dev"}, {stages.Deployment, "dev"},
	} {
		requireRowDone(t, f.shell.last, tc.id, tc.env)
	}
	assert.GreaterOrEqual(t, f.shell.shows, 2, "opening map and closing receipt")
}

func TestSequenceSkipOneThenStop(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)

	f.shell.answers = []string{"n"}
	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Empty(t, f.runner.calls, "the skipped stage never ran")
	assert.Len(t, f.shell.prompts, 1, "later rows are blocked, so nothing was re-asked")
	st, ok := rowStatus(f.shell.last, stages.Secrets, "dev")
	require.True(t, ok)
	assert.Equal(t, stages.Blocked, st)
}

func TestSequenceSkipAllLeavesHonestChecklist(t *testing.T) {
	f := newWalkFixture(t)
	f.shell.answers = []string{"s"}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Empty(t, f.runner.calls)
	require.NotEmpty(t, f.shell.notes)
	st, ok := rowStatus(f.shell.last, stages.Generation, "")
	require.True(t, ok)
	assert.Equal(t, stages.Blocked, st, "the receipt still reports what remains")
}

func TestSequenceYesAcceptsOffersButNeverGates(t *testing.T) {
	f := newWalkFixture(t)
	f.advanceAll(t)
	f.vault.cfg = fullVault()
	f.shell.answers = nil
	// The deploy runner simulates the risk gate declining — --yes can
	// never swallow THAT confirmation.
	f.runner.errs = map[string]error{"deploy": ErrDeclined}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{Yes: true}))

	assert.Empty(t, f.shell.prompts, "--yes asks nothing of the walk…")
	assert.Equal(t, []string{"wizard", "generate", "scaffold", "deploy"}, f.runner.calls,
		"…yet every stage ran, gate included")
	st, ok := rowStatus(f.shell.last, stages.Deployment, "dev")
	require.True(t, ok)
	assert.Equal(t, stages.Missing, st, "a declined gate keeps the row honest")
}

func TestSequenceSecretsLoopReaudits(t *testing.T) {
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
	f.shell.answers = []string{"y", "e", "y"} // secrets offer → editor → deploy

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	require.NotEmpty(t, f.shell.notes)
	assert.Contains(t, f.shell.notes[0], "POSTGRES_PASSWORD", "guidance BEFORE the editor offer")
	assert.Equal(t, []string{"edit", "deploy"}, f.runner.calls)
	requireRowDone(t, f.shell.last, stages.Secrets, "dev")
}

func TestSequenceSecretsSkipLeavesOpenGuidance(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault("DESEC_TOKEN") // mailpit env: DESEC not required → clean!

	// mailpit + no-desec + no-b2: nothing is open for dev even though
	// one table key is empty — requiredness, not presence, decides.
	// The probe answers EMPTY, so deployment is the walk's only offer.
	f.shell.answers = []string{"y"}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	requireRowDone(t, f.shell.last, stages.Secrets, "dev")
}

func TestSequenceStageStillOpenAfterRunIsNotReoffered(t *testing.T) {
	// "generate" succeeds but mutates nothing (conflicts, say): without
	// the tried-once rule the walk would offer the same row forever.
	f := newWalkFixture(t)
	f.write(t)
	f.shell.answers = []string{"y", "y"}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Equal(t, []string{"generate", "scaffold"}, f.runner.calls, "each stage is offered at most once")
}

func TestSequenceStageFlagRunsOneStageEverywhere(t *testing.T) {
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

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{Only: stages.Keys}))

	assert.Equal(t, []string{"scaffold", "scaffold"}, f.runner.calls, "both envs, no prompts")
	assert.Empty(t, f.shell.prompts, "--stage IS the confirmation")
}

func TestSequenceStageAlreadyDoneNotesInsteadOfRunning(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{Only: stages.Project}))

	assert.Empty(t, f.runner.calls)
	require.NotEmpty(t, f.shell.notes)
	assert.Contains(t, f.shell.notes[0], "already complete")
}

func TestSequenceWizardDeclineEndsQuietly(t *testing.T) {
	f := newWalkFixture(t) // no project.yaml anywhere
	f.shell.answers = []string{"y"}
	f.runner.errs = map[string]error{"wizard": ErrDeclined}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Equal(t, []string{"wizard"}, f.runner.calls)
	st, ok := rowStatus(f.shell.last, stages.Generation, "")
	require.True(t, ok)
	assert.Equal(t, stages.Blocked, st, "everything downstream stayed honestly blocked")
}

func TestSequenceFromGateStartsWhereTold(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.generate(t)
	f.keys(t, "dev")
	f.vault.cfg = fullVault()
	// The probe answers empty: deployment is Missing, so From has
	// something to walk — and earlier stages are honored, not re-run.
	f.shell.answers = []string{"y"}

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{From: stages.Deployment}))

	assert.Equal(t, []string{"deploy"}, f.runner.calls)
	assert.Len(t, f.shell.prompts, 1)
	assert.Contains(t, f.shell.prompts[0], "deployment for dev")
}

func TestSequenceEnvFilterTouchesOneEnvironment(t *testing.T) {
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
	f.shell.answers = []string{"y", "y"} // keys dev, then deployment dev — dev only, never prod

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{Envs: []string{"dev"}}))

	assert.Equal(t, []string{"scaffold", "deploy"}, f.runner.calls)
	for _, p := range f.shell.prompts {
		assert.NotContains(t, p, "prod")
	}
}

func TestSequenceInputDeathEndsWalkWithoutError(t *testing.T) {
	f := newWalkFixture(t)
	f.write(t)
	f.shell.answers = nil // the very first prompt hits "input died"

	require.NoError(t, Sequence(context.Background(), f.deps, SequenceOptions{}))

	assert.Empty(t, f.runner.calls)
	assert.Equal(t, 2, f.shell.shows, "map + receipt even when input dies mid-walk")
}
