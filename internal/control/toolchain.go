package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/dazedword/domus/internal/command"
)

// ApplyToolchainPATH prepends the project's mise toolchain directories to
// this process's PATH and returns the directories added (nil when nothing
// applied). Every domus subprocess — sops, age-keygen, ansible-playbook,
// rsync invocations included — then resolves THE project's pinned copy,
// the same binary `Check` judged. This is the mechanical half of the
// no-split-brain rule: the CLI never runs one copy while reporting on
// another, and shells without `mise activate` still work.
//
// Best-effort by contract: no mise, no bin-paths, no error — the caller
// keeps the ambient PATH and Check/Install surface the real verdict.
func ApplyToolchainPATH(ctx context.Context, root string) []string {
	return ToolchainPATH(ctx, root, nil)
}

// ToolchainPATH queries `mise bin-paths -C <root>` (with any extra env, so
// callers can scope a config environment to the probe alone — the magefiles
// bridge passes MISE_ENV=dev without leaking it to child processes) and
// prepends the answer to the process PATH. Best-effort: no mise, refused
// config, no output — nothing changes, and `domus control check` reports
// the real verdict.
func ToolchainPATH(ctx context.Context, root string, env map[string]string) []string {
	out, err := (&command.Manager{Dir: root}).RunWithEnvAndOutput(ctx, env, "mise", "bin-paths", "-C", root)
	if err != nil {
		return nil
	}
	return PrependPATH(splitLines(out))
}

// PrependPATH puts the given directories ahead of the process PATH
// (deduping entries already present) and returns what was added, or nil
// when nothing changed. Exported so the magefiles bridge
// (magefiles/mise.go) prepends the exact same overlay the CLI applies —
// one PATH model for every domus-spawned tool.
func PrependPATH(dirs []string) []string {
	current := filepath.SplitList(os.Getenv("PATH"))
	var added []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		if !contains(current, d) {
			added = append(added, d)
		}
	}
	if len(added) == 0 {
		return nil
	}
	if err := os.Setenv("PATH", strings.Join(append(added, current...), string(filepath.ListSeparator))); err != nil {
		return nil // best-effort: the ambient PATH stays, Check reports the truth
	}
	return added
}

func splitLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
