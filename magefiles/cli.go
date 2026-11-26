//go:build mage

package main

import (
	"fmt"
	"path/filepath"

	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

type CLI mg.Namespace

// Build compiles the domus CLI binary to ./domus in the project root.
// Usage: mage cli:build
func (CLI) Build() error {
	paths := GetPaths("")
	out := filepath.Join(paths.ProjectRoot, "domus")

	println(headerStyle.Render("▸ Building domus CLI..."))
	if err := sh.Run("go", "build", "-o", out, "./cmd/domus"); err != nil {
		return fmt.Errorf("cli build failed: %w", err)
	}

	println(successStyle.Render("✓ Built " + out))
	return nil
}

// Dist creates a goreleaser snapshot release in ./dist for testing.
// Requires the goreleaser binary on PATH.
// Usage: mage cli:dist
func (CLI) Dist() error {
	println(headerStyle.Render("▸ Building goreleaser snapshot..."))
	// Snapshots carry no tag and no OIDC identity, so keyless cosign won't work (hence skipping signing)
	if err := sh.RunV("goreleaser", "release", "--snapshot", "--clean", "--skip=sign"); err != nil {
		return fmt.Errorf("goreleaser snapshot failed: %w", err)
	}

	println(successStyle.Render("✓ Snapshot artifacts written to ./dist"))
	return nil
}
