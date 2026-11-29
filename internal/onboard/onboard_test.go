package onboard

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeProjectYAML(t *testing.T, content string) string {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), []byte(content), 0o600))
	return root
}

func sampleProject(t *testing.T) string {
	t.Helper()

	repo, err := filepath.Abs("../..")
	require.NoError(t, err)
	sample, err := os.ReadFile(filepath.Join(repo, "project.sample.yaml"))
	require.NoError(t, err)
	return writeProjectYAML(t, string(sample))
}

// generateToDone renders the deploy/ tree so the generation stage checks
// done against the real embedded payload (the same path `env generate
// --all` takes).
func generateToDone(t *testing.T, root string) {
	t.Helper()

	svc := render.NewService(project.At(root), console.Nop)
	_, err := svc.GenerateAll(render.ApplyOptions{})
	require.NoError(t, err)
}

// keysDev creates the three artifacts deploy setup produces for dev:
// age key, creation rule, encrypted secrets file.
func keysDev(t *testing.T, root string) {
	t.Helper()

	paths := project.At(root)
	fm := file.NewFileManager()
	require.NoError(t, fm.MkdirAll(filepath.Dir(paths.SopsKeysFile("dev")), 0o700))
	require.NoError(t, fm.WriteFile(paths.SopsKeysFile("dev"),
		[]byte("# Age identity for dev\n# Public key: age1test\nAGE-SECRET-KEY-TEST\n"), 0o600))
	require.NoError(t, env.UpdateSopsConfig(fm, paths.SopsConfigFile(), "dev", "age1test"))
	require.NoError(t, fm.WriteFile(paths.SecretsFile("dev"), []byte("enc\n"), 0o600))
}

func rowFor(t *testing.T, rep Report, stage ID, envName string) Result {
	t.Helper()

	for _, res := range rep {
		if res.Stage == stage && res.Env == envName {
			return res
		}
	}
	t.Fatalf("no row for stage %q env %q in report: %+v", stage, envName, rep)
	return Result{}
}

// missingUserCfg returns a user config path that does not exist.
func missingUserCfg(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "domus", "config.yaml")
}

// fakeControlProbe freezes the control-node verdict a resolver sees, so
// checklist tests never shell out to the host's mise.
func fakeControlProbe(rep control.Report, err error) func(context.Context) (control.Report, error) {
	return func(context.Context) (control.Report, error) { return rep, err }
}

func controlAllReady() control.Report {
	return control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Ready, Found: "2026.11.14"},
		{Tool: ManifestNameForTest, Status: control.Ready},
		{Tool: "sops", Status: control.Ready, Found: "3.13.3", Source: "mise"},
		{Tool: "age", Status: control.Ready, Found: "1.3.2", Source: "mise"},
		{Tool: "ansible-core", Status: control.Ready, Found: "2.19.3", Source: "pipx"},
		{Tool: "git", Status: control.Ready, Found: "2.45.2", Source: "system"},
		{Tool: "rsync", Status: control.Ready, Found: "3.2.7", Source: "system"},
	}}
}

// ManifestNameForTest mirrors control.ManifestName without importing the
// constant into a helper that only needs a stable label.
const ManifestNameForTest = "mise.toml"

func TestUnverifiedIsZeroValue(t *testing.T) {
	// A Result nobody checked must never claim a pass by default.
	var s Status
	assert.Equal(t, Unverified, s)
	var res Result
	assert.Equal(t, Unverified, res.Status)
}

func TestCheckFreshCheckoutWithoutProject(t *testing.T) {
	root := t.TempDir() // no project.yaml anywhere
	r := NewResolver(project.At(root), missingUserCfg(t))
	rep := r.Check(context.Background())

	// Environments are discovered from project.yaml: it does not load, so
	// no env-scoped row may exist — nothing below is invented.
	require.Len(t, rep, 4)
	assert.Nil(t, r.Project())

	assert.Equal(t, Missing, rep[0].Status, "config row is informational, still reported")
	assert.Equal(t, "domus config init", rep[0].Hint)
	assert.False(t, Failed(rep[0]), "user-config absence never fails --strict")

	assert.Equal(t, Project, rep[1].Stage)
	assert.Equal(t, Missing, rep[1].Status)
	assert.Equal(t, "project.yaml not found", rep[1].Detail)
	assert.Equal(t, "domus init", rep[1].Hint)
	assert.True(t, Failed(rep[1]))

	assert.Equal(t, Generation, rep[2].Stage)
	assert.Equal(t, Blocked, rep[2].Status)
	assert.Equal(t, "waiting on project", rep[2].Detail)
	assert.Empty(t, rep[2].Hint, "blocked rows show no hint")

	// No project means no generated mise.toml to check the machine
	// against: the tool row blocks on the project, never probes mise.
	assert.Equal(t, ControlTools, rep[3].Stage)
	assert.Equal(t, Blocked, rep[3].Status)
	assert.Equal(t, "waiting on project", rep[3].Detail)
	assert.Empty(t, rep[3].Hint)
}

func TestCheckProjectDoesNotLoad(t *testing.T) {
	root := writeProjectYAML(t, "environments:\n  dev:\n broken: {[\n")
	r := NewResolver(project.At(root), missingUserCfg(t))
	rep := r.Check(context.Background())

	require.Len(t, rep, 4)
	res := rowFor(t, rep, Project, "")
	assert.Equal(t, Missing, res.Status)
	assert.Contains(t, res.Detail, "does not load")
	assert.Equal(t, Blocked, rowFor(t, rep, Generation, "").Status)
	assert.Equal(t, Blocked, rowFor(t, rep, ControlTools, "").Status)
}

func TestCheckLoadedProjectNothingElse(t *testing.T) {
	root := writeProjectYAML(t, "shared:\n  branding:\n    project_name: Test Home\n    project_slug: testhome\nenvironments:\n  dev:\n    name: dev\n  homelab:\n    name: homelab\n")

	userCfg := missingUserCfg(t)
	r := NewResolver(project.At(root), userCfg)
	rep := r.Check(context.Background())

	// 4 non-env rows + 4 env-scoped stages × 2 environments.
	require.Len(t, rep, 4+4*2)

	projectRow := rowFor(t, rep, Project, "")
	assert.Equal(t, Done, projectRow.Status)
	assert.Contains(t, projectRow.Detail, "envs: dev, homelab")

	gen := rowFor(t, rep, Generation, "")
	assert.Equal(t, Missing, gen.Status)
	assert.Contains(t, gen.Detail, "drift")
	assert.Equal(t, "domus env generate --all", gen.Hint)

	for _, envName := range []string{"dev", "homelab"} {
		keys := rowFor(t, rep, Keys, envName)
		assert.Equal(t, Missing, keys.Status)
		assert.Equal(t, "missing: age key, creation rule, encrypted secrets", keys.Detail)
		assert.Equal(t, "domus deploy setup -e "+envName, keys.Hint)

		// Upstream order matters: generation is the FIRST missing upstream.
		sec := rowFor(t, rep, Secrets, envName)
		assert.Equal(t, Blocked, sec.Status)
		assert.Equal(t, "waiting on generation", sec.Detail)

		assert.Equal(t, Blocked, rowFor(t, rep, Deployment, envName).Status)

		// A Blocked upstream is not Missing, so bootstrap is not blocked
		// by it — it simply has no verdict from this build. But its only
		// upstream (Deployment) is Blocked, and Blocked rows do not block:
		// the honest statement is "unverified".
		b := rowFor(t, rep, Bootstrap, envName)
		assert.Equal(t, Unverified, b.Status)
		assert.Contains(t, b.Detail, "not checked by this build")
		assert.Empty(t, b.Hint, "unwired checks advertise no commands")
	}
}

func TestCheckSampleGeneratedRowsWaitOnKeys(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)

	userCfg := missingUserCfg(t)
	r := NewResolver(project.At(root), userCfg)
	r.ControlProbe = fakeControlProbe(control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Ready, Found: "2026.11.14"},
	}}, nil)
	rep := r.Check(context.Background())

	assert.Equal(t, Done, rowFor(t, rep, Generation, "").Status)
	assert.Equal(t, Done, rowFor(t, rep, ControlTools, "").Status)

	// The sample ships three environments.
	for _, envName := range []string{"dev", "homelab", "prod"} {
		keys := rowFor(t, rep, Keys, envName)
		assert.Equal(t, Missing, keys.Status, "generated tree has no keys yet")
		// Generation is done, so the next upstream is the env's own keys row.
		assert.Equal(t, "waiting on keys "+envName, rowFor(t, rep, Secrets, envName).Detail)
		assert.Equal(t, "waiting on keys "+envName, rowFor(t, rep, Deployment, envName).Detail)
	}
}

func TestCheckKeysDoneUnblocksPerEnvOnly(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysDev(t, root)

	// The config row reads the real file when it exists.
	userCfg := missingUserCfg(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(userCfg), 0o700))
	require.NoError(t, os.WriteFile(userCfg, []byte("env: dev\n"), 0o600))

	r := NewResolver(project.At(root), userCfg)
	r.Loader = &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r.LookPath = lookAll
	r.ControlProbe = fakeControlProbe(controlAllReady(), nil)
	rep := r.Check(context.Background())

	assert.Equal(t, Done, rowFor(t, rep, Config, "").Status)
	assert.Equal(t, Done, rowFor(t, rep, Keys, "dev").Status)

	// dev's keys are complete: secrets now gets a real verdict from the
	// (fake) decrypt; deployment and bootstrap stay un-wired rows.
	secretsRow := rowFor(t, rep, Secrets, "dev")
	assert.Equal(t, Done, secretsRow.Status)
	assert.Contains(t, secretsRow.Detail, "required secrets set")
	// The deployment checker exists now; the production probe is wired
	// by the CLI, and this bare resolver has none — an honest
	// "not wired", never a guessed verdict.
	assert.Equal(t, Unverified, rowFor(t, rep, Deployment, "dev").Status)
	assert.Equal(t, Unverified, rowFor(t, rep, Bootstrap, "dev").Status)

	// Homelab/prod still wait on their own keys, not dev's.
	assert.Equal(t, "waiting on keys homelab", rowFor(t, rep, Secrets, "homelab").Detail)
	assert.Equal(t, "waiting on keys prod", rowFor(t, rep, Deployment, "prod").Detail)
}

// A vault left over from a regenerated age keypair — all three artifacts
// exist, but the vault is sealed to a recipient this project's key cannot
// open — is a MISSING keys row, not a Done one: the walk must offer
// 'domus deploy setup' (the command that re-keys it) and the secrets row
// must read "waiting on keys" instead of a raw sops stderr wall.
func TestCheckKeysForeignVaultIsMissingNotDone(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysDev(t, root)
	require.NoError(t, os.WriteFile(project.At(root).SecretsFile("dev"), []byte(`data: ENC[AES256_GCM,data:fake]
sops:
    age:
        - recipient: age1foreignkey
          enc: |
            ----
`), 0o600))

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.Loader = &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r.LookPath = lookAll
	r.ControlProbe = fakeControlProbe(controlAllReady(), nil)
	rep := r.Check(context.Background())

	keys := rowFor(t, rep, Keys, "dev")
	assert.Equal(t, Missing, keys.Status)
	assert.Equal(t, "encrypted secrets sealed to a different age key", keys.Detail)
	assert.Equal(t, "domus deploy setup -e dev", keys.Hint)

	assert.Equal(t, Blocked, rowFor(t, rep, Secrets, "dev").Status)
	assert.Equal(t, "waiting on keys dev", rowFor(t, rep, Secrets, "dev").Detail)
	assert.Equal(t, "waiting on keys dev", rowFor(t, rep, Deployment, "dev").Detail)
}

// The control-tools row mirrors 'domus control check' verdicts: errors
// open the row with the completing command, warnings keep it Done, and a
// resolver without the probe reads unverified — never a guessed pass.
func TestCheckControlToolsVerdicts(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)

	missing := control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Ready},
		{Tool: "sops", Status: control.Missing, Detail: "absent from mise and from PATH", Hint: "domus control install"},
		{Tool: "ansible-core", Status: control.Blocked, Detail: "waiting on mise"},
	}}
	warned := control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Ready},
		{Tool: "sops", Status: control.Notice, Detail: "native copy, not mise-managed"},
		{Tool: "git", Status: control.Notice, Detail: "older than the floor"},
	}}

	for _, tc := range []struct {
		name   string
		probe  func(context.Context) (control.Report, error)
		status Status
		detail string
		hint   string
	}{
		{"all ready", fakeControlProbe(controlAllReady(), nil), Done, "pinned toolchain ready", ""},
		{"warnings stay done", fakeControlProbe(warned, nil), Done, "2 warning(s)", ""},
		{"errors open", fakeControlProbe(missing, nil), Missing, "missing: sops, ansible-core", "domus control install"},
		{"probe failure unverified", fakeControlProbe(control.Report{}, assert.AnError), Unverified, "toolchain check failed", ""},
		{"unwired", nil, Unverified, "not checked by this build", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewResolver(project.At(root), missingUserCfg(t))
			r.ControlProbe = tc.probe
			row := rowFor(t, r.Check(context.Background()), ControlTools, "")
			assert.Equal(t, tc.status, row.Status)
			assert.Contains(t, row.Detail, tc.detail)
			assert.Equal(t, tc.hint, row.Hint)
			if tc.status == Missing {
				assert.True(t, Failed(row), "open tool rows must fail --strict")
			}
		})
	}
}

// A Missing control-tools row blocks the env-scoped rows that shell out
// to the toolchain — the cascade the stage table promises.
func TestCheckControlToolsBlocksVaultRows(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.ControlProbe = fakeControlProbe(control.Report{Rows: []control.Row{
		{Tool: "mise", Status: control.Missing, Detail: "not found on PATH"},
	}}, nil)
	rep := r.Check(context.Background())

	assert.Equal(t, Missing, rowFor(t, rep, ControlTools, "").Status)
	assert.Equal(t, Blocked, rowFor(t, rep, Keys, "dev").Status)
	assert.Equal(t, "waiting on control-tools", rowFor(t, rep, Keys, "dev").Detail)
	assert.Equal(t, Blocked, rowFor(t, rep, Secrets, "dev").Status)
}

func TestForEnvKeepsNonEnvRows(t *testing.T) {
	root := writeProjectYAML(t, "environments:\n  dev:\n    name: dev\n  prod:\n    name: prod\n")
	r := NewResolver(project.At(root), missingUserCfg(t))
	rep := r.Check(context.Background())

	filtered := rep.ForEnv("dev")
	require.NotEmpty(t, filtered)
	for _, res := range filtered {
		assert.True(t, res.Env == "" || res.Env == "dev", "unexpected env row %q", res.Env)
	}
	// The un-filtered report really did have the other env, or this test
	// would pass vacuously.
	assert.NotEqual(t, len(rep), len(filtered))
	assert.Greater(t, len(rep.ForEnv("prod")), 0)
}

// LoadProject is the door for callers that only need project.yaml —
// the cheap half, with no probes behind it. Flag validation must never
// dial a remote daemon or decrypt a vault it is not going to report on.
func TestLoadProjectRunsNoProbes(t *testing.T) {
	root := writeProjectYAML(t, `shared:
  subdomains: {}
environments:
  dev:
    name: dev
`)
	r := NewResolver(project.At(root), missingUserCfg(t))
	probes := 0
	r.PsProbe = func(context.Context, string) (compose.HealthReport, error) {
		probes++
		return compose.HealthReport{}, nil
	}
	loader := &fakeLoader{}
	r.Loader = loader
	r.LookPath = lookAll

	proj, err := r.LoadProject()
	require.NoError(t, err)
	require.NotNil(t, proj)
	assert.Equal(t, []string{"dev"}, proj.SortedEnvironmentNames())
	assert.Equal(t, 0, probes, "no deployment dials")
	assert.Equal(t, 0, loader.calls, "no vault decrypts")

	// And Project() reads the same memoized world, no second load.
	before := *proj
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  other:\n    name: other\n"), 0o600))
	assert.Equal(t, before.Environments["dev"].Name, r.Project().Environments["dev"].Name,
		"memoized, like Check promised")
}
