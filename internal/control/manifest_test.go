package control

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMiseTools(t *testing.T) {
	m, err := parseMiseTools([]byte(`
[tools]
node = "24"
"github:getsops/sops" = { version = "3.13.3", bin = "sops" }
"pipx:ansible-core" = "2.19.3"
`))
	require.NoError(t, err)
	require.Len(t, m.Tools, 3)

	// Canonical control-node keys lead the display order; foreign tools
	// sort after them alphabetically.
	assert.Equal(t, "github:getsops/sops", m.Tools[0].Key)
	assert.Equal(t, "pipx:ansible-core", m.Tools[1].Key)
	assert.Equal(t, "node", m.Tools[2].Key)

	sops, ok := m.Tool("github:getsops/sops")
	require.True(t, ok)
	assert.Equal(t, "3.13.3", sops.Pin)
	assert.Equal(t, "sops", sops.Exec, "the bin option overrides the key-tail default")
	assert.Equal(t, "sops", sops.Name())

	// The pipx key's tail names the package, not the binary: ansible-core
	// installs the `ansible` executables.
	ac, ok := m.Tool("pipx:ansible-core")
	require.True(t, ok)
	assert.Equal(t, "ansible", ac.Exec)

	// Plain string values default Exec to the key tail.
	node, ok := m.Tool("node")
	require.True(t, ok)
	assert.Equal(t, "24", node.Pin)
	assert.Equal(t, "node", node.Exec)
}

func TestParseMiseToolsRejectsGarbage(t *testing.T) {
	_, err := parseMiseTools([]byte("[tools]\nsops = 3.13\n"))
	assert.Error(t, err, "a number is not a version request")

	_, err = parseMiseTools([]byte("[tools]\nsops = { os = \"linux\" }\n"))
	assert.Error(t, err, "a request without a version is not realizable")

	_, err = parseMiseTools([]byte("tools = not-a-table\n"))
	assert.Error(t, err)
}

func TestCanonicalManifest(t *testing.T) {
	m := MustCanonical()
	var keys []string
	for _, tool := range m.Tools {
		keys = append(keys, tool.Key)
	}
	assert.Equal(t, displayOrder, keys, "the shipped manifest owns the canonical trio")

	sops, ok := m.Tool("github:getsops/sops")
	require.True(t, ok)
	assert.Equal(t, "sops", sops.Exec)

	// Pins must be plain releases, never "latest": reproducibility is the
	// point of generating this file.
	for _, tool := range m.Tools {
		assert.NotContains(t, []string{"latest", "last-known-good", "system"}, tool.Pin, tool.Key)
	}
}

// TestDevMiseCoversCanonicalPins guards the one duplication the design
// allows: mise.dev.toml (contributor toolchain) must carry the
// control-node trio EXACTLY as the shipped canonical manifest writes it —
// same versions, same exec forms (sops' `bin` option included), and the
// same full entry: every backend option (`postinstall` and whatever mise
// gains later) is part of the contract, because a match on the parsed
// projection alone still realizes different environments. Dev mode and
// `domus control install` then realize identical vault tooling.
func TestDevMiseCoversCanonicalPins(t *testing.T) {
	data, err := loadFile("../../mise.dev.toml")
	require.NoError(t, err, "the repository must carry mise.dev.toml (opt-in dev toolchain)")
	dev, err := parseMiseTools(data)
	require.NoError(t, err)

	canonData, err := CanonicalTOML()
	require.NoError(t, err)
	canonRaw, devRaw := rawTools(t, canonData), rawTools(t, data)

	for _, want := range MustCanonical().Tools {
		got, ok := dev.Tool(want.Key)
		require.True(t, ok, "mise.dev.toml is missing the canonical tool %s", want.Key)
		assert.Equal(t, want.Pin, got.Pin, "mise.dev.toml drifts from canonical for %s", want.Key)
		assert.Equal(t, want.Exec, got.Exec, "mise.dev.toml exec form drifts for %s", want.Key)
		assert.Equal(t, canonRaw[want.Key], devRaw[want.Key],
			"mise.dev.toml drifts from the canonical entry for %s (full option set)", want.Key)
	}
}

// rawTools returns the [tools] table with every entry kept in the form
// exactly as written (string pin or options table), so parity can be
// compared beyond the parsed ToolRequest projection.
func rawTools(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc struct {
		Tools map[string]any `toml:"tools"`
	}
	require.NoError(t, toml.Unmarshal(data, &doc))
	return doc.Tools
}

// TestDevMiseMatchesDevcontainerTools: the two supported contributor paths
// (devcontainer vs `MISE_ENV=dev mise install`) must answer with the same
// versions, tool for tool.
func TestDevMiseMatchesDevcontainerTools(t *testing.T) {
	data, err := loadFile("../../mise.dev.toml")
	require.NoError(t, err)
	dev, err := parseMiseTools(data)
	require.NoError(t, err)

	args := devcontainerArgs(t)
	for key, arg := range map[string]string{
		"mage":              "MAGE_VERSION",
		"svu":               "SVU_VERSION",
		"golangci-lint":     "GOLANGCI_LINT_VERSION",
		"shellcheck":        "SHELLCHECK_VERSION",
		"hadolint":          "HADOLINT_VERSION",
		"restic":            "RESTIC_VERSION",
		"goreleaser":        "GORELEASER_VERSION",
		"pipx:yamllint":     "YAMLLINT_VERSION",
		"pipx:ansible-lint": "ANSIBLE_LINT_VERSION",
	} {
		tool, ok := dev.Tool(key)
		require.True(t, ok, "mise.dev.toml is missing the dev tool %s", key)
		assert.Equal(t, tool.Pin, args[arg],
			".devcontainer ARG %s must match mise.dev.toml's %s pin", arg, key)
	}

	// The collection the ansible-core postinstall installs (canonical and
	// dev files are guarded equal above) must carry the same pin as the
	// devcontainer's galaxy step — one version across contributor paths.
	pin := regexp.MustCompile(`ansible\.posix:([0-9.]+)`).FindStringSubmatch(string(data))
	require.NotNil(t, pin, "mise.dev.toml must pin ansible.posix in the ansible-core postinstall")
	assert.Equal(t, pin[1], args["ANSIBLE_POSIX_VERSION"],
		"devcontainer ANSIBLE_POSIX_VERSION must match mise.dev.toml's ansible.posix pin")
}

// devcontainerArgs parses the Dockerfile's pinned ARGs.
func devcontainerArgs(t *testing.T) map[string]string {
	t.Helper()
	data, err := loadFile("../../.devcontainer/Dockerfile")
	require.NoError(t, err)
	args := map[string]string{}
	for _, l := range splitLines(string(data)) {
		if len(l) > 4 && l[:4] == "ARG " {
			kv := split1(l[4:], "=")
			args[kv[0]] = kv[1]
		}
	}
	return args
}

func TestCanonicalMatchesDevcontainerPins(t *testing.T) {
	// The devcontainer still installs the trio natively; its ARGs must
	// answer to the canonical shipped manifest. When it moves to mise this
	// test retires.
	lines := devcontainerArgs(t)
	m := MustCanonical()
	for key, want := range map[string]string{
		"github:getsops/sops":    "SOPS_VERSION",
		"github:FiloSottile/age": "AGE_VERSION",
		"pipx:ansible-core":      "ANSIBLE_CORE_VERSION",
	} {
		tool, ok := m.Tool(key)
		require.True(t, ok)
		assert.Equal(t, tool.Pin, lines[want],
			".devcontainer ARG %s must match the canonical pin", want)
	}
}

func TestToolName(t *testing.T) {
	assert.Equal(t, "sops", ToolRequest{Key: "github:getsops/sops"}.Name())
	assert.Equal(t, "ansible-core", ToolRequest{Key: "pipx:ansible-core"}.Name())
	assert.Equal(t, "node", ToolRequest{Key: "node"}.Name())
}

func loadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// split1 cuts once, padding the second field when absent.
func split1(s, sep string) []string {
	a, b, found := strings.Cut(s, sep)
	if !found {
		return []string{a, ""}
	}
	return []string{a, b}
}
