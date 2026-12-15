//go:build integration

package integration

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// requireTools skips the test unless every named binary is on PATH. Keeping this
// as a skip (not a failure) lets the package compile and run in environments
// without sops/age without breaking CI matrix jobs that lack them.
func requireTools(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := exec.LookPath(n); err != nil {
			t.Skipf("skipping integration test: required tool %q not installed", n)
		}
	}
}

// sandbox is a self-contained domus project checkout living entirely under a
// temporary directory. Nothing in it is shared with, or derived from, the real
// repository.
type sandbox struct {
	root      string
	envName   string
	ageKey    string // path to .sops/<env>/keys.txt
	recipient string // age public key registered in .sops.yaml
	encFile   string // path to deploy/env/secrets.<env>.enc.yaml
	envFile   string // path to deploy/env/.env.<env>
}

// newSandbox builds a throwaway project with a freshly generated age keypair and
// a matching .sops.yaml creation rule. It never reads the repository's keys.
func newSandbox(t *testing.T, envName string) sandbox {
	t.Helper()
	requireTools(t, "sops", "age-keygen", "openssl")

	root := t.TempDir()
	envDir := filepath.Join(root, "deploy", "env")
	sopsDir := filepath.Join(root, ".sops", envName)
	require.NoError(t, os.MkdirAll(envDir, 0o755))
	require.NoError(t, os.MkdirAll(sopsDir, 0o700))

	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  "+envName+":\n    name: "+envName+"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(envDir, ".env."+envName),
		[]byte("DOMAIN=sandbox.home\nENVIRONMENT=integration\n"), 0o600))

	ageKey := filepath.Join(sopsDir, "keys.txt")
	recipient := genAgeKey(t, ageKey)

	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops.yaml"),
		[]byte(sopsConfigFor(envName, recipient)), 0o644))

	return sandbox{
		root:      root,
		envName:   envName,
		ageKey:    ageKey,
		recipient: recipient,
		encFile:   filepath.Join(envDir, "secrets."+envName+".enc.yaml"),
		envFile:   filepath.Join(envDir, ".env."+envName),
	}
}

// genAgeKey runs age-keygen into dest and returns the public key it printed.
func genAgeKey(t *testing.T, dest string) string {
	t.Helper()
	cmd := exec.Command("age-keygen", "-o", dest)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	require.NoError(t, cmd.Run())

	data, err := os.ReadFile(dest)
	require.NoError(t, err)
	for _, line := range strings.Split(string(data), "\n") {
		if pub, ok := strings.CutPrefix(line, "# public key: "); ok {
			return strings.TrimSpace(pub)
		}
	}
	require.FailNow(t, "age-keygen did not emit a public key comment")
	return ""
}

// sopsConfigFor renders a minimal .sops.yaml pinning recipient to the env's
// encrypted secrets file, mirroring the repo's own creation-rule layout.
func sopsConfigFor(envName, recipient string) string {
	return "creation_rules:\n" +
		"  - path_regex: secrets\\." + envName + "\\.enc\\.(yaml|json)$\n" +
		"    age: " + recipient + "\n"
}

// editorScript writes a non-interactive $EDITOR that replaces the value of the
// given top-level YAML key and returns its path. sops invokes it once per edit.
func editorScript(t *testing.T, key, value string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "editor.sh")
	body := "#!/bin/sh\n" +
		"sed -i 's|^" + key + ":.*|" + key + ": " + value + "|' \"$1\"\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o755))
	return path
}

func guiEditorScript(t *testing.T, key, value string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "code")
	body := "#!/bin/sh\n" +
		"waited=0; file=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in\n" +
		"    -w|--wait) waited=1 ;;\n" +
		"    *) file=\"$a\" ;;\n" +
		"  esac\n" +
		"done\n" +
		"[ \"$waited\" = 1 ] || exit 0\n" +
		"sed -i 's|^" + key + ":.*|" + key + ": " + value + "|' \"$file\"\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o755))
	return path
}

// isolatedEnv returns a copy of the process environment with the tool-facing
// variables the CLI reads stripped out, then re-applies the provided overrides.
// This guarantees a subprocess never inherits a real SOPS_AGE_KEY_FILE/EDITOR
// from the developer's shell or another test.
func isolatedEnv(overrides ...string) []string {
	drop := map[string]bool{
		"SOPS_AGE_KEY_FILE": true,
		"EDITOR":            true,
		"VISUAL":            true,
		"SOPS_CONFIG":       true,
	}
	var base []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if ok && drop[k] {
			continue
		}
		base = append(base, kv)
	}
	return append(base, overrides...)
}

// containsFile reports whether path exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
