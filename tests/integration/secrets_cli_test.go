//go:build integration

package integration

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	cliOnce   sync.Once
	cliBin    string
	cliBinDir string
	cliErr    error
)

// cliBinary builds the domus CLI once for the package into a temp dir that is
// removed in TestMain. Building the real binary (rather than calling into the
// packages) makes these true end-to-end tests of the commands users run.
func cliBinary(t *testing.T) string {
	t.Helper()
	cliOnce.Do(func() {
		cliBinDir, cliErr = os.MkdirTemp("", "domus-cli-e2e-")
		if cliErr != nil {
			return
		}
		cliBin = filepath.Join(cliBinDir, "domus")
		cmd := exec.Command("go", "build", "-o", cliBin,
			"github.com/dazedword/domus/cmd/domus")
		var b bytes.Buffer
		cmd.Stdout, cmd.Stderr = &b, &b
		if err := cmd.Run(); err != nil {
			cliErr = fmt.Errorf("build domus for e2e failed: %w\n%s", err, b.String())
		}
	})
	require.NoError(t, cliErr)
	return cliBin
}

func TestMain(m *testing.M) {
	code := m.Run()
	if cliBinDir != "" {
		_ = os.RemoveAll(cliBinDir)
	}
	os.Exit(code)
}

// runCLI executes the built binary against the sandbox project and returns its
// combined output plus exit code. It never points at the real repository.
func runCLI(t *testing.T, sb sandbox, stdin string, env []string, args ...string) (string, int) {
	t.Helper()
	bin := cliBinary(t)

	full := append([]string{"--dir", sb.root, "--plain"}, args...)
	cmd := exec.Command(bin, full...)
	cmd.Dir = sb.root
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()

	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else {
		require.NoError(t, err, "CLI invocation failed to start")
	}
	return out.String(), code
}

func TestCLI_EncryptEditDecrypt(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()

	// 1. Bootstrap the encrypted file through the CLI.
	out, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code, out)
	require.True(t, fileExists(sb.encFile))

	raw, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "ENC[", "CLI encrypt must produce ciphertext")

	// 2. Decrypt to stdout.
	out, code = runCLI(t, sb, "", env, "-e", "dev", "secrets", "decrypt")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "POSTGRES_PASSWORD:")
	assert.NotContains(t, out, "ENC[", "CLI decrypt must print plaintext")

	// 3. Edit in place with a scripted editor.
	editEnv := isolatedEnv("EDITOR=" + editorScript(t, "POSTGRES_PASSWORD", "cli-edited-42"))
	out, code = runCLI(t, sb, "", editEnv, "-e", "dev", "secrets", "edit")
	require.Equal(t, 0, code, out)

	out, code = runCLI(t, sb, "", env, "-e", "dev", "secrets", "decrypt")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "POSTGRES_PASSWORD: cli-edited-42", "edit must persist through decrypt")

	// On-disk value stays encrypted.
	raw, err = os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "cli-edited-42", "plaintext must never reach disk")
}

func TestCLI_EditGuiEditorNeedsWait(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()
	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code)

	relay := guiEditorScript(t, "POSTGRES_PASSWORD", "gui-edited-7")

	bare := isolatedEnv("EDITOR=" + relay)
	out, code := runCLI(t, sb, "", bare, "-e", "dev", "secrets", "edit")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "No changes made")

	waited := isolatedEnv("EDITOR=" + relay + " --wait")
	out, code = runCLI(t, sb, "", waited, "-e", "dev", "secrets", "edit")
	require.Equal(t, 0, code, out)

	out, code = runCLI(t, sb, "", env, "-e", "dev", "secrets", "decrypt")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "POSTGRES_PASSWORD: gui-edited-7",
		"a user-set wait flag must reach the editor intact")
}

func TestCLI_EditWithoutChangesExitsClean(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()
	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code)

	before, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)

	noopEnv := isolatedEnv("EDITOR=true")
	out, code := runCLI(t, sb, "", noopEnv, "-e", "dev", "secrets", "edit")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "No changes made")

	after, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "the vault must stay byte-identical")
}

func TestCLI_EncryptRefusesExisting(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()

	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code)

	out, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	assert.NotEqual(t, 0, code, "second bootstrap must fail")
	assert.Contains(t, out, "already exist")
}

func TestCLI_MissingKeyFailsLoud(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()
	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code)

	require.NoError(t, os.Remove(sb.ageKey))

	out, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "decrypt")
	assert.NotEqual(t, 0, code, "missing key must abort, not print empty secrets")
	assert.True(t,
		strings.Contains(out, "Age key not found") || strings.Contains(out, "age identity key"),
		"output should explain the missing key: %s", out)
}

func TestCLI_SelfDeployViaSopsKeyFile(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()
	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code)

	// Simulate deploying from the same machine: key provisioned outside the repo.
	outside := filepath.Join(t.TempDir(), "dev.keys.txt")
	data, err := os.ReadFile(sb.ageKey)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(outside, data, 0o600))
	require.NoError(t, os.Remove(sb.ageKey))

	override := isolatedEnv("SOPS_AGE_KEY_FILE=" + outside)
	out, code := runCLI(t, sb, "", override, "-e", "dev", "secrets", "decrypt")
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "POSTGRES_PASSWORD:")
	assert.NotContains(t, out, "ENC[")
}
