package secrets

import (
	"context"
	"encoding/json"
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

// Service reads and writes a SOPS-encrypted vault directly; plaintext only
// ever exists transiently.
type Service struct {
	Paths    project.Paths
	Progress console.Progress
	Streams  console.Streams
	Exec     Executor
	FS       file.FileManager
	Log      *slog.Logger
	Config   *config.Manager
	Auditor  *env.Auditor

	// KeyGen and SecretGen back template generation; required, inject fakes in
	// tests.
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

// ageKeyPath returns the env's age identity key: the SOPS_AGE_KEY_FILE
// override wins (out-of-band provisioning), else the repo-local keys.txt.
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

// Edit decrypts into a temp buffer, opens the editor, re-encrypts on save.
// Quitting without changes is a clean no-op.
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

// Encrypt bootstraps a new vault from a generated template. Create-only: an
// existing file errors so real secrets are never overwritten (use Edit).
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
		// SOPS_CONFIG=/dev/null stops recipient resolution via .sops.yaml
		// (path-matched); we pass --age explicitly.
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

// Rekey seals an existing vault to the current age recipient in place (sops
// rotates the data key, no plaintext touched); foreign recipients stay, so
// shared vaults keep working. Needs the vault openable with the current key.
// sops stderr is not streamed: the lost-key path is an exit-128 wall the
// caller's remedy message covers without it.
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
		// SOPS_CONFIG=/dev/null: as in Encrypt, recipients come from the file
		// and the explicit --add, never path-matched rules.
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

// FillPlan carries a vault's completion from PlanFill to ApplyFill so what
// gets sealed is exactly what was offered.
type FillPlan struct {
	Env string
	// Sealed names the mintable keys with no value; ApplyFill writes them.
	Sealed []string
	// AwaitingInput names blank operator keys — reported, never invented.
	AwaitingInput []string

	// exprs are the sops --set expressions backing Sealed, in order.
	exprs []string
}

// PlanFill names every required secret the schema can mint that carries no
// value: set values are sacred, blank is unset. Read-only; re-planning after
// an apply is a clean no-op.
func (s *Service) PlanFill(ctx context.Context, envName string) (*FillPlan, error) {
	if err := s.checkPrereqs(envName); err != nil {
		return nil, err
	}
	ecfg, err := s.Auditor.LoadVault(ctx, envName)
	if err != nil {
		return nil, err
	}
	current := ecfg.ToEnvVars()

	// The When gates only what the operator still OWES (AwaitingInput);
	// mintables get filled regardless of current gating.
	var depl *config.Deployment
	if proj, err := s.Config.Load(s.Paths.ProjectFile); err == nil {
		if d, ok := proj.Environments[envName]; ok {
			depl = &d
		}
	}

	plan := &FillPlan{Env: envName}
	var rsaKey string
	for _, req := range env.SecretRequirements() {
		if strings.TrimSpace(current[req.Key]) != "" {
			continue
		}
		if req.Seed == env.SeedUserSupplied {
			if depl == nil || req.Applies(depl) {
				plan.AwaitingInput = append(plan.AwaitingInput, req.Key)
			}
			continue
		}
		var value string
		switch req.Seed {
		case env.SeedDefault:
			value = req.Default
		case env.SeedRSAKey:
			if rsaKey == "" {
				var err error
				rsaKey, err = s.KeyGen.GenerateRSAKey()
				if err != nil {
					return nil, fmt.Errorf("failed to generate RSA key: %w", err)
				}
			}
			value = rsaKey
		case env.SeedLongSecret:
			value = s.SecretGen.GenerateSecret(32)
		default:
			value = s.SecretGen.GenerateSecret(16)
		}
		// sops --set is `["PATH"] JSON-VALUE` space-separated, not a comma
		// array (the comma would be swallowed by its flag parser). JSON
		// encoding the value carries PEM newlines; keys are schema-simple.
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("failed to encode fill value: %w", err)
		}
		plan.exprs = append(plan.exprs, fmt.Sprintf("[%q] %s", req.Key, encoded))
		plan.Sealed = append(plan.Sealed, req.Key)
	}
	return plan, nil
}

// ApplyFill seals each key with its own `sops --in-place --set` pass. sops
// --set is single-valued (repeating it keeps only the last), and every
// in-place re-seal preserves the vault's recipients, so a shared vault is
// never silently resealed to this machine alone. An empty plan touches
// nothing.
func (s *Service) ApplyFill(ctx context.Context, plan *FillPlan) error {
	if len(plan.exprs) == 0 {
		return nil
	}
	s.prog().Step(fmt.Sprintf("Sealing %d missing secret(s) for %s", len(plan.exprs), plan.Env))
	ageKeyFile := s.ageKeyPath(plan.Env)
	vault := s.encryptedPath(plan.Env)
	for _, expr := range plan.exprs {
		if err := s.Exec.RunStream(ctx, command.StreamOptions{
			Env:    map[string]string{"SOPS_AGE_KEY_FILE": ageKeyFile},
			Stderr: s.Streams.Err(),
		}, "sops", "--in-place", "--input-type", "yaml", "--output-type", "yaml", "--set", expr, vault); err != nil {
			return fmt.Errorf("sops failed to seal the new keys for %s: %w", plan.Env, err)
		}
	}
	return nil
}

// GenerateSecretsTemplate materializes the FULL requirements table (a key
// flipped on later is already present), each value seeded by its Seed kind;
// requiredness (the When column) is the audit's business, not the create
// path's. The plaintext exists transiently, encrypted immediately.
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
