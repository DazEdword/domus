package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dazedword/domus/internal/command"
)

// miseFloor is the minimum mise release whose behavior this package relies
// on: the pipx: backend (ansible-core), the github: backend (sops/age), and
// `mise ls --installed --json` with per-entry source attribution.
const miseFloor = "2025.1.0"

// installedEntry is one record of `mise ls --installed --json`. A tool key
// can carry several installed versions; `source` names the config file
// that requested it, which is how "requested by THIS project" is told from
// "already on the machine from elsewhere".
type installedEntry struct {
	Version          string `json:"version"`
	RequestedVersion string `json:"requested_version"`
	InstallPath      string `json:"install_path"`
	Installed        bool   `json:"installed"`
	Source           struct {
		Type string `json:"type"`
		Path string `json:"path"`
	} `json:"source"`
}

// miseInstalled maps tool keys to their installed records. An absent key
// means mise has nothing installed for it.
func (s *Service) miseInstalled(ctx context.Context) (map[string][]installedEntry, error) {
	out, err := s.Exec.RunWithOutput(ctx, "mise", "ls", "--installed", "--json", "-C", s.Root)
	if err != nil {
		return nil, fmt.Errorf("mise install state unreadable: %w", err)
	}
	var m map[string][]installedEntry
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		return nil, fmt.Errorf("mise returned unparsable install state: %w", err)
	}
	return m, nil
}

// miseVersion reports the installed mise release ("2026.11.14"), or an
// error when mise is absent or unparseable.
func (s *Service) miseVersion(ctx context.Context) (string, error) {
	out, err := s.Exec.RunWithOutput(ctx, "mise", "--version")
	if err != nil {
		return "", err
	}
	v := extractVersion(out)
	if v == "" {
		return "", fmt.Errorf("mise version unreadable in %q", strings.TrimSpace(out))
	}
	return v, nil
}

// installMiseTools realizes the project's mise.toml: `mise install -C
// <root>` installs every request mise is missing and nothing it already
// has (the idempotence is mise's own). force re-resolves even a version
// that is present.
func (s *Service) installMiseTools(ctx context.Context, force bool) error {
	args := []string{"install", "-C", s.Root}
	if force {
		args = append(args, "--force")
	}
	return s.Exec.RunStream(ctx, s.streamOpts(), "mise", args...)
}

// uninstallMise removes exactly the listed key@version installations.
// mise keeps other projects' copies alone only when versions differ —
// installs are shared per machine, which is why the confirmation lists
// versions, not just tools.
func (s *Service) uninstallMise(ctx context.Context, specs []string) error {
	args := append([]string{"uninstall", "-C", s.Root}, specs...)
	return s.Exec.RunStream(ctx, s.streamOpts(), "mise", args...)
}

func (s *Service) streamOpts() command.StreamOptions {
	return command.StreamOptions{
		Stdin:  s.Stdin,
		Stdout: s.stdout(),
		Stderr: s.stderr(),
	}
}

// trustManifest marks the project's GENERATED mise.toml trusted so
// non-interactive mise commands (install, ls, bin-paths) can read it: the
// file domus wrote itself — inline backend options like sops' `bin`
// suppress mise's plain-[tools] auto-trust, and a spawned child cannot
// answer mise's prompt. Idempotent, silent; a failure just leaves mise
// refusing the file, which Check reports.
func (s *Service) trustManifest(ctx context.Context) {
	_, _ = s.Exec.RunWithOutput(ctx, "mise", "trust", ManifestPath(s.Root))
}

func (s *Service) trustManifestGuarded(ctx context.Context, progress func(line string)) error {
	data, err := s.ReadFile(ManifestPath(s.Root))
	canonical, cerr := CanonicalTOML()
	if err == nil && cerr == nil && bytes.Equal(data, canonical) {
		s.trustManifest(ctx)
		return nil
	}

	progress("mise.toml differs from the manifest shipped in this domus build.")
	progress("Trusting it lets mise install whatever it requests, including build hooks.")
	if !s.confirm("Trust this mise.toml anyway? [y/N] ") {
		return errors.New("mise.toml left untrusted: review it against 'domus control check' output, " +
			"run 'domus env generate' to restore canonical pins, or 'mise trust mise.toml' to accept it deliberately")
	}
	s.trustManifest(ctx)
	return nil
}

// activatedInShell reports whether mise has taken over this shell:
// `mise activate` exports MISE_SHELL, and the shim directory on PATH is
// the activation-free equivalent that still resolves tools interactively.
// Without either, only `mise exec`/this CLI see the pinned tools — the
// fact behind check's shell-integration note.
func (s *Service) activatedInShell() bool {
	if s.Getenv("MISE_SHELL") != "" {
		return true
	}
	dataDir := s.Getenv("MISE_DATA_DIR")
	if dataDir == "" {
		home := s.Getenv("HOME")
		if home == "" {
			return false
		}
		dataDir = home + "/.local/share/mise"
	}
	shimDir := dataDir + "/shims"
	for _, dir := range strings.Split(s.Getenv("PATH"), string(filepath.ListSeparator)) {
		if dir == shimDir {
			return true
		}
	}
	return false
}
