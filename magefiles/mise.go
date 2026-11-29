//go:build mage

package main

// Bridge between the mage targets and the mise.dev.toml toolchain.
//
// The magefiles PREDATE mise: every target shells out to sops, age-keygen,
// golangci-lint, shellcheck, yamllint, ansible-* expecting the ambient
// dev shell to already have them (devcontainer natives, brew, go install).
// That world must keep working untouched — this bridge exists purely for
// backwards compatibility with those call sites, not to make mise the dev
// toolchain owner.
//
// What it does, once per mage process, before any target runs: probes
// `mise bin-paths -C <repoRoot>` with MISE_ENV scoped to the probe alone
// (never exported — an exported MISE_ENV would leak into domus subprocesses
// and make projects nested under this repo, demo/ included, inherit the dev
// config through mise's parent walk) and prepends the answer to the process
// PATH via the same control.PrependPATH the domus CLI applies internally.
// Targets that call `sh.Run("sops")` then resolve the pinned copy WITHOUT
// requiring `mise activate`.
//
// Every failure mode is a silent no-op: no mise on PATH (devcontainer),
// untrusted config (contributor hasn't run `mise trust mise.dev.toml`),
// tools not installed (probe lists only installed ones). The ambient PATH —
// native or activated — always wins for anything mise cannot answer.

import (
	"context"
	"fmt"
	"os"

	"github.com/dazedword/domus/internal/control"
)

func init() {
	env := map[string]string{}
	if os.Getenv("MISE_ENV") == "" {
		env["MISE_ENV"] = "dev"
	}
	added := control.ToolchainPATH(context.Background(), repoRoot(), env)
	if len(added) > 0 && os.Getenv("MAGE_MISE_DEBUG") != "" {
		println("mise dev toolchain on PATH: " + fmt.Sprint(added))
	}
}
