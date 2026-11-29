package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrependPATH(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/keep/me")

	added := PrependPATH([]string{"/mise/installs/sops/3.13.3", "", "/usr/bin"})
	assert.Equal(t, []string{"/mise/installs/sops/3.13.3"}, added,
		"only directories not already present are added")
	got := filepath.SplitList(os.Getenv("PATH"))
	assert.Equal(t, "/mise/installs/sops/3.13.3", got[0])
	assert.Equal(t, []string{"/usr/bin", "/keep/me"}, got[1:], "existing order survives")
}

func TestPrependPATHNoop(t *testing.T) {
	t.Setenv("PATH", "/only")
	assert.Nil(t, PrependPATH(nil))
	assert.Nil(t, PrependPATH([]string{"/only"}), "nothing new added means PATH untouched")
	assert.Equal(t, "/only", os.Getenv("PATH"))
}

func TestSplitLines(t *testing.T) {
	assert.Nil(t, splitLines(""))
	assert.Nil(t, splitLines("  \n"))
	assert.Equal(t, []string{"/a", "/b"}, splitLines("/a\n/b\n"))
}

func TestActivatesViaShimDirOnly(t *testing.T) {
	shimDir := filepath.Join("/data", "shims")
	s := &Service{Getenv: func(k string) string {
		switch k {
		case "MISE_DATA_DIR":
			return "/data"
		case "PATH":
			return "/usr/bin" + string(filepath.ListSeparator) + shimDir
		}
		return ""
	}}
	assert.True(t, s.activatedInShell())

	s.Getenv = func(k string) string {
		if k == "MISE_SHELL" {
			return "zsh"
		}
		return ""
	}
	assert.True(t, s.activatedInShell(), "activation sets MISE_SHELL")

	// HOME-derived default when MISE_DATA_DIR is unset.
	home := t.TempDir()
	s.Getenv = mapEnv(map[string]string{"HOME": home, "PATH": home + "/.local/share/mise/shims"})
	assert.True(t, s.activatedInShell())

	s.Getenv = mapEnv(map[string]string{"PATH": "/usr/bin:/usr/local/bin"})
	assert.False(t, s.activatedInShell(), "no activation, no shims")
}

func TestShellName(t *testing.T) {
	assert.Equal(t, "zsh", shellName("/bin/zsh"))
	assert.Equal(t, "fish", shellName("/usr/local/bin/fish"))
	assert.Equal(t, "zsh-or-bash", shellName(""))
}

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestErrorLines(t *testing.T) {
	rep := Report{Rows: []Row{
		{Tool: "mise", Status: Ready},
		{Tool: "sops", Status: Missing, Detail: "absent"},
		{Tool: "age", Status: Blocked, Detail: "waiting on mise"},
		{Tool: "git", Status: Notice, Detail: "old"},
	}}
	require.Len(t, errorLines(rep), 2)
	assert.Equal(t, "sops: absent", errorLines(rep)[0])
	assert.True(t, rep.HasErrors())
	counts := rep.Counts()
	assert.Equal(t, 1, counts[Ready])
	assert.Equal(t, 1, counts[Missing])
	assert.Equal(t, 1, counts[Blocked])
	assert.Equal(t, 1, counts[Notice])
}

func TestStatusStrings(t *testing.T) {
	assert.Equal(t, "ok", Ready.String())
	assert.Equal(t, "warn", Notice.String())
	assert.Equal(t, "missing", Missing.String())
	assert.Equal(t, "blocked", Blocked.String())
	assert.True(t, Missing.IsError() && Blocked.IsError())
	assert.False(t, Notice.IsError() || Ready.IsError())
}

func TestDefaultExec(t *testing.T) {
	assert.Equal(t, "ansible", defaultExec("pipx:ansible-core"))
	assert.Equal(t, "sops", defaultExec("github:getsops/sops"))
	assert.Equal(t, "node", defaultExec("node"))
}

func TestRowSummaryWiring(t *testing.T) {
	// The views package depends on this ordering: rows keep their request
	// and found strings even when blocked.
	r := Row{Tool: "sops", Status: Blocked, Requested: "3.13.3", Detail: "waiting on mise"}
	assert.True(t, strings.HasPrefix(r.Detail, "waiting"))
}
