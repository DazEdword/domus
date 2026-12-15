package env

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/project"
)

type Loader struct {
	Runner command.Runner
	Paths  project.Paths
}

func NewLoader(runner command.Runner, root string) *Loader {
	return &Loader{Runner: runner, Paths: project.At(root)}
}

func (l *Loader) Load(ctx context.Context, env EnvName) (*EnvConfig, error) {
	if err := env.Validate(); err != nil {
		return nil, err
	}

	envFile := l.Paths.EnvFile(env.String())
	rawEnv, err := l.parseEnvFile(envFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load env file: %w", err)
	}

	secrets, err := l.loadSecrets(ctx, env)
	if err != nil {
		return nil, fmt.Errorf("failed to load secrets: %w", err)
	}

	return &EnvConfig{
		EnvName:  env,
		Domain:   l.parseDomain(rawEnv),
		SMTP:     l.parseSMTP(rawEnv, secrets),
		Redis:    l.parseRedis(rawEnv, secrets),
		Postgres: l.parsePostgres(rawEnv, secrets),
		MariaDB:  l.parseMariaDB(rawEnv, secrets),
		Restic:   l.parseRestic(rawEnv, secrets),
		Secrets:  secrets,
	}, nil
}

func (l *Loader) parseEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			result[parts[0]] = parts[1]
		}
	}
	return result, nil
}

func (l *Loader) loadSecrets(ctx context.Context, env EnvName) (Secrets, error) {
	encFile := l.Paths.SecretsFile(env.String())
	if _, err := os.Stat(encFile); os.IsNotExist(err) {
		return Secrets{}, nil
	}

	keyFile := os.Getenv("SOPS_AGE_KEY_FILE")
	if keyFile == "" {
		keyFile = l.Paths.SopsKeysFile(env.String())
	}
	if _, err := os.Stat(keyFile); err != nil {
		return Secrets{}, fmt.Errorf(
			"encrypted secrets %s exists but the age identity key %s is unavailable; "+
				"when deploying from the same machine, provision the key out-of-band and set "+
				"SOPS_AGE_KEY_FILE (or place it at .sops/%s/keys.txt): %w",
			encFile, keyFile, env, err)
	}

	output, err := l.Runner.RunWithEnvAndOutput(ctx, map[string]string{
		"SOPS_AGE_KEY_FILE": keyFile,
	}, "sops", "-d", "--output-type", "json", encFile)
	if err != nil {
		return Secrets{}, err
	}

	return l.parseSecretsJSON(output)
}

func (l *Loader) parseDomain(raw map[string]string) DomainConfig {
	return DomainConfig{
		Domain:      raw["DOMAIN"],
		Environment: raw["ENVIRONMENT"],
		Email:       raw["EMAIL"],
	}
}

func (l *Loader) parseSMTP(raw map[string]string, secrets Secrets) SMTPConfig {
	return SMTPConfig{
		Host:     raw["SMTP_HOST"],
		Port:     raw["SMTP_PORT"],
		User:     raw["SMTP_USER"],
		From:     raw["SMTP_FROM"],
		Insecure: raw["SMTP_INSECURE"],
		Password: secrets.SMTPPassword,
	}
}

func (l *Loader) parseRedis(raw map[string]string, secrets Secrets) RedisConfig {
	return RedisConfig{
		Host:     raw["REDIS_HOST"],
		Port:     raw["REDIS_PORT"],
		Password: secrets.RedisPassword,
	}
}

func (l *Loader) parsePostgres(raw map[string]string, secrets Secrets) PostgresConfig {
	return PostgresConfig{
		User:     raw["POSTGRES_USER"],
		Password: secrets.PostgresPassword,
		Port:     raw["POSTGRES_PORT"],
	}
}

func (l *Loader) parseMariaDB(raw map[string]string, secrets Secrets) MariaDBConfig {
	return MariaDBConfig{
		RootPassword: secrets.SeafileDBRootPassword,
	}
}

func (l *Loader) parseRestic(raw map[string]string, secrets Secrets) ResticConfig {
	return ResticConfig{
		Enable:       raw["RESTIC_ENABLE"],
		Repository:   raw["RESTIC_REPOSITORY"],
		Password:     secrets.ResticPassword,
		B2AccountID:  secrets.B2AccountID,
		B2AccountKey: secrets.B2AccountKey,
	}
}

func (l *Loader) parseSecretsJSON(jsonStr string) (Secrets, error) {
	jsonStr = strings.TrimSpace(jsonStr)
	if jsonStr == "" {
		return Secrets{}, nil
	}

	var secrets Secrets
	if err := json.Unmarshal([]byte(jsonStr), &secrets); err != nil {
		// Security: the typed errors from encoding/json quote the
		// offending value — and this payload IS the decrypted vault.
		// Name the fault, never the bytes; the file to inspect is known.
		_ = err
		return Secrets{}, errors.New("failed to parse secrets JSON: a value has the wrong type or the payload is corrupt (re-check it with 'domus secrets edit', e.g. an unquoted numeric-looking secret)")
	}
	return secrets, nil
}
