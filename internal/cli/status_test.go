package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusFixture pins the user config to an empty XDG home and scripts the
// control-node toolchain, so the checklist is the fixture's truth — never
// the machine's — regardless of what runs the tests.
func statusFixture(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeToolchain(t)
	return fakeProject(t) // dev + prod, loads, nothing generated or scaffolded
}

func TestStatusPlainChecklist(t *testing.T) {
	root := statusFixture(t)

	out, err := run(t, "", "status", "--dir", root, "--plain")
	require.NoError(t, err, out)

	// Vocabulary: informational open row, done row, drift row, blocked
	// rows and unwired rows all present, in table order.
	assert.Contains(t, out, "missing")
	assert.Contains(t, out, "domus config init")
	assert.Contains(t, out, "project.yaml loads (envs: dev, prod)")
	assert.Contains(t, out, "domus env generate --all")
	assert.Contains(t, out, "domus deploy setup -e dev")
	assert.Contains(t, out, "keys prod")
	assert.Contains(t, out, "waiting on generation")
	assert.Contains(t, out, "unverified")
	assert.Contains(t, out, "probe unavailable")
	// Hints never advertise commands this build lacks, and unwired or
	// unverified rows advertise none at all: the bootstrap pointer is
	// detail text, not a hint arrow.
	assert.NotContains(t, out, "→ domus deploy bootstrap")
	assert.NotContains(t, out, "→ domus secrets check")
}

func TestStatusHeaderActiveEnv(t *testing.T) {
	root := statusFixture(t)

	out, err := run(t, "", "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "envs: dev, prod — active: dev")

	out, err = run(t, "", "status", "--dir", root, "--plain", "-e", "prod")
	require.NoError(t, err, out)
	assert.Contains(t, out, "active: prod")
}

func TestStatusStrictFailsOnOpenStages(t *testing.T) {
	root := statusFixture(t)

	_, err := run(t, "", "status", "--dir", root, "--strict")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "onboarding stage(s) incomplete")
}

func TestStatusEnvFilterAndInvalidEnv(t *testing.T) {
	root := statusFixture(t)

	out, err := run(t, "", "status", "--dir", root, "--plain", "-e", "dev")
	require.NoError(t, err, out)
	assert.Contains(t, out, "keys dev")
	assert.NotContains(t, out, "keys prod")

	_, err = run(t, "", "status", "--dir", root, "-e", "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestStatusOutsideProject(t *testing.T) {
	t.Chdir(t.TempDir())

	_, err := run(t, "", "status")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no domus project found")
}

func TestStatusGeneratedTreeIsDone(t *testing.T) {
	root := statusFixture(t)

	_, err := run(t, "", "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)

	out, err := run(t, "", "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "deploy/ matches project.yaml/payload")
	// With generation done, env rows wait on their own keys instead.
	assert.Contains(t, out, "waiting on keys dev")
}

// TestStatusUserConfigPresent lifts the informational row to done and
// must change nothing else.
func TestStatusUserConfigPresent(t *testing.T) {
	root := statusFixture(t)
	cfg := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "domus", "config.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfg), 0o700))
	require.NoError(t, os.WriteFile(cfg, []byte("env: dev\n"), 0o600))

	out, err := run(t, "", "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "user config present")
	assert.NotContains(t, out, "domus config init")
}
