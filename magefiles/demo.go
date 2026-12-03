//go:build mage

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/dazedword/domus/internal/project"
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

// Demo manages the ephemeral dev instance seeded from project.sample.yaml —
// the same instance the CI e2e job boots for its Playwright suite. The
// instance directory is scratch and gitignored: nothing generated here is
// committed, and the age keypair lives only inside it, so neither local
// demos nor CI need any long-lived dev secret.
type Demo mg.Namespace

// demoDir is the instance workspace: ./demo at the repo root by default,
// overridable with DOMUS_DEMO_DIR when a second concurrent instance is
// wanted (e.g. an A/B run against a different manifest).
func demoDir() string {
	if d := os.Getenv("DOMUS_DEMO_DIR"); d != "" {
		return d
	}
	return filepath.Join(repoRoot(), "demo")
}

// Bootstrap seeds the ephemeral dev instance from project.sample.yaml.
// It builds the CLI, copies the sample manifest when the instance has no
// project.yaml of its own, then runs the two product commands that define
// an instance: `domus env generate -e dev` renders the deploy tree, and
// `domus deploy setup -e dev` mints the ephemeral age keypair, registers it
// in .sops.yaml, and seals the generated secrets — no plaintext secrets are
// ever written. Idempotent: an existing project.yaml, keypair, or encrypted
// secrets file is kept as-is. The CI e2e job runs this exact command.
// Usage: mage demo:bootstrap
func (Demo) Bootstrap() error {
	mg.Deps(CLI{}.Build)
	if err := requireTools("age-keygen", "sops"); err != nil {
		return err
	}

	inst := demoDir()
	manifest := filepath.Join(inst, project.MarkerRelPath)
	switch _, err := os.Stat(manifest); {
	case err == nil:
		println(infoStyle.Render("ℹ Keeping existing " + manifest))
	case os.IsNotExist(err):
		println(headerStyle.Render("▸ Seeding " + manifest + " from project.sample.yaml"))
		if err := seedManifest(manifest); err != nil {
			return err
		}
	default:
		return fmt.Errorf("demo: stat %s: %w", manifest, err)
	}

	domus := filepath.Join(repoRoot(), "domus")
	println(headerStyle.Render("▸ Generating the dev deploy tree in " + inst))
	if err := sh.RunV(domus, "env", "generate", "-e", "dev", "--dir", inst, "--plain"); err != nil {
		return fmt.Errorf("demo: env generate failed: %w", err)
	}

	println(headerStyle.Render("▸ Setting up dev environment (age keypair + sealed secrets)"))
	if err := sh.RunV(domus, "deploy", "setup", "-e", "dev", "--dir", inst); err != nil {
		return fmt.Errorf("demo: deploy setup failed: %w", err)
	}

	println(successStyle.Render("✓ Demo instance ready: " + inst))
	println(infoStyle.Render("ℹ One-time host setup (once per host, needs sudo):"))
	println(infoStyle.Render("  docker network create domusclouddemo-edge"))
	println(infoStyle.Render("  map the dev.home service hostnames in /etc/hosts (see tests/e2e/README.md)"))
	println(infoStyle.Render("ℹ Then run it: mage demo:up (deploy + seed + readiness)"))
	return nil
}

// Up brings the demo stack to the state the CI e2e job assumes: deployed,
// first-startup steps run (LLDAP seed, Seafile restart, Immich admin),
// services ready. The edge network
// and /etc/hosts are deliberate once-per-host steps (tests/e2e/README.md);
// `domus deploy up` already complains loudly if the network is missing.
// Usage: mage demo:up
func (Demo) Up() error {
	inst, err := requireInstance()
	if err != nil {
		return err
	}
	if err := requireTools("docker"); err != nil {
		return err
	}
	if err := sh.RunV(filepath.Join(repoRoot(), "domus"), "deploy", "up", "-e", "dev", "--dir", inst); err != nil {
		return err
	}
	if err := bringUpDevInstance(inst); err != nil {
		return err
	}
	return waitForServices()
}

// bringUpDevInstance runs the product's first-startup runner — the same
// onboarding steps a human is offered (`domus deploy bootstrap`): LLDAP
// applies the bootstrap configs mounted from the instance, Seafile
// restarts to finish its first-run init, Immich gets its admin. Every
// step is create-if-not-exists, so re-running converges, which is what
// a rebuilt dev stack with persisted volumes needs.
func bringUpDevInstance(inst string) error {
	println(headerStyle.Render("▸ Running first-startup steps (lldap seed, seafile restart, immich admin)"))
	domus := filepath.Join(repoRoot(), "domus")
	if err := sh.RunV(domus, "deploy", "bootstrap", "-e", "dev", "--dir", inst, "--yes", "--plain"); err != nil {
		return fmt.Errorf("demo: first-startup bootstrap failed (is the stack up?): %w", err)
	}
	return nil
}

// waitForServices polls the same readiness gate the CI job runs, using the
// e2e harness's own script.
func waitForServices() error {
	e2eDir := filepath.Join(repoRoot(), "tests", "e2e")
	if _, err := os.Stat(filepath.Join(e2eDir, "node_modules")); err != nil {
		println(headerStyle.Render("▸ Installing e2e dependencies..."))
		if err := sh.RunV("npm", "install", "--prefix", e2eDir); err != nil {
			return fmt.Errorf("demo: npm install failed: %w", err)
		}
	}
	println(headerStyle.Render("▸ Waiting for services to become ready"))
	if err := sh.RunV("npm", "run", "--prefix", e2eDir, "wait-for-services"); err != nil {
		return fmt.Errorf("demo: services did not become ready: %w", err)
	}
	return nil
}

// Down stops the demo instance's dev stack, preserving its volumes.
// Usage: mage demo:down
func (Demo) Down() error {
	inst, err := requireInstance()
	if err != nil {
		return err
	}
	return sh.RunV(filepath.Join(repoRoot(), "domus"), "deploy", "down", "-e", "dev", "--dir", inst)
}

// Destroy stops the demo instance and permanently deletes its data
// volumes — the fresh-start reset CI gets for free from disposable
// runners. Reach for it when services fail to authenticate against the
// databases: volumes are namespaced by the project slug, so an earlier
// instance's volumes (initialized with its old sealed secrets) survive a
// re-bootstrap, while postgres et al. only honor a password on first
// init. domus guards this with a typed-word confirmation.
// Usage: mage demo:destroy
func (Demo) Destroy() error {
	inst, err := requireInstance()
	if err != nil {
		return err
	}
	return sh.RunV(filepath.Join(repoRoot(), "domus"), "deploy", "destroy", "-e", "dev", "--dir", inst)
}

// requireInstance fails with the bootstrap remedy when the scratch instance
// is missing, instead of letting domus trip over an empty directory.
func requireInstance() (string, error) {
	inst := demoDir()
	if _, err := os.Stat(filepath.Join(inst, project.MarkerRelPath)); err != nil {
		return "", fmt.Errorf(
			"demo: no instance at %s — the CI e2e job runs the same bootstrap:\n"+
				"  mage demo:bootstrap", inst)
	}
	return inst, nil
}

func seedManifest(manifest string) error {
	sample, err := os.ReadFile(filepath.Join(repoRoot(), "project.sample.yaml"))
	if err != nil {
		return fmt.Errorf("demo: read sample manifest: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		return fmt.Errorf("demo: create instance dir: %w", err)
	}
	if err := os.WriteFile(manifest, sample, 0o600); err != nil {
		return fmt.Errorf("demo: write %s: %w", manifest, err)
	}
	return nil
}

// requireTools fails up front when a binary that domus shells out to
// (age-keygen for keypairs, sops for sealing, docker for the stack) is not
// on PATH — turning the old CI "exit 127 with no message" into a sentence.
func requireTools(tools ...string) error {
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("demo: %q is required on PATH (domus shells out to it); see .github/workflows/e2e.yml for install steps", tool)
		}
	}
	return nil
}
