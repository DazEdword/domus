//go:build mage

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/dazedword/domus/internal/ui/views"
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

type Test mg.Namespace

// Unit runs all unit tests.
// Usage: mage test:unit
func (Test) Unit() error {
	println(headerStyle.Render("▸ Running unit tests..."))

	pkgs := testPackages()
	args := append([]string{"test", "-v"}, pkgs...)
	if err := sh.RunV("go", args...); err != nil {
		return fmt.Errorf("unit tests failed: %w", err)
	}

	println(successStyle.Render("✓ Unit tests passed"))
	return nil
}

// Coverage runs unit tests with coverage reporting.
// Usage: mage test:coverage
func (Test) Coverage() error {
	println(headerStyle.Render("▸ Running unit tests with coverage..."))

	pkgs := testPackages()
	args := append([]string{"test", "-v", "-coverprofile=coverage.out", "-covermode=atomic"}, pkgs...)
	if err := sh.RunV("go", args...); err != nil {
		return fmt.Errorf("unit tests failed: %w", err)
	}

	println(headerStyle.Render("▸ Coverage report:"))
	if err := sh.RunV("go", "tool", "cover", "-func=coverage.out"); err != nil {
		return fmt.Errorf("coverage report failed: %w", err)
	}

	println(successStyle.Render("✓ Coverage report generated"))
	return nil
}

// fuzzPackages are the floor packages that swallow untrusted bytes.
var fuzzPackages = []string{
	"./internal/validate",
	"./internal/config",
	"./internal/env",
	"./internal/control",
	"./internal/backup",
}

func (Test) Fuzz() error {
	println(headerStyle.Render("▸ Running fuzz targets..."))

	session := os.Getenv("DOMUS_FUZZ_TIME")
	if session == "" {
		session = "15s"
	}

	for _, pkg := range fuzzPackages {
		out, err := sh.Output("go", "test", "-list", "Fuzz.*", pkg)
		if err != nil {
			return fmt.Errorf("failed to list fuzz targets in %s: %w", pkg, err)
		}
		for _, line := range strings.Split(out, "\n") {
			name := strings.TrimSpace(line)
			// -list also prints PASS/ok lines; targets are bare names.
			if !strings.HasPrefix(name, "Fuzz") || strings.ContainsAny(name, " \t") {
				continue
			}
			println(infoStyle.Render("  Fuzzing " + name + " for " + session + "..."))
			if err := sh.RunV("go", "test", "-run=^$", "-fuzz=^"+name+"$", "-fuzztime="+session, pkg); err != nil {
				return fmt.Errorf("fuzzing %s in %s failed (check testdata/fuzz/%s): %w", name, pkg, name, err)
			}
		}
	}

	println(successStyle.Render("✓ Fuzz targets clean"))
	return nil
}

// Integration runs the sops/age-backed integration and CLI end-to-end tests.
// These drive the real toolchain against throwaway temp sandboxes (never the
// repository's own keys or secrets) and skip when sops/age/openssl are absent.
// Usage: mage test:integration
func (Test) Integration() error {
	println(headerStyle.Render("▸ Running integration tests..."))

	if err := sh.RunV("go", "test", "-tags=integration", "./tests/integration/..."); err != nil {
		return fmt.Errorf("integration tests failed: %w", err)
	}

	println(successStyle.Render("✓ Integration tests passed"))
	return nil
}

func testPackages() []string {
	out, err := exec.Command("go", "list", "./...").Output()
	if err != nil {
		return []string{"./..."}
	}
	var pkgs []string
	for _, p := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if !strings.HasSuffix(p, "/tests") && !strings.Contains(p, "/tests/") {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs
}

// Generate generates mock files using mockgen.
// Usage: mage test:generate
func (Test) Generate() error {
	println(headerStyle.Render("▸ Generating mocks..."))

	if err := sh.RunV("go", "generate", "./..."); err != nil {
		return fmt.Errorf("mock generation failed: %w", err)
	}

	println(successStyle.Render("✓ Mocks generated successfully"))
	return nil
}

// ProvisionVPS tests VPS provisioning in a Docker container.
// Usage: mage test:provisionvps
func (Test) ProvisionVPS() error {
	ansibleDir := filepath.Join(staticDeployDir(), "provision", "vps", "ansible")
	inventory := filepath.Join(ansibleDir, "test-inventory.ini")
	playbook := filepath.Join(ansibleDir, "roles", "vps", "playbook.yml")

	println(headerStyle.Render("▸ Building test container..."))
	if err := sh.Run("docker", "build", "-t", "ubuntu-ssh-test", filepath.Join(staticDeployDir(), "provision", "vps")); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Starting test container..."))
	if err := sh.Run("docker", "run", "-d", "--name", "ubuntu-ssh-test", "--rm", "-p", "2222:22", "-p", "7777:77", "--user", "root", "ubuntu-ssh-test:latest"); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Waiting for SSH to be ready..."))
	if err := sh.Run("bash", "-c", "until ssh-keyscan -p 2222 localhost >/dev/null 2>&1; do sleep 1; done"); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Running playbook..."))
	if err := sh.RunV("ansible-playbook", "-i", inventory, playbook, "--extra-vars", "ansible_ssh_pass=testpassword123"); err != nil {
		sh.RunV("docker", "stop", "ubuntu-ssh-test") //nolint:errcheck
		return err
	}

	println(headerStyle.Render("▸ Stopping test container..."))
	return sh.Run("docker", "stop", "ubuntu-ssh-test")
}

// E2E runs Playwright integration tests.
// Checks if dev env is running, deploys if not.
// Usage: mage test:e2e
func (Test) E2E() error {
	if err := ensureDevEnvUp(); err != nil {
		return err
	}

	paths := GetPaths("")
	e2eDir := filepath.Join(paths.ProjectRoot, "tests", "e2e")
	pwBin := filepath.Join(e2eDir, "node_modules", ".bin", "playwright")

	println(headerStyle.Render("▸ Installing Playwright dependencies..."))
	if err := sh.RunV("npm", "install", "--prefix", e2eDir); err != nil {
		return fmt.Errorf("failed to install e2e dependencies: %w", err)
	}

	println(headerStyle.Render("▸ Installing Playwright browsers..."))
	if err := sh.RunV(pwBin, "install", "chromium"); err != nil {
		return fmt.Errorf("failed to install playwright browsers: %w", err)
	}

	println(headerStyle.Render("▸ Running Playwright integration tests..."))
	if err := sh.RunV(pwBin, "test", "--config", filepath.Join(e2eDir, "playwright.config.ts")); err != nil {
		return fmt.Errorf("e2e tests failed: %w", err)
	}

	println(successStyle.Render("✓ E2E tests passed"))
	return nil
}

// E2EHeaded runs Playwright integration tests with visible browser.
// Checks if dev env is running, deploys if not.
// Usage: mage test:e2eheaded
func (Test) E2EHeaded() error {
	if err := ensureDevEnvUp(); err != nil {
		return err
	}

	paths := GetPaths("")
	e2eDir := filepath.Join(paths.ProjectRoot, "tests", "e2e")
	pwBin := filepath.Join(e2eDir, "node_modules", ".bin", "playwright")

	println(headerStyle.Render("▸ Installing Playwright dependencies..."))
	if err := sh.RunV("npm", "install", "--prefix", e2eDir); err != nil {
		return fmt.Errorf("failed to install e2e dependencies: %w", err)
	}

	println(headerStyle.Render("▸ Running Playwright tests (headed mode)..."))
	if err := sh.RunV(pwBin, "test", "--headed", "--config", filepath.Join(e2eDir, "playwright.config.ts")); err != nil {
		return fmt.Errorf("e2e tests failed: %w", err)
	}

	println(successStyle.Render("✓ E2E tests passed"))
	return nil
}

func ensureDevEnvUp() error {
	paths, err := devInstancePaths()
	if err != nil {
		return err
	}

	ctx := context.Background()
	cmdManager := &command.Manager{Dir: paths.ProjectRoot}
	envLoader := env.NewLoader(cmdManager, paths.ProjectRoot)
	envCfg, err := envLoader.Load(ctx, env.EnvName("dev"))
	if err != nil {
		return fmt.Errorf("failed to load dev env config: %w", err)
	}

	cm, err := compose.NewManager(paths.ProjectRoot)
	if err != nil {
		return fmt.Errorf("failed to create compose manager: %w", err)
	}

	running, err := cm.IsRunning(ctx, "dev", envCfg.ToEnvVars())
	if err != nil {
		println(warnStyle.Render("⚠ Could not check dev environment status, deploying..."))
		return deployDev(paths)
	}

	if running {
		println(successStyle.Render("✓ Dev environment is already running"))
		return nil
	}

	println(warnStyle.Render("⚠ Dev environment not running, deploying..."))
	return deployDev(paths)
}

// devInstancePaths locates the scratch dev instance under ./demo — the
// workspace mage demo:bootstrap seeds, and the same one the CI e2e job
// boots. Post-split the tooling repo carries no project.yaml, so the
// local e2e flow targets a scaffolded instance.
func devInstancePaths() (Paths, error) {
	inst := demoDir()
	if _, err := os.Stat(filepath.Join(inst, project.MarkerRelPath)); err != nil {
		return Paths{}, fmt.Errorf(
			"no dev instance under %s — scaffold it first (the CI e2e job runs the same bootstrap):\n"+
				"  mage demo:bootstrap", inst)
	}
	return project.At(inst), nil
}

// deployDev brings a fresh dev instance to a testable state — the same
// bring-up the CI e2e job performs: `domus deploy up` (via the same service
// the CLI uses), then the product's first-startup runner (LLDAP seed,
// Seafile restart, Immich admin), then the e2e harness's readiness gate.
// Mage has no Viper, so honor the same
// DOMUS_LOCAL override the CLI exposes as --local (dev has no remote host,
// so this is a no-op today but keeps the two entrypoints behaviorally
// identical).
func deployDev(paths Paths) error {
	render := ui.NewStyled(os.Stdout, os.Stdin, ui.ColorEnvFrom(os.Getenv))
	svc := deploy.NewService(paths, render, console.Streams{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stdout,
	})
	if v := os.Getenv("DOMUS_LOCAL"); v != "" {
		svc.PreferLocal, _ = strconv.ParseBool(v)
	}
	res, err := svc.Up(context.Background(), "dev", true)
	if err != nil {
		return err
	}
	views.RenderDeployOutcome(render, res)
	if err := bringUpDevInstance(paths.ProjectRoot); err != nil {
		return err
	}
	return waitForServices()
}

// ProvisionHomelab tests homelab provisioning in a Docker container.
// Usage: mage test:provisionhomelab
func (Test) ProvisionHomelab() error {
	ansibleDir := filepath.Join(staticDeployDir(), "provision", "homelab", "ansible")
	inventory := filepath.Join(ansibleDir, "test-inventory.ini")
	playbook := filepath.Join(ansibleDir, "playbook.yml")

	println(headerStyle.Render("▸ Building test container..."))
	if err := sh.Run("docker", "build", "-t", "ubuntu-ssh-test", filepath.Join(staticDeployDir(), "provision", "vps")); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Starting test container..."))
	if err := sh.Run("docker", "run", "-d", "--name", "ubuntu-ssh-test", "--rm", "-p", "2222:22", "-p", "7777:77", "--user", "root", "ubuntu-ssh-test:latest"); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Waiting for SSH to be ready..."))
	if err := sh.Run("bash", "-c", "until ssh-keyscan -p 2222 localhost >/dev/null 2>&1; do sleep 1; done"); err != nil {
		return err
	}

	println(headerStyle.Render("▸ Running playbook..."))
	if err := sh.RunV("ansible-playbook", "-i", inventory, playbook, "--extra-vars", "ansible_ssh_pass=testpassword123"); err != nil {
		sh.RunV("docker", "stop", "ubuntu-ssh-test") //nolint:errcheck
		return err
	}

	println(headerStyle.Render("▸ Stopping test container..."))
	return sh.Run("docker", "stop", "ubuntu-ssh-test")
}
