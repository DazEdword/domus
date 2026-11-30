package control

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dazedword/domus/internal/assets"
	"github.com/pelletier/go-toml/v2"
)

// ErrManifestMissing reports that the project has no mise.toml — the
// control-node contract is a GENERATED file (internal/assets/static), so
// its absence names the completing stage: `domus env generate`.
var ErrManifestMissing = errors.New("no mise.toml in the project root")

// ManifestName is the project-relative control-node manifest file.
const ManifestName = "mise.toml"

// ToolRequest is one [tools] entry of a mise config: the key as written,
// the version request, and the executable the tool is expected to put on
// PATH (mise's pipx backend installs the `ansible` binaries for the
// `ansible-core` package, so the exec name is not always the key's tail).
type ToolRequest struct {
	Key  string // e.g. "github:getsops/sops"
	Pin  string // version request as written, e.g. "3.13.3"
	Exec string // binary the tool provides, e.g. "sops"
}

// Name is the display name: the key's tail without its backend prefix.
func (t ToolRequest) Name() string {
	_, tail, found := strings.Cut(t.Key, ":")
	if !found {
		tail = t.Key
	}
	if i := strings.LastIndex(tail, "/"); i >= 0 {
		tail = tail[i+1:]
	}
	return tail
}

// Manifest is a parsed [tools] table, ordered for display.
type Manifest struct {
	Tools []ToolRequest
}

// Tool finds a request by config key.
func (m Manifest) Tool(key string) (ToolRequest, bool) {
	for _, t := range m.Tools {
		if t.Key == key {
			return t, true
		}
	}
	return ToolRequest{}, false
}

// ManifestPath is the project's mise.toml location.
func ManifestPath(root string) string { return filepath.Join(root, ManifestName) }

// execOverrides maps tool keys whose installed binary does not match the
// key tail. Kept with the manifest so the pairing lives in one place.
var execOverrides = map[string]string{
	"pipx:ansible-core": "ansible",
}

// displayOrder anchors the canonical control-node tools; anything else a
// user adds to mise.toml sorts after them, alphabetically.
var displayOrder = []string{"github:getsops/sops", "github:FiloSottile/age", "pipx:ansible-core"}

// parseMiseTools reads the [tools] table of mise config bytes. Values are
// either plain version strings or inline tables (version = "...", bin =
// "...", any other backend options are carried but not interpreted).
func parseMiseTools(data []byte) (Manifest, error) {
	var doc struct {
		Tools map[string]any `toml:"tools"`
	}
	if err := toml.Unmarshal(data, &doc); err != nil {
		return Manifest{}, fmt.Errorf("failed to parse %s: %w", ManifestName, err)
	}
	var m Manifest
	for key, val := range doc.Tools {
		req := ToolRequest{Key: key, Exec: defaultExec(key)}
		switch v := val.(type) {
		case string:
			req.Pin = v
		case map[string]any:
			if ver, ok := v["version"].(string); ok {
				req.Pin = ver
			}
			if bin, ok := v["bin"].(string); ok {
				req.Exec = bin
			}
		default:
			return Manifest{}, fmt.Errorf("%s: tool %q has an unsupported request form", ManifestName, key)
		}
		if req.Pin == "" {
			return Manifest{}, fmt.Errorf("%s: tool %q has no version request", ManifestName, key)
		}
		m.Tools = append(m.Tools, req)
	}
	sort.Slice(m.Tools, func(i, j int) bool {
		oi, oj := displayIndex(m.Tools[i].Key), displayIndex(m.Tools[j].Key)
		if oi != oj {
			return oi < oj
		}
		return m.Tools[i].Key < m.Tools[j].Key
	})
	return m, nil
}

func defaultExec(key string) string {
	if ov, ok := execOverrides[key]; ok {
		return ov
	}
	t := ToolRequest{Key: key}
	return t.Name()
}

func displayIndex(key string) int {
	for i, k := range displayOrder {
		if k == key {
			return i
		}
	}
	return len(displayOrder)
}

// LoadProjectManifest parses the project's mise.toml.
func (s *Service) LoadProjectManifest() (Manifest, error) {
	data, err := s.ReadFile(ManifestPath(s.Root))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Manifest{}, ErrManifestMissing
		}
		return Manifest{}, fmt.Errorf("failed to read %s: %w", ManifestName, err)
	}
	return parseMiseTools(data)
}

// Canonical returns the manifest embedded in this binary — the source of
// truth the project file is generated from and compared against. It is
// part of the shipped payload, so it can never disagree with the code.
func Canonical() (Manifest, error) {
	data, err := CanonicalTOML()
	if err != nil {
		return Manifest{}, err
	}
	return parseMiseTools(data)
}

// CanonicalTOML answers with the embedded manifest bytes verbatim — the
// same payload the render pipeline copies into new projects, exposed for
// tests and tooling that need the exact shipped file.
func CanonicalTOML() ([]byte, error) {
	data, err := assets.FS.ReadFile("static/" + ManifestName)
	if err != nil {
		return nil, fmt.Errorf("embedded control-node manifest unreadable: %w", err)
	}
	return data, nil
}

// MustCanonical is the binary's own guarantee: the embedded manifest
// parses. Reaching the panic would mean a malformed asset shipped in a
// release, so the drift-guard tests make it unreachable in practice.
func MustCanonical() Manifest {
	m, err := Canonical()
	if err != nil {
		panic(err)
	}
	return m
}
