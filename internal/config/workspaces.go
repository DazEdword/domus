// The workspaces file: the CLI's per-checkout memory, stored beside the
// user config file as workspaces.yaml. One mapping keyed by absolute
// project root; each value is a Workspace block (today: the activated
// environment). The file is machine-owned — every write regenerates it
// whole from the entries read back, keys sorted so repeated writes are
// byte-stable — yet hand-editable: deleting a stale entry just forgets
// that workspace, and fields the CLI does not read are ignored.

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Workspace is one checkout's stored state. Values are file entries, not
// config keys, and the file is decoded with plain yaml.v3 (never Viper),
// so checkout paths keep their dots and case verbatim.
type Workspace struct {
	Env string `yaml:"env"`
}

// workspacesHeader documents the file for whoever opens it. Static text
// because the content is generated: there are no per-key descriptions to
// reflect over here.
const workspacesHeader = `# Akalule workspaces — what the CLI remembers about each checkout on
# this machine. One entry per absolute project root; 'akalule env
# activate' maintains it and commands inside a checkout fall back to
# the config file's env key when an entry is absent. Deleting a stale
# entry is always safe: it just forgets that workspace.

`

// loadWorkspaces reads the file at path. An absent or unparsable file is
// empty state, never a fatal error: workspace memory only refines
// defaults, so the CLI keeps working without it — and a damaged
// machine-owned file self-heals on the next write rather than blocking
// every command. Half-declared entries (no root or no env) are dropped.
func (s *Store) loadWorkspaces(path string) (map[string]Workspace, error) {
	data, err := s.FS.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]Workspace{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read workspaces file: %w", err)
	}
	var ws map[string]Workspace
	if err := yaml.Unmarshal(data, &ws); err != nil {
		return map[string]Workspace{}, nil
	}
	out := make(map[string]Workspace, len(ws))
	for root, entry := range ws {
		if root == "" || entry.Env == "" {
			continue
		}
		out[root] = entry
	}
	return out, nil
}

// WorkspaceEnv returns the environment remembered for projectRoot in the
// workspaces file at path: "" for an unknown workspace, an absent or
// malformed file, or a half-declared entry — every case that falls
// through to the global env key.
func (s *Store) WorkspaceEnv(path, projectRoot string) string {
	ws, err := s.loadWorkspaces(path)
	if err != nil {
		return ""
	}
	return ws[projectRoot].Env
}

// SetWorkspaceEnv records projectRoot -> envName in the workspaces file at
// path (WorkspacePath of the used config file), replacing any remembered
// entry for the same checkout. An absent file is created; a damaged one
// is regenerated (see loadWorkspaces). The write is a full regeneration:
// no merge machinery for a file whose every byte the CLI owns.
func (s *Store) SetWorkspaceEnv(path, projectRoot, envName string) error {
	ws, err := s.loadWorkspaces(path)
	if err != nil {
		return err
	}
	ws[projectRoot] = Workspace{Env: envName}

	data, err := renderWorkspaces(ws)
	if err != nil {
		return err
	}
	if err := s.FS.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	if err := s.FS.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("failed to write workspaces file: %w", err)
	}
	return nil
}

// renderWorkspaces emits the header block plus the map: yaml.v3 sorts map
// keys, so the file's entry order is stable across writes, and the encoder
// indents at 2 — one layout with the config file Store writes.
func renderWorkspaces(ws map[string]Workspace) ([]byte, error) {
	var body bytes.Buffer
	enc := yaml.NewEncoder(&body)
	enc.SetIndent(2)
	if err := enc.Encode(ws); err != nil {
		return nil, fmt.Errorf("failed to render workspaces file: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("failed to render workspaces file: %w", err)
	}
	var b bytes.Buffer
	b.WriteString(workspacesHeader)
	b.Write(body.Bytes())
	return b.Bytes(), nil
}
