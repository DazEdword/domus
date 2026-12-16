package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var checkRows = []CheckRow{
	{Status: CheckDone, Label: "config", Detail: "user config present"},
	{Status: CheckMissing, Label: "keys dev", Detail: "missing: age key, creation rule", Hint: "domus deploy setup -e dev"},
	{Status: CheckBlocked, Label: "secrets dev", Detail: "waiting on keys dev"},
	{Status: CheckUnverified, Label: "deployment dev", Detail: "docker unreachable"},
}

// hasLineWithPrefix reports whether any output line starts with prefix.
func hasLineWithPrefix(got, prefix string) bool {
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func TestChecklistPlainWordsAndHints(t *testing.T) {
	var out bytes.Buffer
	NewPlain(&out, nil).Checklist(checkRows)

	got := out.String()
	assert.NotContains(t, got, "\x1b[", "plain mode stays ANSI-free")
	// Screen-reader friendly: status WORDS open each line, never glyphs.
	for _, word := range []string{"done", "missing", "blocked", "unverified"} {
		assert.True(t, hasLineWithPrefix(got, word), "expected a line starting with %q:\n%s", word, got)
	}
	assert.Contains(t, got, "keys dev")
	assert.Contains(t, got, "→ domus deploy setup -e dev")
	// Only the Missing row carries a hint.
	assert.Equal(t, 1, bytes.Count(out.Bytes(), []byte("→")))
}

func TestChecklistStyledMarkersAndAlignment(t *testing.T) {
	var out bytes.Buffer
	NewStyledWithStyles(&out, nil, StylesFor("light", false), ColorEnv{}).Checklist(checkRows)

	got := out.String()
	// (lipgloss auto-detects the writer: a buffer strips ANSI, which is
	// exactly why this test asserts markers and alignment, not escapes.)
	assert.Contains(t, got, "✓")
	assert.Contains(t, got, "✗")
	// The open row is the only one that gets a completing command, and it
	// hangs under its own ✗, indented.
	assert.Contains(t, got, "✗ keys dev")
	assert.Contains(t, got, "→ domus deploy setup -e dev")
	// Blocked is a dim dash and unverified a "?": neither claims a verdict
	// the checker does not have. The blocked row carries no command hint,
	// because running it would fail the upstream check anyway.
	assert.Contains(t, got, "- secrets dev")
	assert.Contains(t, got, "? deployment dev")
	assert.Contains(t, got, "docker unreachable")
	// Labels align at the widest one even though each marker carries ANSI
	// escapes: "config" is padded to the width of "deployment dev".
	assert.Contains(t, got, "config"+strings.Repeat(" ", 8))
}

func TestCheckStatusString(t *testing.T) {
	assert.Equal(t, "unverified", CheckUnverified.String())
	assert.Equal(t, "done", CheckDone.String())
	assert.Equal(t, "missing", CheckMissing.String())
	assert.Equal(t, "blocked", CheckBlocked.String())
}
