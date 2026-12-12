package deploy

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/secrets"
)

// SecretsBootstrapper creates a new environment's encrypted secrets file from a
// freshly generated template, and re-seals an existing one to the environment's
// current recipient. Implemented by *secrets.Service; injected into the
// SetupService so environment scaffolding stays free of cross-package
// construction and wiring.
type SecretsBootstrapper interface {
	Encrypt(ctx context.Context, envName string) error
	Rekey(ctx context.Context, envName string) error
}

// SetupResult reports what Setup scaffolded, so callers can render the
// environment-specific next steps.
type SetupResult struct {
	EnvName string
	EnvFile string
}

// SetupService scaffolds a new environment: directories, age keys, encrypted
// secrets, and the env file. This is a distinct responsibility from the
// lifecycle verbs on Service (provisioning a brand-new environment rather
// than operating a configured one), so it owns only the dependencies Setup
// needs. Secrets are bootstrapped directly into the SOPS-encrypted file; no
// plaintext is ever written into the repository. The returned SetupResult
// carries what callers need to render next steps.
type SetupService struct {
	Paths    project.Paths
	Progress console.Progress
	Streams  console.Streams
	FS       file.FileManager

	// Secrets bootstraps a new environment's encrypted secrets file during
	// Setup. Injected so Setup does not construct or rewire the secrets
	// service itself. Overridable in tests.
	Secrets SecretsBootstrapper

	// keyGen backs age-keypair generation in Setup. Required; inject a fake
	// in tests.
	keyGen env.KeyGenerator
}

// NewSetupService wires the service with production dependencies. Progress and
// streams are forwarded to the secrets bootstrapper so nested operations
// report through the same presenter.
func NewSetupService(paths project.Paths, progress console.Progress, streams console.Streams) *SetupService {
	if progress == nil {
		progress = console.Nop
	}
	return &SetupService{
		Paths:    paths,
		Progress: progress,
		Streams:  streams,
		FS:       file.NewFileManager(),
		Secrets:  secrets.NewService(paths, progress, streams),
		keyGen:   env.NewKeyGenerator(),
	}
}

func (s *SetupService) prog() console.Progress {
	if s.Progress != nil {
		return s.Progress
	}
	return console.Nop
}

// Setup scaffolds a new environment: the env file is the render manifest's
// artifact — a precondition checked, and produced, before anything else is
// written — then directories, age keys, and encrypted secrets.
func (s *SetupService) Setup(ctx context.Context, envName string) (*SetupResult, error) {
	s.prog().Step("Setting up environment: " + envName)

	// Env file first — checked and produced before anything is written:
	// it is the render manifest's artifact (non-dev copies dev's), so an
	// unrendered tree cannot be set up at all. Running this last once
	// left half-scaffolded vaults behind a failed stage.
	envFile := s.Paths.EnvFile(envName)
	if _, err := s.FS.Stat(envFile); err == nil {
		s.prog().Warn("Env file already exists: " + envFile)
	} else if envName == "dev" {
		// .env.dev is a generated artifact: the render manifest produces
		// it from project.yaml, and setup has no template of its own.
		// Copying dev onto itself is worse than useless — say what to run.
		return nil, fmt.Errorf("env file %s not found — render the deploy/ tree first: domus env generate --all", envFile)
	} else {
		devEnvFile := s.Paths.EnvFile("dev")
		if _, err := s.FS.Stat(devEnvFile); err != nil {
			return nil, fmt.Errorf("dev env file %s not found — render the deploy/ tree first: domus env generate --all", devEnvFile)
		}
		if err := s.FS.CopyFile(devEnvFile, envFile); err != nil {
			return nil, fmt.Errorf("failed to create env file from dev template: %w", err)
		}
		s.prog().Success("Created env file from dev template: " + envFile)
		s.prog().Note("  Edit this file to configure your environment")
	}

	keyFile := s.Paths.SopsKeysFile(envName)
	sopsDir := filepath.Dir(keyFile)

	if err := s.FS.MkdirAll(sopsDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create .sops directory: %w", err)
	}
	s.prog().Success("Created .sops directory: " + sopsDir)

	var pubKey string
	var privKey string
	if _, err := s.FS.Stat(keyFile); err == nil {
		s.prog().Warn("Age key already exists: " + keyFile)
		// Read the public key from the existing file so we can ensure .sops.yaml is up to date
		existingPubKey, err := env.ReadAgePublicKey(s.FS, keyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read existing age key: %w", err)
		}
		pubKey = existingPubKey
		s.prog().Note("  Public key: " + pubKey)
	} else {
		s.prog().Note("  Generating age keypair...")
		pubKey, privKey, err = s.keyGen.GenerateAgeKey()
		if err != nil {
			return nil, fmt.Errorf("failed to generate age key: %w", err)
		}

		keyContent := fmt.Sprintf("# Age identity for %s environment\n# Public key: %s\n%s\n", envName, pubKey, privKey)
		if err := s.FS.WriteFile(keyFile, []byte(keyContent), 0600); err != nil {
			return nil, fmt.Errorf("failed to write age key: %w", err)
		}
		s.prog().Success("Generated age keypair")
		s.prog().Note("  Public key: " + pubKey)
		s.prog().Warn("  Back up this key now: if it is lost, the encrypted secrets can never be recovered")
	}

	// Always ensure .sops.yaml has the creation rule for this environment,
	// regardless of whether the key was just generated or already existed
	sopsFile := s.Paths.SopsConfigFile()
	if err := env.UpdateSopsConfig(s.FS, sopsFile, envName, pubKey); err != nil {
		return nil, fmt.Errorf("failed to update .sops.yaml: %w", err)
	}
	s.prog().Success("Updated .sops.yaml with public key")

	encFile := s.Paths.SecretsFile(envName)
	if _, err := s.FS.Stat(encFile); err == nil {
		if err := s.ensureVaultSealed(ctx, envName, encFile); err != nil {
			return nil, err
		}
		s.prog().Warn("Encrypted secrets already exist: " + encFile)
	} else if err := s.Secrets.Encrypt(ctx, envName); err != nil {
		return nil, fmt.Errorf("failed to bootstrap encrypted secrets: %w", err)
	}

	return &SetupResult{EnvName: envName, EnvFile: envFile}, nil
}

// ensureVaultSealed closes the gap between the vault EXISTING and the vault
// belonging to the environment's registered key — the state a regenerated
// .sops/<env>/keys.txt leaves behind (the age keypair is regenerable, a
// sealed vault is not). When the vault is not sealed to the registered
// recipient, Setup re-keys it in place: non-destructive whenever the
// current identity can open it. When it cannot, the old private key is
// gone and no command can paper over that — the error names both remedies
// (restore the key, or discard the vault and re-seal a fresh one) instead
// of leaving the operator with sops' raw exit-128 wall.
func (s *SetupService) ensureVaultSealed(ctx context.Context, envName, encFile string) error {
	recipient, err := env.AgeRecipientForEnv(s.FS, s.Paths.SopsConfigFile(), envName)
	if err != nil {
		// The creation-rule row of this very scaffold just ran; if the
		// rule cannot be read, the decrypt probe will say so. Not here's
		// a sealing verdict to give.
		return nil
	}
	sealed, err := env.AgeVaultRecipients(s.FS, encFile)
	if err != nil || len(sealed) == 0 {
		// Not a parseable sops document, or sealed to a non-age backend:
		// the decrypt probe judges, this check stays silent.
		return nil
	}
	if env.HasAgeRecipient(sealed, recipient) {
		return nil
	}

	s.prog().Warn("Encrypted secrets are sealed to a different age key — attempting re-key")
	if err := s.Secrets.Rekey(ctx, envName); err != nil {
		return fmt.Errorf(
			"vault %s is sealed to a key this machine cannot open; restore the matching "+
				".sops/%s/keys.txt from your backup and re-run setup to re-key in place; "+
				"discarding the vault (rm %s) and re-running 'domus deploy setup -e %s' to "+
				"seal a fresh one is ONLY safe for scratch data — a live stack's database "+
				"passwords live in its volumes and a fresh vault will not match them "+
				"(rotate them at their source; see README 'Recovering from a lost key'): %w",
			encFile, envName, encFile, envName, err)
	}
	return nil
}
