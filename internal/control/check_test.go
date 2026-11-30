package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeExec scripts subprocess answers: outputs keyed by the full command
// line, recorded argv, and an io.Writer for stream output assertions.
type fakeExec struct {
	outputs map[string]string // "mise ls --installed --json -C /root" → stdout
	errors  map[string]error
	calls   [][]string
	streams [][]string
	// streamHook fires after a recorded stream call, letting tests advance
	// the scripted world (the mise store filling up, rsync appearing).
	streamHook func(name string, args ...string)
}

func (f *fakeExec) RunWithOutput(_ context.Context, name string, args ...string) (string, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, append([]string{name}, args...))
	if err, ok := f.errors[key]; ok {
		return f.outputs[key], err
	}
	if out, ok := f.outputs[key]; ok {
		return out, nil
	}
	// Prefix match on the executable lets tables script "git --version".
	if out, ok := f.outputs[name]; ok {
		return out, nil
	}
	return "", fmt.Errorf("unexpected call: %s", key)
}

func (f *fakeExec) RunStream(_ context.Context, _ command.StreamOptions, name string, args ...string) error {
	key := strings.Join(append([]string{name}, args...), " ")
	f.streams = append(f.streams, append([]string{name}, args...))
	if f.streamHook != nil {
		f.streamHook(name, args...)
	}
	return f.errors[key]
}

func (f *fakeExec) calledWith(prefix ...string) bool {
	for _, c := range f.calls {
		if len(c) >= len(prefix) && strings.Join(c[:len(prefix)], " ") == strings.Join(prefix, " ") {
			return true
		}
	}
	for _, c := range f.streams {
		if len(c) >= len(prefix) && strings.Join(c[:len(prefix)], " ") == strings.Join(prefix, " ") {
			return true
		}
	}
	return false
}

// testService assembles a Service whose whole host view is scripted:
// PATH contents (tools → path or absent), env vars, file reads, and the
// fake executor.
type host struct {
	path map[string]string // lookpath name → found path; absent means not found
	env  map[string]string
	file map[string][]byte // path → content
}

func testService(root string, h host, ex *fakeExec) *Service {
	if h.path == nil {
		h.path = map[string]string{}
	}
	if h.env == nil {
		h.env = map[string]string{}
	}
	if h.file == nil {
		h.file = map[string][]byte{}
	}
	return &Service{
		Root: root,
		Exec: ex,
		LookPath: func(name string) (string, error) {
			if p, ok := h.path[name]; ok {
				return p, nil
			}
			return "", fmt.Errorf("%s: not found", name)
		},
		Getenv: func(k string) string { return h.env[k] },
		GOOS:   "linux",
		ReadFile: func(p string) ([]byte, error) {
			if c, ok := h.file[p]; ok {
				return c, nil
			}
			return nil, fmt.Errorf("open %s: %w", p, os.ErrNotExist)
		},
	}
}

// projectManifest is a mise.toml with the canonical pins, the shape
// generation writes.
func projectManifest() []byte {
	m, err := Canonical()
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	b.WriteString("[tools]\n")
	for _, t := range m.Tools {
		if t.Key == "github:getsops/sops" {
			fmt.Fprintf(&b, "%q = { version = %q, bin = \"sops\" }\n", t.Key, t.Pin)
			continue
		}
		fmt.Fprintf(&b, "%q = %q\n", t.Key, t.Pin)
	}
	return []byte(b.String())
}

// installedJSON renders the `mise ls --installed --json` shape: one
// installed record per "key|version|requested" triple.
func installedJSON(entries ...string) string {
	byKey := map[string][]string{}
	for _, e := range entries {
		f := strings.Split(e, "|")
		byKey[f[0]] = append(byKey[f[0]], fmt.Sprintf(
			`{"version":%q,"requested_version":%q,"install_path":"/data","installed":true,"source":{"type":"mise.toml","path":"/p/mise.toml"}}`,
			f[1], f[2]))
	}
	var parts []string
	for key, records := range byKey {
		parts = append(parts, fmt.Sprintf("%q:[%s]", key, strings.Join(records, ",")))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func TestCheckAllReady(t *testing.T) {
	ctx := context.Background()
	root := "/project"
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":  "2026.11.14 linux-x64 (2026-11-24)",
		"git --version":   "git version 2.45.2",
		"rsync --version": "rsync  version 3.2.7  protocol version 32",
		"mise ls --installed --json -C " + root: installedJSON(
			"github:getsops/sops|3.13.3|3.13.3|/project/mise.toml",
			"github:FiloSottile/age|1.3.2|1.3.2|/project/mise.toml",
			"pipx:ansible-core|2.19.3|2.19.3|/project/mise.toml",
		),
	}}
	s := testService(root, host{
		path: map[string]string{
			"mise": "/usr/local/bin/mise", "git": "/usr/bin/git",
			"rsync": "/usr/bin/rsync", "apt-get": "/usr/bin/apt-get",
		},
		env:  map[string]string{"MISE_SHELL": "zsh"},
		file: map[string][]byte{"/project/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	require.False(t, rep.HasErrors(), "report: %+v", rep.Rows)
	for _, r := range rep.Rows {
		assert.Equal(t, Ready, r.Status, "row %s: %+v", r.Tool, r)
	}
	row := rowFor(t, rep, "sops")
	assert.Equal(t, "mise", row.Source)
	assert.Equal(t, "3.13.3", row.Found)
}

func TestCheckMiseAbsentToolsUnmetAreErrors(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"git --version":   "git version 2.43.0",
		"rsync --version": "rsync  version 3.2.7",
	}}
	s := testService("/p", host{
		path: map[string]string{"git": "/usr/bin/git", "rsync": "/usr/bin/rsync"},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	require.True(t, rep.HasErrors())
	miseRow := rowFor(t, rep, "mise")
	assert.Equal(t, Missing, miseRow.Status, "mise is needed — the pinned tools are unmet")
	assert.Contains(t, miseRow.Hint, "mise.jdx.dev")
	// No mise world: the PATH answers alone, and absent is the honest
	// error verdict (Blocked was the old cascade; native fallback replaces it).
	assert.Equal(t, Missing, rowFor(t, rep, "sops").Status)
	assert.Equal(t, Missing, rowFor(t, rep, "ansible-core").Status)
	// System tools still answer on their own rows.
	assert.Equal(t, Ready, rowFor(t, rep, "git").Status)
}

func TestCheckMiseAbsentButNativeCovers(t *testing.T) {
	// The devcontainer reality: no mise, native sops/age/ansible present.
	// Every tool row is a Notice (unpinned), mise is a Notice, and NOTHING
	// fails — the machine is prepared, just not version-managed.
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"sops --version":    "sops 3.13.0",
		"age --version":     "v1.3.2",
		"ansible --version": "ansible [core 2.19.3]",
		"git --version":     "git version 2.45.0",
		"rsync --version":   "rsync  version 3.3.0",
	}}
	s := testService("/p", host{
		path: map[string]string{
			"sops": "/usr/local/bin/sops", "age": "/usr/local/bin/age",
			"ansible": "/usr/local/bin/ansible", "git": "/usr/bin/git", "rsync": "/usr/bin/rsync",
		},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	require.False(t, rep.HasErrors(), "native coverage must not fail the check: %+v", rep.Rows)
	assert.Equal(t, Notice, rowFor(t, rep, "mise").Status)
	for _, tool := range []string{"sops", "age", "ansible-core"} {
		row := rowFor(t, rep, tool)
		assert.Equal(t, Notice, row.Status)
		assert.Equal(t, "native", row.Source)
	}
}

func TestCheckNoManifestPointsAtGeneration(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14 linux-x64",
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
		"mise ls --installed --json -C /p": "{}",
	}}
	s := testService("/p", host{path: map[string]string{"mise": "/b/mise", "git": "/b/git", "rsync": "/b/rsync"}}, ex)

	rep := s.Check(ctx)
	manifestRow := rowFor(t, rep, ManifestName)
	assert.Equal(t, Missing, manifestRow.Status)
	assert.Equal(t, "domus env generate", manifestRow.Hint)
	assert.True(t, rep.HasErrors())
}

func TestCheckNativeCopyIsNoticeNotPass(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version": "2026.11.14",
		"mise ls --installed --json -C /p": installedJSON(
			"github:getsops/sops|3.13.3|3.13.3",
			"pipx:ansible-core|2.19.3|2.19.3",
		),
		"age --version":   "v1.2.0",
		"git --version":   "git version 2.45.0",
		"rsync --version": "rsync  version 3.3.0",
	}}
	s := testService("/p", host{
		path: map[string]string{"mise": "/b/mise", "age": "/brew/bin/age", "git": "/b/git", "rsync": "/b/rsync"},
		env:  map[string]string{"MISE_SHELL": "zsh"},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	assert.Equal(t, Ready, rowFor(t, rep, "sops").Status, "mise-installed copy answers first")
	age := rowFor(t, rep, "age")
	assert.Equal(t, Notice, age.Status, "native copy ≠ the pinned toolchain")
	assert.Equal(t, "native", age.Source)
	assert.Contains(t, age.Detail, "not mise-managed")
	assert.False(t, rep.HasErrors(), "shadows are warnings, not errors")
}

func TestCheckMiseDrift(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version": "2026.11.14",
		"mise ls --installed --json -C /p": installedJSON(
			"github:getsops/sops|3.11.0|3.11.0|/p/mise.toml",
			"github:FiloSottile/age|1.3.2|1.3.2|/p/mise.toml",
			"pipx:ansible-core|2.19.3|2.19.3|/p/mise.toml",
		),
		"git --version":   "git version 2.45.0",
		"rsync --version": "rsync  version 3.3.0",
	}}
	s := testService("/p", host{
		path: map[string]string{"mise": "/b/mise", "git": "/b/git", "rsync": "/b/rsync"},
		env:  map[string]string{"MISE_SHELL": "zsh"},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	sops := rowFor(t, rep, "sops")
	assert.Equal(t, Notice, sops.Status)
	assert.Equal(t, "mise", sops.Source)
	assert.Equal(t, "domus control install", sops.Hint)
	assert.False(t, rep.HasErrors())
}

func TestCheckSystemFloors(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`,
		"git --version":                    "git version 2.20.1", // below the floor
	}}
	s := testService("/p", host{
		path: map[string]string{"mise": "/b/mise", "git": "/usr/bin/git", "apt-get": "/usr/bin/apt-get"},
		env:  map[string]string{"MISE_SHELL": "bash", "USER": "ops"},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	git := rowFor(t, rep, "git")
	assert.Equal(t, Notice, git.Status, "old but present: warning")
	assert.Contains(t, git.Hint, "sudo apt-get install -y git")
	rsync := rowFor(t, rep, "rsync")
	assert.Equal(t, Missing, rsync.Status, "absent everywhere: error")
	assert.Contains(t, rsync.Hint, "sudo apt-get install -y rsync")
	assert.True(t, rep.HasErrors())
}

func TestCheckShellIntegrationNotice(t *testing.T) {
	ctx := context.Background()
	ex := &fakeExec{outputs: map[string]string{
		"mise --version":                   "2026.11.14",
		"mise ls --installed --json -C /p": `{}`,
		"git --version":                    "git version 2.45.0",
		"rsync --version":                  "rsync  version 3.3.0",
	}}
	s := testService("/p", host{
		path: map[string]string{"mise": "/b/mise", "git": "/b/git", "rsync": "/b/rsync"},
		env:  map[string]string{"SHELL": "/bin/zsh", "HOME": "/home/ops", "PATH": "/usr/bin"},
		file: map[string][]byte{"/p/mise.toml": projectManifest()},
	}, ex)

	rep := s.Check(ctx)
	row := rowFor(t, rep, ManifestName)
	assert.Equal(t, Notice, row.Status)
	assert.Contains(t, row.Detail, "not activated")
	assert.Contains(t, row.Hint, `mise activate zsh`)
}

func TestCheckStaleManifestNoticesUpgrade(t *testing.T) {
	ctx := context.Background()
	stale := []byte("[tools]\n\"github:getsops/sops\" = { version = \"3.9.1\", bin = \"sops\" }\n\"github:FiloSottile/age\" = \"1.2.0\"\n\"pipx:ansible-core\" = \"2.19.3\"\n")
	ex := &fakeExec{outputs: map[string]string{
		"mise --version": "2026.11.14",
		"mise ls --installed --json -C /p": installedJSON(
			"github:getsops/sops|3.9.1|3.9.1|/p/mise.toml",
			"github:FiloSottile/age|1.2.0|1.2.0|/p/mise.toml",
			"pipx:ansible-core|2.19.3|2.19.3|/p/mise.toml",
		),
		"git --version":   "git version 2.45.0",
		"rsync --version": "rsync  version 3.3.0",
	}}
	s := testService("/p", host{
		path: map[string]string{"mise": "/b/mise", "git": "/b/git", "rsync": "/b/rsync"},
		env:  map[string]string{"MISE_SHELL": "zsh"},
		file: map[string][]byte{"/p/mise.toml": stale},
	}, ex)

	rep := s.Check(ctx)
	// Stale-but-installed: every tool matches ITS manifest, so only the
	// drift notice remains.
	for _, name := range []string{"sops", "age", "ansible-core"} {
		assert.Equal(t, Ready, rowFor(t, rep, name).Status)
	}
	drift := rowFor(t, rep, "manifest")
	assert.Equal(t, Notice, drift.Status)
	assert.Contains(t, drift.Detail, "3.9.1")
	assert.Contains(t, drift.Hint, "domus upgrade")
	assert.False(t, rep.HasErrors())
}

func rowFor(t *testing.T, rep Report, tool string) Row {
	t.Helper()
	for _, r := range rep.Rows {
		if r.Tool == tool {
			return r
		}
	}
	t.Fatalf("no row for %q in %+v", tool, rep.Rows)
	return Row{}
}

// A failed `mise ls` rides the mise row as one honest sentence — never a
// duplicate row, never a bare stderr wall. The untrusted case names the
// completing command; anything else flattens through brief().
func TestCheckStoreProblem(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		lsErr      error
		wantDetail string
	}{
		{
			"fresh project untrusted",
			errors.New("command failed: exit status 1: mise /p/mise.toml is not trusted — run `mise trust`"),
			"is not trusted by mise",
		},
		{
			"store otherwise broken",
			errors.New("command failed: exit status 1: mise daemon\nunreachable"),
			"install state unreadable: command failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ex := &fakeExec{
				outputs: map[string]string{
					"mise --version":    "2026.11.14",
					"sops --version":    "sops 3.13.0",
					"age --version":     "v1.3.2",
					"ansible --version": "ansible [core 2.19.3]",
					"git --version":     "git version 2.45.0",
					"rsync --version":   "rsync  version 3.3.0",
				},
				errors: map[string]error{
					"mise ls --installed --json -C /p": tc.lsErr,
				},
			}
			s := testService("/p", host{
				path: map[string]string{
					"mise": "/b/mise", "sops": "/b/sops", "age": "/b/age",
					"ansible": "/b/ansible", "git": "/b/git", "rsync": "/b/rsync",
				},
				env:  map[string]string{"MISE_SHELL": "zsh"},
				file: map[string][]byte{"/p/mise.toml": projectManifest()},
			}, ex)

			rep := s.Check(ctx)
			mise := rowFor(t, rep, "mise")
			assert.Equal(t, Notice, mise.Status)
			assert.Contains(t, mise.Detail, tc.wantDetail)
			assert.Equal(t, "domus control install", mise.Hint)
			assert.False(t, rep.HasErrors(), "native coverage still answers: %+v", rep.Rows)
			for _, r := range rep.Rows {
				if r.Tool != "mise" {
					assert.NotContains(t, r.Detail, tc.wantDetail,
						"the store problem belongs to the mise row alone")
				}
			}
		})
	}
}
