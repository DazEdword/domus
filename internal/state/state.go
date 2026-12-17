// Package state is the CLI's record of what it wrote into a project: the
// scaffold baseline kept in .domus/state.json. Every file the sync engine
// manages (rendered or copied) is hashed at write time, so the next run can
// tell "stale but untouched" (safe to refresh) from "hand-edited" (never
// clobbered silently). AssetsVersion pins which CLI release last synced,
// letting commands warn that the tree predates the binary. The file is meant
// to be committed: it is team-shared bookkeeping, not local cache.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// HashPrefix tags stored digests so a future format can change detection
// without ambiguity.
const HashPrefix = "sha256:"

// State is the on-disk record; the field tags are the JSON schema.
type State struct {
	// AssetsVersion is the CLI version that last completed a sync
	// ("" until the first save).
	AssetsVersion string `json:"assetsVersion"`
	// Managed maps project-relative slash paths to the hash of the content
	// the tool last wrote there.
	Managed map[string]string `json:"managed"`
	// OptedOut lists paths the operator adopted: hand edits that won the
	// conflict, so the tool stops managing them (no refresh, no drift
	// report) until the entry is removed from this file.
	OptedOut []string `json:"optedOut,omitempty"`
	// Images records the repo-owned image pins at the last completed sync
	// (project.yaml shared.images key -> ref). Upgrade diffs the operator's
	// current pins against this baseline to tell an untouched default (safe to
	// bump to the new CLI's default) from a deliberate override (left alone).
	// Absent on projects predating pin tracking; written after the next upgrade.
	Images map[string]string `json:"images,omitempty"`
}

// New returns an empty baseline.
func New() *State {
	return &State{Managed: map[string]string{}}
}

// IsOptedOut reports whether the operator owns rel.
func (s *State) IsOptedOut(rel string) bool {
	return slices.Contains(s.OptedOut, rel)
}

// Load reads the state file. Absence is not an error: a project without a
// baseline is simply unrecorded (first sync or pre-state project), so Load
// returns an empty State. Malformed JSON surfaces — a half-read baseline
// must not silently authorize clobbers.
func Load(path string) (*State, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return New(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read scaffold state: %w", err)
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("failed to parse scaffold state %s: %w", path, err)
	}
	if s.Managed == nil {
		s.Managed = map[string]string{}
	}
	return &s, nil
}

// Save writes the state file atomically (temp + rename in the same dir).
func (s *State) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("failed to create %s: %w", filepath.Dir(path), err)
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode scaffold state: %w", err)
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("failed to update scaffold state: %w", err)
	}
	return nil
}

// Hash is the baseline digest of one managed file's content.
func Hash(content []byte) string {
	sum := sha256.Sum256(content)
	return HashPrefix + hex.EncodeToString(sum[:])
}
