//go:build mage

package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dazedword/domus/internal/project"
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

type Lint mg.Namespace

// All runs all linters (YAML, Shell, Dockerfile, Compose, Go, TypeScript, Deadcode).
// Usage: mage lint:all
func (Lint) All() {
	mg.Deps(
		Lint.YAML,
		Lint.Shell,
		Lint.Dockerfile,
		Lint.Compose,
		Lint.Go,
		Lint.TypeScript,
		Lint.Deadcode,
	)
}

// YAML lints YAML files in the shipped payload and sample manifest.
// Usage: mage lint:yaml
func (Lint) YAML() error {
	println(headerStyle.Render("▸ Linting YAML files..."))

	targets := []string{
		filepath.Join(repoRoot(), "project.sample.yaml"),
		filepath.Join(repoRoot(), "internal", "assets", "templates", "manifest.yaml"),
		filepath.Join(staticDeployDir(), "configs"),
	}
	for _, target := range targets {
		if err := sh.Run("yamllint", "-d", "relaxed", target); err != nil {
			return fmt.Errorf("yamllint failed on %s: %w", target, err)
		}
	}

	println(successStyle.Render("✓ YAML lint passed"))
	return nil
}

// Ansible lints the provision playbooks shipped in the embedded payload.
// Usage: mage lint:ansible
func (Lint) Ansible() error {
	println(headerStyle.Render("▸ Linting Ansible files..."))

	ansibleDir := filepath.Join(staticDeployDir(), "provision", "vps", "ansible")

	if err := sh.Run("ansible-lint", ansibleDir); err != nil {
		return fmt.Errorf("ansible-lint failed: %w", err)
	}

	println(successStyle.Render("✓ Ansible lint passed"))
	return nil
}

// Shell lints shell scripts with shellcheck — the tool-owned entrypoint and
// backup scripts in the embedded static payload.
// Usage: mage lint:shell
func (Lint) Shell() error {
	println(headerStyle.Render("▸ Linting shell scripts..."))

	var files []string
	root := staticDeployDir()
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".sh") {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to scan payload for shell scripts: %w", err)
	}

	if len(files) == 0 {
		println(infoStyle.Render("ℹ No shell scripts found"))
		return nil
	}

	if err := sh.Run("shellcheck", append([]string{"--severity=warning"}, files...)...); err != nil {
		return fmt.Errorf("shellcheck failed: %w", err)
	}

	println(successStyle.Render("✓ Shell lint passed"))
	return nil
}

func (Lint) Dockerfile() error {
	println(headerStyle.Render("▸ Linting Dockerfiles..."))

	var files []string
	root := staticDeployDir()
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "Dockerfile") {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to scan payload for Dockerfiles: %w", err)
	}

	if len(files) == 0 {
		println(infoStyle.Render("ℹ No Dockerfiles found"))
		return nil
	}

	if err := sh.Run("hadolint", files...); err != nil {
		return fmt.Errorf("hadolint failed: %w", err)
	}

	println(successStyle.Render("✓ Dockerfile lint passed"))
	return nil
}

// Compose validates docker-compose files for all environments. Compose files
// are generated, never shipped: the check renders the full deploy/ tree from
// project.sample.yaml into a scratch directory first — the same round-trip
// the Validate Compose CI job performs.
// Usage: mage lint:compose
func (Lint) Compose() error {
	println(headerStyle.Render("▸ Validating docker-compose files..."))

	tmp, err := os.MkdirTemp("", "domus-compose-lint-")
	if err != nil {
		return fmt.Errorf("failed to create scratch dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	work := filepath.Join(tmp, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	sample, err := os.ReadFile(filepath.Join(repoRoot(), "project.sample.yaml"))
	if err != nil {
		return fmt.Errorf("failed to read sample manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(work, project.MarkerRelPath), sample, 0o600); err != nil {
		return err
	}

	domus := filepath.Join(tmp, "domus")
	build := exec.Command("go", "build", "-o", domus, "./cmd/domus")
	build.Dir = repoRoot()
	build.Stderr = io.Discard
	if err := build.Run(); err != nil {
		return fmt.Errorf("failed to build domus for compose validation: %w", err)
	}
	if err := sh.Run(domus, "env", "generate", "--all", "--dir", work, "--plain"); err != nil {
		return fmt.Errorf("failed to render deploy tree from sample: %w", err)
	}

	envs := []string{"dev", "prod", "homelab"}
	composeFile := filepath.Join(work, project.DockerDirRel(), "docker-compose.yml")

	for _, env := range envs {
		print(infoStyle.Render("  Validating " + env + "... "))

		envFile := filepath.Join(work, project.EnvFileRel(env))
		envOverride := filepath.Join(work, project.ComposeFileRel(env))

		args := []string{
			"-f", composeFile,
			"-f", envOverride,
			"--env-file", envFile,
			"config", "--quiet",
		}

		cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("compose validation failed for %s: %w", env, err)
		}

		println(successStyle.Render("OK"))
	}

	println(successStyle.Render("✓ Compose validation passed"))
	return nil
}

// Go lints Go code with golangci-lint.
// Usage: mage lint:go
func (Lint) Go() error {
	println(headerStyle.Render("▸ Linting Go files..."))

	if err := sh.Run("golangci-lint", "run", "--build-tags", "mage", "./..."); err != nil {
		return fmt.Errorf("golangci-lint failed: %w", err)
	}

	println(successStyle.Render("✓ Go lint passed"))
	return nil
}

// Deadcode reports functions unreachable from the production binary that are
// not deliberate test seams. Catches what golangci-lint's `unused` skips by
// design (exported identifiers in internal packages).
// Usage: mage lint:deadcode
func (Lint) Deadcode() error {
	println(headerStyle.Render("▸ Checking production-dead functions..."))

	out, err := sh.Output("go", "run", "golang.org/x/tools/cmd/deadcode@v0.51.0", "./cmd/domus")
	if err != nil {
		return fmt.Errorf("deadcode failed: %w", err)
	}

	// Allowlist: seams exercised only by tests (backup option funcs, the CLI
	// test harness, the recorder double, mocks, the render contract-test
	// entry) plus public UI constructors kept for API symmetry. New seam or
	// new orphan? This list is where that decision gets made on purpose.
	allow := []string{
		"WithRunner", "WithEnvLoader", "WithLogger",
		"WithStreams", "ExecuteWithArgs",
		"Recorder.",
		"MockKeyGenerator", "MockSecretGenerator", "MockFileManager",
		"RenderEnv",
		"NewStyled", "DetectStyles",
		// The embedded-manifest guarantee: production reads it through
		// Canonical (whose failure is a report row); tests use the
		// panicking form to make asset drift a hard failure.
		"MustCanonical",
	}

	var unexpected []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		known := false
		for _, a := range allow {
			if strings.Contains(line, a) {
				known = true
				break
			}
		}
		if !known {
			unexpected = append(unexpected, line)
		}
	}
	if len(unexpected) > 0 {
		return fmt.Errorf("functions unreachable from the production binary (delete them or add an allowlist entry in magefiles/lint.go):\n%s",
			strings.Join(unexpected, "\n"))
	}

	println(successStyle.Render("✓ Deadcode check passed"))
	return nil
}

// TypeScript lints TypeScript code with ESLint and Prettier.
// Usage: mage lint:typeScript
func (Lint) TypeScript() error {
	println(headerStyle.Render("▸ Linting TypeScript files..."))

	paths := GetPaths("")
	e2eDir := filepath.Join(paths.ProjectRoot, "tests", "e2e")

	println(infoStyle.Render("  Installing dependencies..."))

	if err := sh.Run("npm", "install", "--prefix", e2eDir); err != nil {
		return fmt.Errorf("failed to install e2e dependencies: %w", err)
	}

	if err := sh.Run("npm", "run", "--prefix", e2eDir, "lint"); err != nil {
		return fmt.Errorf("e2e lint failed: %w", err)
	}

	println(successStyle.Render("✓ TypeScript lint passed"))
	return nil
}
