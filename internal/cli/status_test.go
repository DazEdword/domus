package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusFixture points the CLI at an absent user config (--config into a
// private temp dir) and scripts the control-node toolchain, so the
// checklist is the fixture's truth — never the machine's — regardless of
// what runs the tests. It returns the project root and the config path.
func statusFixture(t *testing.T) (string, string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	fakeToolchain(t)
	return fakeProject(t), cfg // dev + prod, loads, nothing generated or scaffolded
}

func TestStatusPlainChecklist(t *testing.T) {
	root, cfg := statusFixture(t)

	out, err := run(t, "", "--config", cfg, "status", "--dir", root, "--plain")
	require.NoError(t, err, out)

	// Vocabulary: informational open row, done row, drift row, blocked
	// rows and unwired rows all present, in table order. And the
	// derivation announces itself: no silent dials on a multi-second run.
	assert.Contains(t, out, "Checking project status…")
	assert.Contains(t, out, "Checking bootstrap dev…")
	assert.Contains(t, out, "missing")
	assert.Contains(t, out, "domus config init")
	assert.Contains(t, out, "project.yaml loads (envs: dev, prod)")
	assert.Contains(t, out, "domus env generate --all")
	// Keys waits on generation: setup's env file is the rendered tree's
	// artifact, so the blocked row must not advertise 'deploy setup'.
	assert.Contains(t, out, "keys dev")
	assert.NotContains(t, out, "domus deploy setup -e dev")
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
	root, cfg := statusFixture(t)

	out, err := run(t, "", "--config", cfg, "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "envs: dev, prod — active: dev")

	out, err = run(t, "", "--config", cfg, "status", "--dir", root, "--plain", "-e", "prod")
	require.NoError(t, err, out)
	assert.Contains(t, out, "active: prod")
}

func TestStatusStrictFailsOnOpenStages(t *testing.T) {
	root, cfg := statusFixture(t)

	_, err := run(t, "", "--config", cfg, "status", "--dir", root, "--strict")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "onboarding stage(s) incomplete")
}

func TestStatusEnvFilterAndInvalidEnv(t *testing.T) {
	root, cfg := statusFixture(t)

	out, err := run(t, "", "--config", cfg, "status", "--dir", root, "--plain", "-e", "dev")
	require.NoError(t, err, out)
	assert.Contains(t, out, "keys dev")
	assert.NotContains(t, out, "keys prod")

	_, err = run(t, "", "--config", cfg, "status", "--dir", root, "-e", "staging")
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
	root, cfg := statusFixture(t)

	_, err := run(t, "", "--config", cfg, "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)

	out, err := run(t, "", "--config", cfg, "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "deploy/ matches project.yaml/payload")
	// With generation done, env rows wait on their own keys instead.
	assert.Contains(t, out, "waiting on keys dev")
}

// TestStatusUserConfigPresent lifts the informational row to done and
// must change nothing else.
func TestStatusUserConfigPresent(t *testing.T) {
	root, cfg := statusFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(cfg), 0o700))
	require.NoError(t, os.WriteFile(cfg, []byte("env: dev\n"), 0o600))

	out, err := run(t, "", "--config", cfg, "status", "--dir", root, "--plain")
	require.NoError(t, err, out)
	assert.Contains(t, out, "user config present")
	assert.NotContains(t, out, "domus config init")
}
