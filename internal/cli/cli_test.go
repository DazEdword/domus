package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/state"
	"github.com/dazedword/domus/internal/ui"
	"github.com/dazedword/domus/internal/ui/views"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeToolchain scripts mise and pinned tool binaries so tests don't depend on the host.
func fakeToolchain(t *testing.T) {
	t.Helper()

	bin := t.TempDir()
	m := control.MustCanonical()

	var installed []string
	for _, tool := range m.Tools {
		installed = append(installed, fmt.Sprintf(
			"%q:[{\"version\":%q,\"requested_version\":%q,\"install_path\":\"/fake\",\"installed\":true,\"source\":{\"type\":\"mise.toml\",\"path\":\"/fake/mise.toml\"}}]",
			tool.Key, tool.Pin, tool.Pin))
	}
	scripts := map[string]string{
		"mise": "#!/bin/sh\ncase \"$1\" in\n" +
			"  --version) echo '2026.11.14 linux-x64' ;;\n" +
			"  ls) printf '%s' '{" + strings.Join(installed, ",") + "}' ;;\n" +
			"esac\nexit 0\n",
		"git":   "#!/bin/sh\necho 'git version 2.45.2'\n",
		"rsync": "#!/bin/sh\necho 'rsync  version 3.3.0  protocol version 32'\n",
	}
	for _, tool := range m.Tools {
		scripts[tool.Exec] = "#!/bin/sh\necho '" + tool.Name() + " " + tool.Pin + "'\n"
	}
	for name, body := range scripts {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MISE_SHELL", "zsh")
}

// testRemoteDir is the remote_dir used by fakeProject.
const testRemoteDir = "/opt/testproject"

func fakeProject(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  dev:\n    name: dev\n  prod:\n    name: prod\n    display_name: production\n    remote_host: \"127.0.0.1\"\n    remote_user: testuser\n    remote_port: \"1\"\n    remote_dir: "+testRemoteDir+"\n"), 0o600))
	return root
}

func run(t *testing.T, in string, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer
	err := ExecuteWithArgs(context.Background(), args, strings.NewReader(in), &out)
	return out.String(), err
}

func TestVersionCommand(t *testing.T) {
	out, err := run(t, "", "version")
	require.NoError(t, err)
	assert.Contains(t, out, "domus test")
	assert.NotContains(t, out, "commit:")
	assert.NotContains(t, out, "built:")
}

func TestVersionCommandOmitsUnknownFields(t *testing.T) {
	cases := []struct {
		name   string
		info   VersionInfo
		want   []string
		reject []string
	}{
		{
			name:   "go install",
			info:   VersionInfo{Version: "0.66.0", BuiltBy: "go install"},
			want:   []string{"domus 0.66.0", "built by: go install"},
			reject: []string{"commit:", "built:"},
		},
		{
			name: "goreleaser release",
			info: VersionInfo{
				Version: "0.66.0",
				Commit:  "a6285e52926424c6de290fb5bc6c848fdb286b6f",
				Date:    "2026-12-28T09:24:00Z",
				BuiltBy: "goreleaser",
			},
			want: []string{
				"domus 0.66.0",
				"commit: a6285e52926424c6de290fb5bc6c848fdb286b6f",
				"built:  2026-12-28T09:24:00Z",
				"built by: goreleaser",
			},
		},
		{
			name:   "local checkout without VCS metadata",
			info:   VersionInfo{Version: "dev", BuiltBy: "source"},
			want:   []string{"domus dev", "built by: source"},
			reject: []string{"commit:", "built:"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			root := NewRootCommand(NewViper(), tc.info).WithStreams(strings.NewReader(""), &out)
			cmd := root.Command()
			cmd.SetArgs([]string{"version", "--plain"})
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			require.NoError(t, cmd.ExecuteContext(context.Background()))

			got := out.String()
			for _, s := range tc.want {
				assert.Contains(t, got, s)
			}
			for _, s := range tc.reject {
				assert.NotContains(t, got, s)
			}
		})
	}
}

func TestGlobalFlagsRegistered(t *testing.T) {
	out, err := run(t, "", "--help")
	require.NoError(t, err)
	for _, flag := range []string{"--dir", "--env", "--plain", "--local", "--config"} {
		assert.Contains(t, out, flag)
	}
}

func TestUnknownCommandFails(t *testing.T) {
	_, err := run(t, "", "bogus")
	require.Error(t, err)
}

func TestProjectDiscoveryError(t *testing.T) {
	t.Chdir(t.TempDir())

	_, err := run(t, "", "deploy", "ps")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no domus project found")
}

func TestDeploySetupRequiresExplicitEnv(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "deploy", "setup", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--env is required")
}

// TestDeploySetupAcceptsDOMUSEnv pins the gate to the same explicit-env
// contract every other command uses (root.envExplicit): the variable counts.
// The scaffolder itself may still fail on missing age binaries or templates —
// it must never fail with "required" once DOMUS_ENV names the env.
func TestDeploySetupAcceptsDOMUSEnv(t *testing.T) {
	root := fakeProject(t)
	t.Setenv("DOMUS_ENV", "dev")

	_, err := run(t, "", "deploy", "setup", "--dir", root)
	require.False(t, err != nil && strings.Contains(err.Error(), "--env is required"),
		"DOMUS_ENV must satisfy the explicit-env gate (err=%v)", err)
}

func TestBrokenUserConfigFailsCommands(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte("env: [unclosed\nbroken: {\n"), 0o600))

	// Commands surface the parse error instead of silently running on
	// defaults.
	_, err := run(t, "", "--config", cfg, "version")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read config file")

	// Help stays useful even when the config is broken.
	out, err := run(t, "", "--config", cfg, "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Available Commands:")
}

func TestInvalidEnvironmentRejected(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "deploy", "ps", "--dir", root, "-e", "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestEnvFlagDrivesConfigLookup(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "deploy", "ps", "--dir", root, "-e", "dev")
	require.Error(t, err)
	// Config lookup passed; env file is missing in the fake project.
	assert.Contains(t, err.Error(), "failed to load env file")
}

func TestDOMUSEnvVarBinding(t *testing.T) {
	root := fakeProject(t)
	t.Setenv("DOMUS_ENV", "fromenv")

	_, err := run(t, "", "deploy", "ps", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: fromenv")
}

func TestPlainFlagYieldsANSIFreeOutput(t *testing.T) {
	out, err := run(t, "", "version", "--plain")
	require.NoError(t, err)
	assert.NotContains(t, out, "\x1b[")
}

func TestWizardOptionsPlainRendererSelectsAccessible(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.render = ui.NewPlain(io.Discard, nil)

	opts := root.wizardOptions()
	assert.True(t, opts.Accessible)
	assert.Equal(t, forms.Palette{}, opts.Palette, "accessible mode must carry no colors")
}

func TestWizardOptionsStyledCarriesRendererPalette(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.cfg.Set("theme", "light")
	root.render = ui.NewStyledWithStyles(io.Discard, nil, ui.StylesFor("light", false), ui.ColorEnv{})

	opts := root.wizardOptions()
	assert.False(t, opts.Accessible)
	assert.Equal(t, forms.Palette(ui.StylesFor("light", false).Colors()), opts.Palette,
		"the wizard carries exactly the renderer's resolved scheme")
}

func TestWizardOptionsAutoLeavesPaletteToForms(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.cfg.Set("theme", "auto")
	root.render = ui.NewStyledWithStyles(io.Discard, nil, ui.StylesFor("dark", true), ui.ColorEnv{})

	// Empty palette: forms paints from huh's live terminal-background
	// detection. The v1 COLORFGBG guess must not pre-bake this choice.
	assert.Equal(t, forms.Options{}, root.wizardOptions())
}

func TestProvisionDeclinesWithoutTTYInput(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "n\n", "provision", "vps", "--dir", root)
	require.NoError(t, err)
	assert.Contains(t, out, "WARN: Aborted.")
}

func TestProvisionUnknownTargetFails(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "provision", "laptop", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown command "laptop" for "domus provision"`)
}

func TestSecretsMissingFilesReported(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "secrets", "edit", "--dir", root, "-e", "dev")
	require.Error(t, err)
	// The plan validates prerequisites before any prompt can run, so the
	// caller gets a typed error instead of a rendered error line.
	assert.Contains(t, err.Error(), "Encrypted secrets not found")
}

func TestHelpFlagsMirrorPflagColumns(t *testing.T) {
	set := pflag.NewFlagSet("x", pflag.ContinueOnError)
	set.String("config", "/x/y", "user config path")
	set.BoolP("force", "f", false, "skip prompts")
	set.Int("count", 0, "repeats")
	set.MarkHidden("config")

	items := helpFlags(set)
	require.Len(t, items, 2, "hidden flags stay out")
	assert.Equal(t, "      --count int", items[0].Key)
	assert.Equal(t, "repeats", items[0].Value)
	assert.Equal(t, "  -f, --force", items[1].Key)
	assert.Equal(t, "skip prompts", items[1].Value, "zero-value defaults stay hidden")

	set2 := pflag.NewFlagSet("y", pflag.ContinueOnError)
	set2.String("theme", "auto", "color theme")
	set2.Bool("local", false, "local only")
	items = helpFlags(set2)
	assert.Equal(t, "local only", items[0].Value)
	assert.Equal(t, `color theme (default "auto")`, items[1].Value, "string defaults are quoted")

	set3 := pflag.NewFlagSet("z", pflag.ContinueOnError)
	set3.IntP("verbose", "v", 2, "verbosity `n` levels")
	items = helpFlags(set3)
	assert.Equal(t, "  -v, --verbose n", items[0].Key, "UnquoteUsage names the value placeholder")
	assert.Equal(t, "verbosity n levels (default 2)", items[0].Value, "backticks unquote, the placeholder word stays, numeric default bare")
}

func TestStyledHelpRendersSections(t *testing.T) {
	var out bytes.Buffer
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"}).WithStreams(nil, &out)
	cmd := root.Command()

	views.RenderHelp(ui.NewStyled(&out, nil, ui.ColorEnv{}), helpOf(cmd))

	got := out.String()
	assert.Contains(t, got, "Domus operations")
	assert.Contains(t, got, "Usage:")
	assert.Contains(t, got, "Available Commands:")
	assert.Contains(t, got, "Flags:")
}

func TestPlainHelpMatchesCobraDefault(t *testing.T) {
	var out bytes.Buffer
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"}).WithStreams(nil, &out)
	cmd := root.Command()

	views.RenderHelp(ui.NewPlain(&out, nil), helpOf(cmd))

	got := out.String()
	assert.NotContains(t, got, "\x1b[")
	assert.Contains(t, got, "Domus operations")
	assert.Contains(t, got, "domus [command]")
	assert.Contains(t, got, "deploy")
}

func TestHelpFuncStyledViaExecute(t *testing.T) {
	out, err := run(t, "", "deploy", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Available Commands:")
	assert.Contains(t, out, "destroy")
}

func TestEnvList(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "env", "list", "--dir", root)
	require.NoError(t, err)
	assert.Contains(t, out, "dev")
	assert.Contains(t, out, "prod")
	assert.Contains(t, out, "production")
	assert.Contains(t, out, "testuser@127.0.0.1")
	// dev is the default active environment.
	assert.Contains(t, out, "*")
}

func TestEnvGetShowsDetails(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "env", "get", "prod", "--dir", root)
	require.NoError(t, err)
	assert.Contains(t, out, "Environment: prod")
	assert.Contains(t, out, "Display name:  production")
	assert.Contains(t, out, "Protected:     yes")
	assert.Contains(t, out, "Remote host:   127.0.0.1")
	assert.Contains(t, out, "Remote port:   1")
}

func TestEnvGetUnknownEnvironment(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "env", "get", "staging", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestEnvActivatePersistsDefaultEnv(t *testing.T) {
	root := fakeProject(t)
	cfgDir := t.TempDir()
	cfgFile := filepath.Join(cfgDir, "config.yaml")
	wsFile := filepath.Join(cfgDir, "workspaces.yaml")

	out, err := run(t, "", "env", "activate", "prod", "--dir", root, "--config", cfgFile)
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Active environment set to: prod")
	assert.Contains(t, out, "Stored in: "+wsFile)

	assert.FileExists(t, cfgFile)

	cfgData, err := os.ReadFile(cfgFile)
	require.NoError(t, err)
	assert.NotContains(t, string(cfgData), "prod",
		"activation writes only the workspaces file, never the config")
	data, err := os.ReadFile(wsFile)
	require.NoError(t, err)
	assert.Contains(t, string(data), "env: prod")
	assert.Contains(t, string(data), root)

	// Subsequent commands resolve the activated environment from workspace
	// memory beside the config file.
	_, err = run(t, "", "deploy", "ps", "--dir", root, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load env file")

	// The flag still wins over the stored environment.
	_, err = run(t, "", "deploy", "ps", "--dir", root, "--config", cfgFile, "-e", "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestEnvActivateRejectsUnknownEnvironment(t *testing.T) {
	root := fakeProject(t)
	cfgFile := filepath.Join(t.TempDir(), "config.yaml")

	_, err := run(t, "", "env", "activate", "staging", "--dir", root, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
	_, statErr := os.Stat(filepath.Join(filepath.Dir(cfgFile), "workspaces.yaml"))
	assert.True(t, os.IsNotExist(statErr), "workspaces file must not be written on failure")
}

func TestEnvActivateRejectsCorruptConfigFile(t *testing.T) {
	root := fakeProject(t)
	cfgDir := t.TempDir()
	cfgFile := filepath.Join(cfgDir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgFile, []byte("env: [unclosed\nbroken: {\n"), 0o600))
	original, err := os.ReadFile(cfgFile)
	require.NoError(t, err)

	_, err = run(t, "", "env", "activate", "prod", "--dir", root, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read config file")

	data, err := os.ReadFile(cfgFile)
	require.NoError(t, err)
	assert.Equal(t, string(original), string(data), "corrupt config must not be overwritten")
}

// fakeProjectWith writes a minimal project.yaml containing exactly the
// given environment names.
func fakeProjectWith(t *testing.T, names ...string) string {
	t.Helper()

	root := t.TempDir()
	var b strings.Builder
	b.WriteString("environments:\n")
	for _, n := range names {
		b.WriteString("  ")
		b.WriteString(n)
		b.WriteString(":\n    name: ")
		b.WriteString(n)
		b.WriteByte('\n')
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte(b.String()), 0o600))
	return root
}

func TestEnvActivateIsProjectScoped(t *testing.T) {
	withProd := fakeProject(t) // defines dev + prod
	devOnly := fakeProjectWith(t, "dev")
	cfgFile := filepath.Join(t.TempDir(), "config.yaml")

	_, err := run(t, "", "env", "activate", "prod", "--dir", withProd, "--config", cfgFile)
	require.NoError(t, err)

	// The activated project resolves prod from the config file...
	_, err = run(t, "", "deploy", "ps", "--dir", withProd, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.prod")

	// ...and a sibling project keeps the flag default instead of leaking.
	_, err = run(t, "", "deploy", "ps", "--dir", devOnly, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.dev")
}

func TestEnvFlagAndVarOutrankWorkspaceEnv(t *testing.T) {
	root := fakeProject(t)
	cfgFile := filepath.Join(t.TempDir(), "config.yaml")
	_, err := run(t, "", "env", "activate", "prod", "--dir", root, "--config", cfgFile)
	require.NoError(t, err)

	_, err = run(t, "", "deploy", "ps", "--dir", root, "--config", cfgFile, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.dev")

	t.Setenv("DOMUS_ENV", "dev")
	_, err = run(t, "", "deploy", "ps", "--dir", root, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.dev")
}

func TestWorkspaceEnvBeatsGlobalEnvKey(t *testing.T) {
	scoped := fakeProject(t) // defines dev + prod
	unscoped := fakeProjectWith(t, "dev")
	cfgDir := t.TempDir()
	cfgFile := filepath.Join(cfgDir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgFile, []byte("env: staging\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "workspaces.yaml"),
		[]byte(scoped+":\n  env: prod\n"), 0o600))

	_, err := run(t, "", "deploy", "ps", "--dir", scoped, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ".env.prod")

	// Checkouts without an entry still fall back to the global key.
	_, err = run(t, "", "deploy", "ps", "--dir", unscoped, "--config", cfgFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestActivateReplacesExistingWorkspaceEntry(t *testing.T) {
	root := fakeProject(t)
	cfgDir := t.TempDir()
	cfgFile := filepath.Join(cfgDir, "config.yaml")
	wsFile := filepath.Join(cfgDir, "workspaces.yaml")

	_, err := run(t, "", "env", "activate", "prod", "--dir", root, "--config", cfgFile)
	require.NoError(t, err)
	out, err := run(t, "", "env", "activate", "dev", "--dir", root, "--config", cfgFile)
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Active environment set to: dev")

	data, err := os.ReadFile(wsFile)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "env: prod")
	assert.Equal(t, 1, strings.Count(string(data), "env:"), "one entry per workspace")

	// Config settings are not just preserved by activation writes — they are
	// never touched at all: different file, different owner.
	preset := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(preset, []byte("theme: dark\nplain: true\n"), 0o600))
	original, err := os.ReadFile(preset)
	require.NoError(t, err)
	_, err = run(t, "", "env", "activate", "prod", "--dir", root, "--config", preset)
	require.NoError(t, err)
	data, err = os.ReadFile(preset)
	require.NoError(t, err)
	assert.Equal(t, string(original), string(data), "activation never rewrites the config file")
	data, err = os.ReadFile(filepath.Join(filepath.Dir(preset), "workspaces.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "env: prod")
}

// fakeProjectWithTemplates is retired: templates ship in the binary now,
// so a plain fake project exercises the real embedded payload.

func TestEnvGenerateWritesEnvFiles(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "env", "generate", "--dir", root, "-e", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Generated deploy/env/.env.dev")

	data, err := os.ReadFile(filepath.Join(root, "deploy", "env", ".env.dev"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "GENERATED")
}

func TestEnvGenerateCheckReportsDrift(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--dir", root, "-e", "dev")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"), []byte("hand edited\n"), 0o600))

	out, err := run(t, "", "env", "generate", "--check", "--dir", root, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, out, "drift: deploy/env/.env.dev")
}

func TestEnvGenerateSampleRoundTrip(t *testing.T) {
	// The shipped sample project must generate a complete instance tree and
	// then report itself drift-free — the tooling-side counterpart of the
	// instance check (`domus env generate --check --all` in a real project).
	repo, err := filepath.Abs("../..")
	require.NoError(t, err)
	sample, err := os.ReadFile(filepath.Join(repo, "project.sample.yaml"))
	require.NoError(t, err)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), sample, 0o600))

	_, err = run(t, "", "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)

	out, err := run(t, "", "env", "generate", "--check", "--all", "--dir", root)
	require.NoError(t, err, out)
	assert.Contains(t, out, "All generated files are up to date")
}

func TestRestoreIsEnvScoped(t *testing.T) {
	root := fakeProject(t)

	// --from/--to are gone: cross-env flags must no longer parse.
	_, err := run(t, "", "restore", "--from", "homelab", "--to", "dev", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown flag: --from")

	out, err := run(t, "", "restore", "--help", "--dir", root)
	require.NoError(t, err)
	assert.Contains(t, out, "restore [snapshot]")
	assert.NotContains(t, out, "--to <env>")
}

func TestRestoreAcceptsEnvFlag(t *testing.T) {
	root := fakeProject(t)

	// -e is the restore contract now, so the command must run past flag
	// parsing: it fails deeper (fake project has no compose stack), never
	// with a "disabled" rejection.
	_, err := run(t, "", "restore", "--dir", root, "-e", "homelab")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "disabled")
}

func TestRestoreVerifyRejectsEnvFlag(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "restore", "verify", "--from", "homelab", "--dir", root, "--env", "homelab")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled for 'restore verify'")

	_, err = run(t, "", "restore", "verify", "destroy", "--dir", root, "--env", "homelab")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled for 'restore verify'")
}

func TestRestoreVerifyRejectsDOMUSEnv(t *testing.T) {
	root := fakeProject(t)
	t.Setenv("DOMUS_ENV", "homelab")

	_, err := run(t, "", "restore", "verify", "--from", "homelab", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled for 'restore verify'")

	_, err = run(t, "", "restore", "verify", "destroy", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled for 'restore verify'")
}

func TestRestoreVerifyRequiresFrom(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "restore", "verify", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `required flag(s) "from" not set`)
}

func TestUpgradeSyncsAndStampsState(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)

	// A managed copy file exists and carries the payload's bytes.
	out, err := run(t, "", "upgrade", "--dir", root, "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "Upgrade complete")

	st, err := state.Load(filepath.Join(root, ".domus", "state.json"))
	require.NoError(t, err)
	assert.Equal(t, "test", st.AssetsVersion, "upgrade stamps the running binary's version")
	assert.Contains(t, st.Managed, "deploy/configs/otel/loki-config.yml")

	info, err := os.Stat(filepath.Join(root, "deploy/configs/backup/run-backup.sh"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(), "copied exec bits survive the sync")
}

func TestUpgradeKeepsHandEditsAsConflicts(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--dir", root, "-e", "dev")
	require.NoError(t, err)

	edited := filepath.Join(root, "deploy", "env", ".env.dev")
	require.NoError(t, os.WriteFile(edited, []byte("# my tuned settings\n"), 0o600))

	out, err := run(t, "", "upgrade", "--dir", root, "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "1 conflicted")

	got, err := os.ReadFile(edited)
	require.NoError(t, err)
	assert.Equal(t, "# my tuned settings\n", string(got), "upgrade must not clobber the edit")
	staged, err := os.ReadFile(edited + ".domus-new")
	require.NoError(t, err)
	assert.Contains(t, string(staged), "GENERATED")
}

func TestUpgradeAdoptThenCheckIsClean(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--dir", root, "-e", "dev")
	require.NoError(t, err)

	edited := filepath.Join(root, "deploy", "env", ".env.dev")
	require.NoError(t, os.WriteFile(edited, []byte("# adopted\n"), 0o600))

	// adopt without force: the edit wins and the file leaves the managed
	// set; --yes skips the version-control gate non-interactively.
	out, err := run(t, "", "upgrade", "--dir", root, "--adopt-all", "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "adopted")

	// The adoption removed the file from the managed set, so the follow-up
	// check no longer reports it as drift.
	out, err = run(t, "", "upgrade", "--check", "--dir", root)
	require.NoError(t, err, out)
	assert.Contains(t, out, "All managed files are up to date")

	st, err := state.Load(filepath.Join(root, ".domus", "state.json"))
	require.NoError(t, err)
	assert.True(t, st.IsOptedOut("deploy/env/.env.dev"))
}

func TestUpgradeCheckReportsStaleness(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)
	// Simulate a project synced by an older release.
	st, err := state.Load(filepath.Join(root, ".domus", "state.json"))
	require.NoError(t, err)
	st.AssetsVersion = "v0.0.1"
	require.NoError(t, st.Save(filepath.Join(root, ".domus", "state.json")))

	out, err := run(t, "", "upgrade", "--check", "--dir", root)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Scaffold last synced by v0.0.1; this CLI is test")
	assert.Contains(t, out, "All managed files are up to date")
}

func TestUpgradeVCSGateCancelsOnDecline(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--dir", root, "-e", "dev")
	require.NoError(t, err)

	// No git repo under the test fixture: the gate must surface the advice
	// and a decline ("n") cancels before any sync.
	out, err := run(t, "n\n", "upgrade", "--dir", root)
	require.NoError(t, err)
	assert.Contains(t, out, "not under version control")
	assert.Contains(t, out, "WARN: Cancelled")
	prodFile := filepath.Join(root, "deploy", "env", ".env.prod")
	_, err = os.Stat(prodFile)
	assert.True(t, os.IsNotExist(err), "declined upgrade must not have run the full sync")
}

func TestUpgradeForceAdoptAreMutuallyExclusive(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "upgrade", "--dir", root, "--force", "--adopt-all")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mutually exclusive")
}
