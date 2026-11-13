package secrets

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/dazedword/akalule-cloud/internal/project"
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

// Edit decrypts the encrypted secrets file into a temporary buffer, opens it in
// $EDITOR (fallback: vi), and re-encrypts on save.
func (s *Service) Edit(ctx context.Context, envName string) error {
	if err := s.checkPrereqs(envName); err != nil {
		return err
	}

	secretsEnc := s.encryptedPath(envName)
	ageKeyFile := s.ageKeyPath(envName)
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}

	s.prog().Step("Editing encrypted secrets for " + envName)
	return s.Exec.RunStream(ctx, command.StreamOptions{
		Env: map[string]string{
			"SOPS_AGE_KEY_FILE": ageKeyFile,
			"EDITOR":            editor,
			"VISUAL":            editor,
		},
		Stdin:  s.Streams.In(),
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}, "sops", "edit", secretsEnc)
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

	tmp, err := os.CreateTemp("", "akalule-secrets-*.yaml")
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
	s.prog().Note("  Fill in real values with: akalule secrets edit -e " + envName)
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

// GenerateSecretsTemplate builds the secrets template from the env.Secrets
// schema, generating fresh keys. It is only ever materialized transiently and
// encrypted immediately; it is never written into the repository.
func (s *Service) GenerateSecretsTemplate() (string, error) {
	var buf strings.Builder
	buf.WriteString("# Secrets for environment\n")
	buf.WriteString("# Edit with: akalule secrets edit\n\n")

	emptyFields := map[string]bool{
		"SMTP_PASSWORD":  true,
		"DESEC_TOKEN":    true,
		"B2_ACCOUNT_ID":  true,
		"B2_ACCOUNT_KEY": true,
	}

	defaultValues := map[string]string{
		"GRAFANA_ADMIN_USER": "admin",
	}

	longSecretFields := map[string]bool{
		"IMMICH_OIDC_SECRET":     true,
		"SEAFILE_OIDC_SECRET":    true,
		"AFFINE_OIDC_SECRET":     true,
		"KITCHENOWL_OIDC_SECRET": true,
	}

	s.prog().Note("  Generating RSA key for AUTHELIA_OIDC_KEY...")
	rsaKey, err := s.KeyGen.GenerateRSAKey()
	if err != nil {
		return "", fmt.Errorf("failed to generate RSA key: %w", err)
	}

	secretsType := reflect.TypeOf(env.Secrets{})
	for i := 0; i < secretsType.NumField(); i++ {
		field := secretsType.Field(i)
		jsonTag := field.Tag.Get("json")
		if jsonTag == "" {
			continue
		}

		var value string
		switch {
		case jsonTag == "AUTHELIA_OIDC_KEY":
			value = "|\n" + env.IndentString(rsaKey, "    ")
		case emptyFields[jsonTag]:
			value = `""`
		default:
			if defaultVal, ok := defaultValues[jsonTag]; ok {
				value = defaultVal
			} else if longSecretFields[jsonTag] {
				value = s.SecretGen.GenerateSecret(32)
			} else {
				value = s.SecretGen.GenerateSecret(16)
			}
		}

		fmt.Fprintf(&buf, "%s: %s\n", jsonTag, value)
	}

	return buf.String(), nil
}
