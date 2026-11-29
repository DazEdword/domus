package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/control"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The control group is thin cobra plumbing over internal/control, whose
// verdict tables are tested there; these tests pin the SURFACE: group
// help lists the verbs, every verb demands a project (the requested state
// is the project's mise.toml), and --force exists where promised.

func TestControlGroupHelp(t *testing.T) {
	out, err := run(t, "", "control")
	require.NoError(t, err, "bare group prints help")
	assert.Contains(t, out, "check")
	assert.Contains(t, out, "install")
	assert.Contains(t, out, "uninstall")
	assert.Contains(t, out, "control node", "group short describes the domain")
}

func TestControlUnknownSubcommand(t *testing.T) {
	_, err := run(t, "", "control", "doctor")
	require.Error(t, err, "the group rejects unknown verbs (groupCmd contract)")
}

func TestControlVerbsRequireProject(t *testing.T) {
	// No --dir: the command searches upward from the test's working
	// directory, and no domus project exists there. (--dir names a root
	// explicitly and is the caller's assertion, so it cannot fail this
	// way.) Each verb must refuse before ever probing the host.
	wd := t.TempDir()
	t.Chdir(wd)
	for _, verb := range []string{"check", "install", "uninstall"} {
		_, err := run(t, "", "control", verb)
		require.Error(t, err, "%s outside a project must fail", verb)
		assert.Contains(t, err.Error(), "no domus project found",
			"%s names the missing project, never probes the host", verb)
	}
}

func TestControlInstallFlagHelp(t *testing.T) {
	out, err := run(t, "", "control", "install", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "--force")
	assert.Contains(t, out, "mise")
}

func TestControlCheckHelpStatesExitContract(t *testing.T) {
	out, err := run(t, "", "control", "check", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "exit 1", "the warning-vs-error exit rule is documented at the verb")
	assert.Contains(t, out, "mise first", "the resolution precedence is stated where operators read it")
}

func TestControlCheckInsideProjectMissingManifest(t *testing.T) {
	fakeToolchain(t)
	root := fakeProject(t)
	// Inside a project the verb runs for real; with no mise.toml generated
	// yet the verdict must name the completing stage. The toolchain itself
	// is scripted, so this holds on every machine.
	out, err := run(t, "", "control", "check", "--dir", root, "--plain")
	require.Error(t, err, "no manifest is an error verdict")
	assert.Contains(t, err.Error(), "mise.toml missing")
	assert.Contains(t, out, "domus env generate")
}

// Ensure the fakeProject helper's path is the one the command reads.
func TestControlCheckInsideProjectUsesManifestAtRoot(t *testing.T) {
	fakeToolchain(t)
	root := fakeProject(t)
	canonical, err := control.CanonicalTOML()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "mise.toml"), canonical, 0o644))
	// The generated manifest plus the scripted toolchain clear every row:
	// the verb reads the project root's mise.toml — not $CWD's — and the
	// verdict is the fixture's, never the runner's.
	out, err := run(t, "", "control", "check", "--dir", root, "--plain")
	require.NoError(t, err, "a scripted toolchain at the pins answers clean: %s", out)
	assert.Contains(t, out, "mise.toml")
	assert.NotContains(t, out, "missing")
	assert.Contains(t, out, "done")
}
