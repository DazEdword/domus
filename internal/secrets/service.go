package secrets

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/editor"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
)

// Executor runs local commands with streamed IO.
type Executor interface {
	RunStream(ctx context.Context, opts command.StreamOptions, name string, args ...string) error
}

// Service manages environment secrets by reading and writing the SOPS-encrypted
// file (deploy/env/secrets.<env>.enc.yaml) directly. Plaintext only ever exists
// transiently.
type Service struct {
	Paths    project.Paths
	Progress console.Progress
	Streams  console.Streams
	Exec     Executor
	FS       file.FileManager
	Log      *slog.Logger
	Config   *config.Manager
	Auditor  *env.Auditor

	// KeyGen and SecretGen back template generation. They are required; inject
	// fakes in tests rather than relying on a fallback.
	KeyGen    env.KeyGenerator
	SecretGen env.SecretGenerator
}

// NewService wires the service with production dependencies.
func NewService(paths project.Paths, progress console.Progress, streams console.Streams) *Service {
	if progress == nil {
		progress = console.Nop
	}
	return &Service{
		Paths:     paths,
		Progress:  progress,
		Streams:   streams,
		Exec:      &command.Manager{Dir: paths.ProjectRoot},
		FS:        file.NewFileManager(),
		Config:    &config.Manager{},
		Auditor:   env.NewAuditor(paths),
		KeyGen:    env.NewKeyGenerator(),
		SecretGen: env.NewSecretGenerator(),
	}
}

func (s *Service) prog() console.Progress {
	if s.Progress != nil {
		return s.Progress
	}
	return console.Nop
}

func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) encryptedPath(envName string) string {
	return s.Paths.SecretsFile(envName)
}

// ageKeyPath returns the age identity key for an environment. It honors the
// SOPS_AGE_KEY_FILE override (used when deploying from the same machine as the
// target, where the key is provisioned out-of-band) and otherwise falls back to
// the repo-local .sops/<env>/keys.txt.
func (s *Service) ageKeyPath(envName string) string {
	if k := os.Getenv("SOPS_AGE_KEY_FILE"); k != "" {
		return k
	}
	return s.Paths.SopsKeysFile(envName)
}

func (s *Service) sopsConfigPath() string {
	return s.Paths.SopsConfigFile()
}

func (s *Service) requireFile(path, missingMsg string) error {
	if _, err := s.FS.Stat(path); os.IsNotExist(err) {
		return fmt.Errorf("%s: %s: %w", missingMsg, path, err)
	}
	return nil
}

// checkPrereqs verifies the encrypted file and age key exist; callers
// (including the CLI before any prompt) can use it as a cheap validation.
func (s *Service) checkPrereqs(envName string) error {
	if err := s.requireFile(s.encryptedPath(envName), "Encrypted secrets not found"); err != nil {
		return err
	}
	return s.requireFile(s.ageKeyPath(envName), "Age key not found")
}

const sopsExitUnchanged = 200

// Edit decrypts the encrypted secrets file into a temporary buffer, opens it in
// the user's editor (see internal/editor: $VISUAL then $EDITOR, fallback vi),
// and re-encrypts on save. Closing the editor without changes is a clean
// no-op: nothing is written and no error is returned.
func (s *Service) Edit(ctx context.Context, envName string) error {
	if err := s.checkPrereqs(envName); err != nil {
		return err
	}

	secretsEnc := s.encryptedPath(envName)
	ageKeyFile := s.ageKeyPath(envName)
	ed := editor.Value()

	s.prog().Step("Editing encrypted secrets for " + envName)
	err := s.Exec.RunStream(ctx, command.StreamOptions{
		Env: map[string]string{
			"SOPS_AGE_KEY_FILE": ageKeyFile,
			"EDITOR":            ed,
			"VISUAL":            ed,
		},
		Stdin:  s.Streams.In(),
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}, "sops", "edit", secretsEnc)
	if err != nil {
		if command.ExitCode(err) == sopsExitUnchanged {
			s.prog().Note("No changes made — " + secretsEnc + " was not rewritten.")
			return nil
		}
		return fmt.Errorf("sops edit failed: %w", err)
	}
	return nil
}

// Encrypt bootstraps a new environment's encrypted secrets file from a freshly
// generated template. It is intentionally create-only: if the encrypted file
// already exists it errors so real secrets are never overwritten (use Edit).
func (s *Service) Encrypt(ctx context.Context, envName string) error {
	secretsEnc := s.encryptedPath(envName)
	if _, err := s.FS.Stat(secretsEnc); err == nil {
		return fmt.Errorf("encrypted secrets already exist, refusing to overwrite: %s (use `secrets edit` to modify)", secretsEnc)
	}
	ageKeyFile := s.ageKeyPath(envName)
	if err := s.requireFile(ageKeyFile, "Age key not found"); err != nil {
		return err
	}

	recipient, err := env.AgeRecipientForEnv(s.FS, s.sopsConfigPath(), envName)
	if err != nil {
		s.logger().Error("failed to resolve SOPS age recipient", "env", envName, "error", err)
		return err
	}

	template, err := s.GenerateSecretsTemplate()
	if err != nil {
		return fmt.Errorf("failed to generate secrets template: %w", err)
	}

	tmp, err := os.CreateTemp("", "domus-secrets-*.yaml")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to secure temp file: %w", err)
	}
	if _, err := tmp.WriteString(template); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to write temp template: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	if err := s.FS.MkdirAll(filepath.Dir(secretsEnc), 0o755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	s.prog().Step("Bootstrapping encrypted secrets for " + envName)
	if err := s.Exec.RunStream(ctx, command.StreamOptions{
		// SOPS_CONFIG=/dev/null stops sops from resolving recipients via the
		// repo's .sops.yaml (which matches on the input path); we pass the
		// recipient explicitly with --age.
		Env: map[string]string{
			"SOPS_AGE_KEY_FILE": ageKeyFile,
			"SOPS_CONFIG":       os.DevNull,
		},
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}, "sops", "-e",
		"--age", recipient,
		"--input-type", "yaml",
		"--output-type", "yaml",
		"--output", secretsEnc,
		tmpName,
	); err != nil {
		return fmt.Errorf("sops encrypt failed: %w", err)
	}

	s.prog().Success("Encrypted secrets written to " + secretsEnc)
	s.prog().Note("  Fill in real values with: domus secrets edit -e " + envName)
	return nil
}

// Rekey adds the environment's registered age recipient to an existing
// vault without ever touching plaintext: sops rotates the data key in
// place, sealing it to the current identity alongside the vault's existing
// recipients (foreign ones stay, so shared vaults keep working). It can
// only succeed when the vault is openable with the current identity file;
// when it is not, the error says so — the caller decides the remedy.
// sops' raw stderr is deliberately not streamed: on the lost-key path it
// is an exit-128 wall of text, and the caller's remedy message explains
// the failure without it.
func (s *Service) Rekey(ctx context.Context, envName string) error {
	secretsEnc := s.encryptedPath(envName)
	if err := s.requireFile(secretsEnc, "Encrypted secrets not found"); err != nil {
		return err
	}
	ageKeyFile := s.ageKeyPath(envName)
	if err := s.requireFile(ageKeyFile, "Age key not found"); err != nil {
		return err
	}
	recipient, err := env.AgeRecipientForEnv(s.FS, s.sopsConfigPath(), envName)
	if err != nil {
		return err
	}

	s.prog().Step("Re-keying encrypted secrets for " + envName)
	if err := s.Exec.RunStream(ctx, command.StreamOptions{
		// SOPS_CONFIG=/dev/null for the same reason as Encrypt: recipients
		// come from the file's own metadata plus the explicit --add, never
		// from path-matched creation rules.
		Env: map[string]string{
			"SOPS_AGE_KEY_FILE": ageKeyFile,
			"SOPS_CONFIG":       os.DevNull,
		},
	}, "sops", "-r", "--in-place",
		"--add-age", recipient,
		secretsEnc,
	); err != nil {
		return fmt.Errorf("sops re-key failed: %w", err)
	}

	s.prog().Success("Encrypted secrets re-keyed to the current age key")
	return nil
}

// Decrypt decrypts and displays secrets using SOPS.
func (s *Service) Decrypt(ctx context.Context, envName string) error {
	if err := s.checkPrereqs(envName); err != nil {
		return err
	}

	secretsEnc := s.encryptedPath(envName)
	ageKeyFile := s.ageKeyPath(envName)

	s.prog().Step("Decrypting secrets for " + envName)

	if err := s.Exec.RunStream(ctx, command.StreamOptions{
		Env:    map[string]string{"SOPS_AGE_KEY_FILE": ageKeyFile},
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}, "sops", "-d",
		"--input-type", "yaml",
		"--output-type", "yaml",
		secretsEnc,
	); err != nil {
		return fmt.Errorf("sops decrypt failed: %w", err)
	}

	s.prog().Success("Decryption complete")
	return nil
}

// GenerateSecretsTemplate builds the secrets template from the required-
// secrets table in internal/env: every schema key is materialized (the
// FULL set, so flipping a config knob later finds its key present), and
// the table's Seed kind decides how each value starts — random, long
// random, fixed default, RSA PEM, or deliberately empty for the operator.
// Requiredness itself (the When column) is the audit's business, not the
// create path's. The template is only ever materialized transiently and
// encrypted immediately; it is never written into the repository.
func (s *Service) GenerateSecretsTemplate() (string, error) {
	var buf strings.Builder
	buf.WriteString("# Secrets for environment\n")
	buf.WriteString("# Edit with: domus secrets edit\n\n")

	reqs := env.SecretRequirements()

	var rsaKey string
	if hasSeed(reqs, env.SeedRSAKey) {
		s.prog().Note("  Generating RSA key for AUTHELIA_OIDC_KEY...")
		var err error
		rsaKey, err = s.KeyGen.GenerateRSAKey()
		if err != nil {
			return "", fmt.Errorf("failed to generate RSA key: %w", err)
		}
	}

	for _, req := range reqs {
		var value string
		switch req.Seed {
		case env.SeedRSAKey:
			value = "|\n" + env.IndentString(rsaKey, "    ")
		case env.SeedUserSupplied:
			value = `""`
		case env.SeedDefault:
			value = req.Default
		case env.SeedLongSecret:
			value = s.SecretGen.GenerateSecret(32)
		default:
			value = s.SecretGen.GenerateSecret(16)
		}
		fmt.Fprintf(&buf, "%s: %s\n", req.Key, value)
	}

	return buf.String(), nil
}

func hasSeed(reqs []env.Requirement, want env.SeedKind) bool {
	for _, req := range reqs {
		if req.Seed == want {
			return true
		}
	}
	return false
}
