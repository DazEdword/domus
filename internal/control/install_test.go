package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allPinsInstalled scripts the mise store as holding every canonical pin.
func allPinsInstalled() string {
	m := MustCanonical()
	var entries []string
	for _, t := range m.Tools {
		entries = append(entries, t.Key+"|"+t.Pin+"|"+t.Pin)
	}
	return installedJSON(entries...)
}

func readyHost(root string) host {
	return host{
		path: map[string]string{
			"mise": "/usr/bin/mise", "git": "/usr/bin/git", "rsync": "/usr/bin/rsync",
			"apt-get": "/usr/bin/apt-get",
		},
		env:  map[string]string{"MISE_SHELL": "zsh", "USER": "ops"},
		file: map[string][]byte{root + "/mise.toml": projectManifest()},
	}
}

// collect returns a progress sink and the getter tests assert on: the
// service's human lines arrive via the callback, while Stdout carries only
// streamed subprocess IO.
func collect() (func(string), func() string) {
	var lines []string
	return func(l string) { lines = append(lines, l) }, func() string { return strings.Join(lines, "\n") }
}

func TestInstallIdempotentWhenSatisfied(t *testing.T) {
	root := "/p"
	progress, got := collect()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
	}}
	s := testService(root, readyHost(root), ex)

	require.NoError(t, s.Install(context.Background(), InstallOptions{}, progress))
	assert.False(t, ex.calledWith("mise", "install"), "mise install is skipped when the store satisfies the pins")
	assert.Contains(t, got(), "already satisfies")
}

func TestInstallRunsMiseInstallForMissingTools(t *testing.T) {
	root := "/p"
	progress, got := collect()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`, // nothing installed yet
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
	}}
	// The streamed `mise install` fills the store, so the closing
	// verification sees the world the command created.
	ex.streamHook = func(name string, args ...string) {
		if name == "mise" && len(args) > 0 && args[0] == "install" {
			ex.outputs["mise ls --installed --json -C /p"] = allPinsInstalled()
		}
	}
	s := testService(root, readyHost(root), ex)

	require.NoError(t, s.Install(context.Background(), InstallOptions{}, progress))
	assert.True(t, ex.calledWith("mise", "install", "-C", "/p"))
	assert.Contains(t, got(), "github:getsops/sops@")
}

func TestInstallStopsWithoutMise(t *testing.T) {
	root := "/p"
	ex := &fakeExec{outputs: map[string]string{}}
	s := testService(root, host{file: map[string][]byte{root + "/mise.toml": projectManifest()}}, ex)

	err := s.Install(context.Background(), InstallOptions{}, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrMiseMissing))
	assert.Contains(t, err.Error(), "mise.jdx.dev", "the error carries the bootstrap guidance")
	assert.Empty(t, ex.streams, "nothing may run without mise")
	assert.Empty(t, ex.calls)
}

func TestInstallRequiresManifest(t *testing.T) {
	root := "/p"
	ex := &fakeExec{outputs: map[string]string{"mise --version": "2026.11.14"}}
	s := testService(root, host{path: map[string]string{"mise": "/b/mise"}}, ex)

	err := s.Install(context.Background(), InstallOptions{}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus env generate")
	assert.Empty(t, ex.streams)
}

func TestInstallConfirmsSystemPackages(t *testing.T) {
	root := "/p"
	progress, got := collect()
	h := readyHost(root)
	delete(h.path, "rsync") // rsync absent from PATH
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
		"git --version":                    "git version 2.45.0",
	}}
	s := testService(root, h, ex)

	confirmed := ""
	s.Confirm = func(prompt string) (bool, error) {
		confirmed = prompt
		// Saying yes materializes the tool for the closing verification.
		ex.streamHook = func(name string, args ...string) {
			if name == "sudo" {
				h.path["rsync"] = "/usr/bin/rsync"
				ex.outputs["rsync --version"] = "rsync  version 3.3.0"
			}
		}
		return true, nil
	}

	require.NoError(t, s.Install(context.Background(), InstallOptions{}, progress))
	assert.Contains(t, confirmed, "sudo apt-get install -y rsync")
	assert.True(t, ex.calledWith("sudo", "apt-get", "install", "-y", "rsync"),
		"the confirmed argv runs directly — no shell is involved")
	assert.False(t, ex.calledWith("sh", "-c"), "no command string round-trips through a shell")
	assert.Contains(t, got(), "installed rsync")
}

func TestInstallDeclinedLeavesCommandPrinted(t *testing.T) {
	root := "/p"
	progress, got := collect()
	h := readyHost(root)
	delete(h.path, "rsync")
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
		"git --version":                    "git version 2.45.0",
	}}
	s := testService(root, h, ex)
	s.Confirm = func(string) (bool, error) { return false, nil } // human says no

	err := s.Install(context.Background(), InstallOptions{}, progress)
	require.Error(t, err, "rsync still missing keeps the run honest")
	assert.Contains(t, got(), "run yourself: sudo apt-get install -y rsync")
	assert.False(t, ex.calledWith("sudo", "apt-get"), "nothing runs when the human declines")
}

func TestUninstallListsAndRemovesOwnedVersions(t *testing.T) {
	root := "/p"
	progress, got := collect()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
	}}
	s := testService(root, readyHost(root), ex)
	var prompt string
	s.Confirm = func(p string) (bool, error) { prompt = p; return true, nil }

	require.NoError(t, s.Uninstall(context.Background(), progress))
	assert.Contains(t, prompt, "github:getsops/sops@3.13.3")
	assert.Contains(t, prompt, "Shared mise installs")
	assert.True(t, ex.calledWith("mise", "uninstall", "-C", "/p"))
	assert.Contains(t, got(), "system packages were not touched")
}

func TestUninstallNothingInstalled(t *testing.T) {
	root := "/p"
	progress, got := collect()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`,
	}}
	s := testService(root, readyHost(root), ex)
	s.Confirm = func(string) (bool, error) {
		t.Fatal("must not ask when there is nothing to remove")
		return false, nil
	}

	require.NoError(t, s.Uninstall(context.Background(), progress))
	assert.Contains(t, got(), "nothing to remove")
	assert.Empty(t, ex.streams)
}

func TestUninstallDeclinedIsAnError(t *testing.T) {
	root := "/p"
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
	}}
	s := testService(root, readyHost(root), ex)
	s.Confirm = func(string) (bool, error) { return false, nil }

	err := s.Uninstall(context.Background(), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "declined")
	assert.False(t, ex.calledWith("mise", "uninstall"))
}

func TestUninstallStopsWithoutMise(t *testing.T) {
	root := "/p"
	ex := &fakeExec{}
	s := testService(root, host{}, ex)

	err := s.Uninstall(context.Background(), nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrMiseMissing))
}

func driftedManifest(t *testing.T) []byte {
	t.Helper()
	canonical, err := CanonicalTOML()
	require.NoError(t, err)
	// Valid TOML, still parses as a manifest, but NOT the bytes domus
	// shipped (a cloned repo's version swap, an attacker's backend, or a
	// postinstall hook all look like this from here).
	drifted := strings.ReplaceAll(string(canonical), "3.13.3", "3.9.9")
	require.NotEqual(t, string(canonical), drifted, "fixture must actually drift")
	return []byte(drifted)
}

func TestInstallDriftedManifestNoHumanRefusesTrust(t *testing.T) {
	root := "/p"
	h := readyHost(root)
	h.file[root+"/mise.toml"] = driftedManifest(t)
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`,
	}}
	progress, got := collect()
	s := testService(root, h, ex) // Confirm nil: no human to ask

	err := s.Install(context.Background(), InstallOptions{}, progress)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted")
	assert.Contains(t, got(), "differs from the manifest")
	assert.False(t, ex.calledWith("mise", "trust", root+"/mise.toml"),
		"a drifted manifest is never trusted silently")
	assert.False(t, ex.calledWith("mise", "install"),
		"nothing realizes the poisoned file")
}

func TestInstallDriftedManifestDeclined(t *testing.T) {
	root := "/p"
	h := readyHost(root)
	h.file[root+"/mise.toml"] = driftedManifest(t)
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`,
	}}
	progress, _ := collect()
	s := testService(root, h, ex)
	s.Confirm = func(string) (bool, error) { return false, nil }

	err := s.Install(context.Background(), InstallOptions{}, progress)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted")
	assert.False(t, ex.calledWith("mise", "trust", root+"/mise.toml"))
}

func TestInstallDriftedManifestConfirmedProceeds(t *testing.T) {
	root := "/p"
	h := readyHost(root)
	h.file[root+"/mise.toml"] = driftedManifest(t)
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
	}}
	progress, _ := collect()
	s := testService(root, h, ex)
	s.Confirm = func(string) (bool, error) { return true, nil }

	require.NoError(t, s.Install(context.Background(), InstallOptions{}, progress))
	assert.True(t, ex.calledWith("mise", "trust", root+"/mise.toml"),
		"the human said so")
}

func TestInstallCanonicalManifestTrustedWithoutAsking(t *testing.T) {
	root := "/p"
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": allPinsInstalled(),
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
	}}
	progress, _ := collect()
	asked := false
	s := testService(root, readyHost(root), ex)
	s.Confirm = func(string) (bool, error) { asked = true; return false, nil }

	// Canonical bytes: the generated file, no human question, no delay.
	require.NoError(t, s.Install(context.Background(), InstallOptions{}, progress))
	assert.False(t, asked, "domus' own file never interrupts an install")
	assert.True(t, ex.calledWith("mise", "trust", root+"/mise.toml"))
}
