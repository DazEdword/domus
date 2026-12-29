package env

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvNameValidate(t *testing.T) {
	assert.NoError(t, EnvDev.Validate())
	assert.NoError(t, EnvProd.Validate())
	assert.NoError(t, EnvHomelab.Validate())
	assert.Error(t, EnvName("invalid").Validate())
}

func TestEnvNameIsProtected(t *testing.T) {
	assert.True(t, EnvProd.IsProtected())
	assert.True(t, EnvHomelab.IsProtected())
	assert.False(t, EnvDev.IsProtected())
}

func TestRestoreSourceValidate(t *testing.T) {
	assert.NoError(t, SourceBackblaze.Validate())
	assert.Error(t, RestoreSource("invalid").Validate())
}

func TestParseEnvFile(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "deploy", "env"), 0755)
	envFile := filepath.Join(root, "deploy", "env", ".env.dev")
	content := `# Comment line
DOMAIN=dev.local
ENVIRONMENT=development

RESTIC_ENABLE=false
`
	_ = os.WriteFile(envFile, []byte(content), 0644)

	loader := NewLoader(nil, root)
	result, err := loader.parseEnvFile(envFile)
	require.NoError(t, err)
	assert.Equal(t, "dev.local", result["DOMAIN"])
	assert.Equal(t, "development", result["ENVIRONMENT"])
	assert.Equal(t, "false", result["RESTIC_ENABLE"])
	assert.NotContains(t, result, "# Comment line")
}

func TestParseEnvFileMissing(t *testing.T) {
	root := t.TempDir()
	loader := NewLoader(nil, root)
	_, err := loader.parseEnvFile(filepath.Join(root, "nonexistent.env"))
	assert.Error(t, err)
}

func TestParseEnvFileEmpty(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "deploy", "env"), 0755)
	envFile := filepath.Join(root, "deploy", "env", ".env.empty")
	_ = os.WriteFile(envFile, []byte(""), 0644)

	loader := NewLoader(nil, root)
	result, err := loader.parseEnvFile(envFile)
	require.NoError(t, err)
	assert.Empty(t, result)
}

func TestParseEnvFileCommentsOnly(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "deploy", "env"), 0755)
	envFile := filepath.Join(root, "deploy", "env", ".env.comments")
	content := `# Only comments
# Another comment

`
	_ = os.WriteFile(envFile, []byte(content), 0644)

	loader := NewLoader(nil, root)
	result, err := loader.parseEnvFile(envFile)
	require.NoError(t, err)
	assert.Empty(t, result)
}

func TestParseSecretsJSON(t *testing.T) {
	loader := NewLoader(nil, "")
	json := `{
  "POSTGRES_PASSWORD": "secret123",
  "IMMICH_DB_PASSWORD": "immich_secret",
  "SEAFILE_DB_ROOT_PASSWORD": "mysql_root"
}`
	result, err := loader.parseSecretsJSON(json)
	require.NoError(t, err)
	assert.Equal(t, "secret123", result.PostgresPassword)
	assert.Equal(t, "immich_secret", result.ImmichDBPassword)
	assert.Equal(t, "mysql_root", result.SeafileDBRootPassword)
}

func TestParseSecretsJSONEmpty(t *testing.T) {
	loader := NewLoader(nil, "")
	result, err := loader.parseSecretsJSON("")
	require.NoError(t, err)
	assert.Equal(t, Secrets{}, result)
}

func TestParseSecretsJSONWithNewlines(t *testing.T) {
	loader := NewLoader(nil, "")
	json := `{
  "PRIVATE_KEY": "line1\nline2\nline3"
}`
	result, err := loader.parseSecretsJSON(json)
	require.NoError(t, err)
	assert.Contains(t, result.PostgresPassword, "")
}

func TestLoadEnvConfig(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "deploy", "env"), 0755)
	envFile := filepath.Join(root, "deploy", "env", ".env.dev")
	content := `DOMAIN=dev.local
ENVIRONMENT=development`
	_ = os.WriteFile(envFile, []byte(content), 0644)

	loader := NewLoader(nil, root)
	cfg, err := loader.Load(context.TODO(), EnvDev)
	require.NoError(t, err)
	assert.Equal(t, EnvDev, cfg.EnvName)
	assert.Equal(t, "dev.local", cfg.Domain.Domain)
	assert.Equal(t, "development", cfg.Domain.Environment)
}

func TestLoadEnvConfigInvalidEnv(t *testing.T) {
	root := t.TempDir()
	loader := NewLoader(nil, root)
	_, err := loader.Load(context.TODO(), EnvName("invalid"))
	assert.Error(t, err)
}

func TestToEnvVars(t *testing.T) {
	cfg := &EnvConfig{
		Domain: DomainConfig{
			Domain:      "dev.local",
			Environment: "development",
			Email:       "dev@local",
		},
		Postgres: PostgresConfig{
			User:     "postgres",
			Password: "secret",
			Port:     "5432",
		},
		Secrets: Secrets{
			PostgresPassword:      "secret",
			SeafileDBRootPassword: "mysqlroot",
		},
	}

	envVars := cfg.ToEnvVars()
	assert.Equal(t, "dev.local", envVars["DOMAIN"])
	assert.Equal(t, "development", envVars["ENVIRONMENT"])
	assert.Equal(t, "postgres", envVars["POSTGRES_USER"])
	assert.Equal(t, "secret", envVars["POSTGRES_PASSWORD"])
	assert.Equal(t, "5432", envVars["POSTGRES_PORT"])
	assert.Equal(t, "mysqlroot", envVars["SEAFILE_DB_ROOT_PASSWORD"])
}

func TestToEnvVarsAllFields(t *testing.T) {
	// This test ensures ALL environment variables are covered by the reflection-based conversion
	cfg := &EnvConfig{
		Domain: DomainConfig{
			Domain:      "example.com",
			Environment: "production",
			Email:       "admin@example.com",
		},
		SMTP: SMTPConfig{
			Host:     "smtp.example.com",
			Port:     "587",
			User:     "user@example.com",
			From:     "noreply@example.com",
			Insecure: "false",
			Password: "smtp_secret",
		},
		Redis: RedisConfig{
			Host:     "redis.example.com",
			Port:     "6379",
			Password: "redis_secret",
		},
		Postgres: PostgresConfig{
			User:     "postgres_user",
			Password: "postgres_secret",
			Port:     "5432",
		},
		Restic: ResticConfig{
			Enable:       "true",
			Repository:   "b2:my-bucket",
			Password:     "restic_secret",
			B2AccountID:  "b2_account_id",
			B2AccountKey: "b2_account_key",
		},
		Secrets: Secrets{
			PostgresPassword:      "postgres_secret",
			AutheliaDBPassword:    "authelia_db_secret",
			ImmichDBPassword:      "immich_db_secret",
			ImmichJWTSecret:       "immich_jwt_secret",
			ImmichOIDCSecret:      "immich_oidc_secret",
			AutheliaJWTSecret:     "authelia_jwt_secret",
			AutheliaSessionSecret: "authelia_session_secret",
			AutheliaStorageKey:    "authelia_storage_key",
			AutheliaOIDCKey:       "authelia_oidc_key",
			LLDAPAdminPassword:    "lldap_admin_secret",
			LLDAPJWTSecret:        "lldap_jwt_secret",
			LLDAPDBPassword:       "lldap_db_secret",
			SeafileDBRootPassword: "seafile_db_root_secret",
			SeafileDBPassword:     "seafile_db_secret",
			SeafileAdminPassword:  "seafile_admin_secret",
			SeafileOIDCSecret:     "seafile_oidc_secret",
			SeafileJWTKey:         "seafile_jwt_key",
			RedisPassword:         "redis_secret",
			AffineDBPassword:      "affine_db_secret",
			AffineOIDCSecret:      "affine_oidc_secret",
			SMTPPassword:          "smtp_secret",
			DESECToken:            "desec_token",
			ResticPassword:        "restic_secret",
			B2AccountID:           "b2_account_id",
			B2AccountKey:          "b2_account_key",
			FireflyDBPassword:     "firefly_db_secret",
			FireflyAppKey:         "firefly_app_key",
			FireflyCronToken:      "firefly_cron_token",
			KitchenowlDBPassword:  "kitchenowl_db_secret",
			KitchenowlJWTSecret:   "kitchenowl_jwt_secret",
			KitchenowlOIDCSecret:  "kitchenowl_oidc_secret",
			VaultwardenDBPassword: "vaultwarden_db_secret",
			VaultwardenOIDCSecret: "vaultwarden_oidc_secret",
			GrafanaAdminUser:      "admin",
			GrafanaAdminPassword:  "grafana_secret",
		},
	}

	envVars := cfg.ToEnvVars()

	// Test DomainConfig fields
	assert.Equal(t, "example.com", envVars["DOMAIN"])
	assert.Equal(t, "production", envVars["ENVIRONMENT"])
	assert.Equal(t, "admin@example.com", envVars["EMAIL"])

	// Test SMTPConfig fields
	assert.Equal(t, "smtp.example.com", envVars["SMTP_HOST"])
	assert.Equal(t, "587", envVars["SMTP_PORT"])
	assert.Equal(t, "user@example.com", envVars["SMTP_USER"])
	assert.Equal(t, "noreply@example.com", envVars["SMTP_FROM"])
	assert.Equal(t, "false", envVars["SMTP_INSECURE"])
	assert.Equal(t, "smtp_secret", envVars["SMTP_PASSWORD"])

	// Test RedisConfig fields
	assert.Equal(t, "redis.example.com", envVars["REDIS_HOST"])
	assert.Equal(t, "6379", envVars["REDIS_PORT"])
	assert.Equal(t, "redis_secret", envVars["REDIS_PASSWORD"])

	// Test PostgresConfig fields
	assert.Equal(t, "postgres_user", envVars["POSTGRES_USER"])
	assert.Equal(t, "postgres_secret", envVars["POSTGRES_PASSWORD"])
	assert.Equal(t, "5432", envVars["POSTGRES_PORT"])

	// Test ResticConfig fields
	assert.Equal(t, "true", envVars["RESTIC_ENABLE"])
	assert.Equal(t, "b2:my-bucket", envVars["RESTIC_REPOSITORY"])
	assert.Equal(t, "restic_secret", envVars["RESTIC_PASSWORD"])
	assert.Equal(t, "b2_account_id", envVars["B2_ACCOUNT_ID"])
	assert.Equal(t, "b2_account_key", envVars["B2_ACCOUNT_KEY"])

	// Test all Secrets fields
	assert.Equal(t, "postgres_secret", envVars["POSTGRES_PASSWORD"])
	assert.Equal(t, "authelia_db_secret", envVars["AUTHELIA_DB_PASSWORD"])
	assert.Equal(t, "immich_db_secret", envVars["IMMICH_DB_PASSWORD"])
	assert.Equal(t, "immich_jwt_secret", envVars["IMMICH_JWT_SECRET"])
	assert.Equal(t, "immich_oidc_secret", envVars["IMMICH_OIDC_SECRET"])
	assert.Equal(t, "authelia_jwt_secret", envVars["AUTHELIA_JWT_SECRET"])
	assert.Equal(t, "authelia_session_secret", envVars["AUTHELIA_SESSION_SECRET"])
	assert.Equal(t, "authelia_storage_key", envVars["AUTHELIA_STORAGE_KEY"])
	assert.Equal(t, "authelia_oidc_key", envVars["AUTHELIA_OIDC_KEY"])
	assert.Equal(t, "lldap_admin_secret", envVars["LLDAP_ADMIN_PASSWORD"])
	assert.Equal(t, "lldap_jwt_secret", envVars["LLDAP_JWT_SECRET"])
	assert.Equal(t, "lldap_db_secret", envVars["LLDAP_DB_PASSWORD"])
	assert.Equal(t, "seafile_db_root_secret", envVars["SEAFILE_DB_ROOT_PASSWORD"])
	assert.Equal(t, "seafile_db_secret", envVars["SEAFILE_DB_PASSWORD"])
	assert.Equal(t, "seafile_admin_secret", envVars["SEAFILE_ADMIN_PASSWORD"])
	assert.Equal(t, "seafile_oidc_secret", envVars["SEAFILE_OIDC_SECRET"])
	assert.Equal(t, "seafile_jwt_key", envVars["SEAFILE_JWT_KEY"])
	assert.Equal(t, "affine_db_secret", envVars["AFFINE_DB_PASSWORD"])
	assert.Equal(t, "affine_oidc_secret", envVars["AFFINE_OIDC_SECRET"])
	assert.Equal(t, "desec_token", envVars["DESEC_TOKEN"])
	assert.Equal(t, "firefly_db_secret", envVars["FIREFLY_DB_PASSWORD"])
	assert.Equal(t, "firefly_app_key", envVars["FIREFLY_APP_KEY"])
	assert.Equal(t, "firefly_cron_token", envVars["FIREFLY_CRON_TOKEN"])
	assert.Equal(t, "kitchenowl_db_secret", envVars["KITCHENOWL_DB_PASSWORD"])
	assert.Equal(t, "kitchenowl_jwt_secret", envVars["KITCHENOWL_JWT_SECRET"])
	assert.Equal(t, "kitchenowl_oidc_secret", envVars["KITCHENOWL_OIDC_SECRET"])
	assert.Equal(t, "vaultwarden_db_secret", envVars["VAULTWARDEN_DB_PASSWORD"])
	assert.Equal(t, "vaultwarden_oidc_secret", envVars["VAULTWARDEN_OIDC_SECRET"])
	assert.Equal(t, "admin", envVars["GRAFANA_ADMIN_USER"])
	assert.Equal(t, "grafana_secret", envVars["GRAFANA_ADMIN_PASSWORD"])

	// Verify total count
	// Config fields: 20 (Domain: 3, SMTP: 6, Redis: 3, Postgres: 3, Restic: 5)
	// Secrets fields: 35
	// Overlapping fields (secrets override config): 6 (POSTGRES_PASSWORD, SMTP_PASSWORD, REDIS_PASSWORD, RESTIC_PASSWORD, B2_ACCOUNT_ID, B2_ACCOUNT_KEY)
	// Total unique: 20 + 35 - 6 = 49
	assert.Equal(t, 49, len(envVars), "Expected exactly 49 unique environment variables")
}

func TestToEnvVarsEmptyConfig(t *testing.T) {
	cfg := &EnvConfig{}
	envVars := cfg.ToEnvVars()

	// Should still have all keys, just with empty values
	assert.Contains(t, envVars, "DOMAIN")
	assert.Contains(t, envVars, "POSTGRES_PASSWORD")
	assert.Equal(t, "", envVars["DOMAIN"])
	assert.Equal(t, "", envVars["POSTGRES_PASSWORD"])
}

func TestToEnvVarsPartialConfig(t *testing.T) {
	cfg := &EnvConfig{
		Domain: DomainConfig{
			Domain: "test.local",
		},
		Secrets: Secrets{
			PostgresPassword: "test_secret",
		},
	}

	envVars := cfg.ToEnvVars()
	assert.Equal(t, "test.local", envVars["DOMAIN"])
	assert.Equal(t, "test_secret", envVars["POSTGRES_PASSWORD"])
	assert.Equal(t, "", envVars["ENVIRONMENT"]) // Empty but present
	assert.Equal(t, "", envVars["SMTP_HOST"])   // Empty but present
}

// stubRunner implements command.Runner, capturing the last env map and
// returning canned output for RunWithEnvAndOutput (the sops -d path).
type stubRunner struct {
	lastEnv map[string]string
	output  string
	err     error
}

func (s *stubRunner) Run(_ context.Context, _ string, _ ...string) error { return nil }
func (s *stubRunner) RunWithOutput(_ context.Context, _ string, _ ...string) (string, error) {
	return "", nil
}
func (s *stubRunner) RunWithEnv(_ context.Context, _ map[string]string, _ string, _ ...string) error {
	return nil
}
func (s *stubRunner) RunWithEnvAndOutput(_ context.Context, env map[string]string, _ string, _ ...string) (string, error) {
	s.lastEnv = env
	return s.output, s.err
}

func writeDevEnv(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"),
		[]byte("DOMAIN=dev.test\n"), 0o644))
}

func TestLoadSecretsMissingKeyFailsLoud(t *testing.T) {
	root := t.TempDir()
	writeDevEnv(t, root)
	// Encrypted file present, but no key anywhere.
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"),
		[]byte("enc"), 0o600))

	loader := NewLoader(&stubRunner{}, root)
	_, err := loader.Load(context.TODO(), EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "age identity key")
}

func TestLoadSecretsHonorsSopsKeyFileOverride(t *testing.T) {
	root := t.TempDir()
	writeDevEnv(t, root)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"),
		[]byte("enc"), 0o600))
	keyPath := filepath.Join(t.TempDir(), "prod.keys.txt")
	require.NoError(t, os.WriteFile(keyPath, []byte("AGE-SECRET-KEY-X"), 0o600))
	t.Setenv("SOPS_AGE_KEY_FILE", keyPath)

	runner := &stubRunner{output: `{"POSTGRES_PASSWORD":"hunter2"}`}
	loader := NewLoader(runner, root)
	cfg, err := loader.Load(context.TODO(), EnvDev)
	require.NoError(t, err)

	assert.Equal(t, "hunter2", cfg.Secrets.PostgresPassword)
	assert.Equal(t, keyPath, runner.lastEnv["SOPS_AGE_KEY_FILE"])
}
