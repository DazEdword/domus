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

// All runs all linters.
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

// YAML lints shipped YAML files.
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

// Ansible lints the embedded provision playbooks.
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

// Shell lints the rendered deploy tree with shellcheck.
// Usage: mage lint:shell
func (Lint) Shell() error {
	println(headerStyle.Render("▸ Linting shell scripts..."))

	work, cleanup, err := renderSampleTree()
	if err != nil {
		return fmt.Errorf("failed to render sample deploy tree: %w", err)
	}
	defer cleanup()

	var files []string
	root := filepath.Join(work, "deploy")
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".sh") {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to scan rendered tree for shell scripts: %w", err)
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

// renderSampleTree renders project.sample.yaml in a scratch directory.
func renderSampleTree() (string, func(), error) {
	tmp, err := os.MkdirTemp("", "domus-render-")
	if err != nil {
		return "", nil, fmt.Errorf("failed to create scratch dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }

	work := filepath.Join(tmp, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		cleanup()
		return "", nil, err
	}
	sample, err := os.ReadFile(filepath.Join(repoRoot(), "project.sample.yaml"))
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to read sample manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(work, project.MarkerRelPath), sample, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}

	domus := filepath.Join(tmp, "domus")
	build := exec.Command("go", "build", "-o", domus, "./cmd/domus")
	build.Dir = repoRoot()
	build.Stderr = io.Discard
	if err := build.Run(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to build domus: %w", err)
	}
	if err := sh.Run(domus, "env", "generate", "--all", "--dir", work, "--plain"); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to render sample deploy tree: %w", err)
	}
	return work, cleanup, nil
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

// Compose validates generated compose files for all environments.
// Usage: mage lint:compose
func (Lint) Compose() error {
	println(headerStyle.Render("▸ Validating docker-compose files..."))

	work, cleanup, err := renderSampleTree()
	if err != nil {
		return fmt.Errorf("failed to render deploy tree from sample: %w", err)
	}
	defer cleanup()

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

// Go lints Go code.
// Usage: mage lint:go
func (Lint) Go() error {
	println(headerStyle.Render("▸ Linting Go files..."))

	if err := sh.Run("golangci-lint", "run", "--build-tags", "mage", "./..."); err != nil {
		return fmt.Errorf("golangci-lint failed: %w", err)
	}

	println(successStyle.Render("✓ Go lint passed"))
	return nil
}

// Deadcode reports unreachable production functions.
// Usage: mage lint:deadcode
func (Lint) Deadcode() error {
	println(headerStyle.Render("▸ Checking production-dead functions..."))

	out, err := sh.Output("go", "run", "golang.org/x/tools/cmd/deadcode@v0.51.0", "./cmd/domus")
	if err != nil {
		return fmt.Errorf("deadcode failed: %w", err)
	}

	// Allowlist deliberate test seams and public constructors.
	allow := []string{
		"WithRunner", "WithEnvLoader", "WithLogger",
		"WithStreams", "ExecuteWithArgs",
		"Recorder.",
		"MockKeyGenerator", "MockSecretGenerator", "MockFileManager",
		"RenderEnv",
		"NewStyled", "DetectStyles",
		// Tests use the panicking asset form to catch drift.
		"MustCanonical",
		// Tests assert the catalog against mandatory ids.
		"MandatoryServices",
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

// TypeScript lints end-to-end TypeScript code.
// Usage: mage lint:typeScript
func (Lint) TypeScript() error {
	println(headerStyle.Render("▸ Linting TypeScript files..."))

	paths := GetPaths("")
	e2eDir := filepath.Join(paths.ProjectRoot, "tests", "e2e")

	println(infoStyle.Render("  Installing dependencies..."))

	if err := sh.Run("npm", "ci", "--prefix", e2eDir); err != nil {
		return fmt.Errorf("failed to install e2e dependencies: %w", err)
	}

	if err := sh.Run("npm", "run", "--prefix", e2eDir, "typecheck"); err != nil {
		return fmt.Errorf("e2e typecheck failed: %w", err)
	}

	if err := sh.Run("npm", "run", "--prefix", e2eDir, "lint"); err != nil {
		return fmt.Errorf("e2e lint failed: %w", err)
	}

	println(successStyle.Render("✓ TypeScript lint passed"))
	return nil
}
