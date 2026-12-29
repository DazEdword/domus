package env

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/dazedword/domus/internal/project"
)

type EnvName string

// The names themselves are canonical in internal/project (project.Env*):
// the environment vocabulary belongs to what a project is, this package
// just types it for loading what one declares.
const (
	EnvDev     EnvName = project.EnvDev
	EnvProd    EnvName = project.EnvProd
	EnvHomelab EnvName = project.EnvHomelab
)

var validEnvs = []EnvName{EnvDev, EnvProd, EnvHomelab}

func (e EnvName) String() string {
	return string(e)
}

func (e EnvName) Validate() error {
	for _, valid := range validEnvs {
		if e == valid {
			return nil
		}
	}
	return fmt.Errorf("invalid environment %q, must be one of: %s", e, envList())
}

func (e EnvName) IsProtected() bool {
	return e == EnvProd || e == EnvHomelab
}

func envList() string {
	names := make([]string, len(validEnvs))
	for i, e := range validEnvs {
		names[i] = string(e)
	}
	return strings.Join(names, ", ")
}

type RestoreSource string

const (
	SourceBackblaze RestoreSource = "backblaze"
)

func (s RestoreSource) String() string {
	return string(s)
}

func (s RestoreSource) Validate() error {
	switch s {
	case SourceBackblaze:
		return nil
	default:
		return fmt.Errorf("invalid source %q, must be: backblaze", s)
	}
}

type EnvConfig struct {
	EnvName  EnvName
	Domain   DomainConfig
	SMTP     SMTPConfig
	Redis    RedisConfig
	Postgres PostgresConfig
	MariaDB  MariaDBConfig
	Restic   ResticConfig
	Secrets  Secrets
}

func (c *EnvConfig) ToEnvVars() map[string]string {
	m := make(map[string]string)

	// Merge all config structs using reflection
	mergeStructToMap(m, c.Domain)
	mergeStructToMap(m, c.SMTP)
	mergeStructToMap(m, c.Redis)
	mergeStructToMap(m, c.Postgres)
	mergeStructToMap(m, c.Restic)

	// Merge secrets using reflection-based conversion
	for k, v := range c.Secrets.ToEnvVars() {
		m[k] = v
	}

	return m
}

// mergeStructToMap uses reflection to convert any struct with JSON tags into map entries
func mergeStructToMap(m map[string]string, s any) {
	v := reflect.ValueOf(s)
	t := v.Type()

	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		jsonTag := field.Tag.Get("json")
		if jsonTag != "" {
			m[jsonTag] = v.Field(i).String()
		}
	}
}

type DomainConfig struct {
	Domain      string `json:"DOMAIN"`
	Environment string `json:"ENVIRONMENT"`
	Email       string `json:"EMAIL"`
}

type SMTPConfig struct {
	Host     string `json:"SMTP_HOST"`
	Port     string `json:"SMTP_PORT"`
	User     string `json:"SMTP_USER"`
	From     string `json:"SMTP_FROM"`
	Insecure string `json:"SMTP_INSECURE"`
	Password string `json:"SMTP_PASSWORD"`
}

type RedisConfig struct {
	Host     string `json:"REDIS_HOST"`
	Port     string `json:"REDIS_PORT"`
	Password string `json:"REDIS_PASSWORD"`
}

type PostgresConfig struct {
	User     string `json:"POSTGRES_USER"`
	Password string `json:"POSTGRES_PASSWORD"`
	Port     string `json:"POSTGRES_PORT"`
}

type MariaDBConfig struct {
	RootPassword string `json:"MARIA_DB_ROOT_PASSWORD"`
}

type ResticConfig struct {
	Enable       string `json:"RESTIC_ENABLE"`
	Repository   string `json:"RESTIC_REPOSITORY"`
	Password     string `json:"RESTIC_PASSWORD"`
	B2AccountID  string `json:"B2_ACCOUNT_ID"`
	B2AccountKey string `json:"B2_ACCOUNT_KEY"`
}

// Validate checks that the repository and password required by the snapshot,
// backup, and restore workflows are present. Callers should wrap the result
// with their environment context, e.g. fmt.Errorf("%w for %s", err, envName).
func (r ResticConfig) Validate() error {
	if r.Repository == "" {
		return fmt.Errorf("RESTIC_REPOSITORY not set")
	}
	if r.Password == "" {
		return fmt.Errorf("RESTIC_PASSWORD not set")
	}
	return nil
}

func (r ResticConfig) ToEnv() map[string]string {
	return map[string]string{
		"RESTIC_REPOSITORY": r.Repository,
		"RESTIC_PASSWORD":   r.Password,
		"B2_ACCOUNT_ID":     r.B2AccountID,
		"B2_ACCOUNT_KEY":    r.B2AccountKey,
	}
}

// ResticUninitialized reports whether restic's own words describe a
// repository that has never been initialized — as opposed to one that is
// unreachable or has wrong credentials. Markers verified against
// restic 0.18.1 ("repository does not exist: unable to open config
// file"). The first-startup backup step and `backup run` read failures
// through this single matcher so both name the same remedy for the same
// evidence.
func ResticUninitialized(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{"restic init", "configuration not found",
		"config does not exist", "unable to open config file", "unable to find secret file"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

type Secrets struct {
	PostgresPassword      string `json:"POSTGRES_PASSWORD"`
	AutheliaDBPassword    string `json:"AUTHELIA_DB_PASSWORD"`
	ImmichDBPassword      string `json:"IMMICH_DB_PASSWORD"`
	ImmichJWTSecret       string `json:"IMMICH_JWT_SECRET"`
	ImmichOIDCSecret      string `json:"IMMICH_OIDC_SECRET"`
	AutheliaJWTSecret     string `json:"AUTHELIA_JWT_SECRET"`
	AutheliaSessionSecret string `json:"AUTHELIA_SESSION_SECRET"`
	AutheliaStorageKey    string `json:"AUTHELIA_STORAGE_KEY"`
	AutheliaOIDCKey       string `json:"AUTHELIA_OIDC_KEY"`
	LLDAPAdminPassword    string `json:"LLDAP_ADMIN_PASSWORD"`
	LLDAPJWTSecret        string `json:"LLDAP_JWT_SECRET"`
	LLDAPDBPassword       string `json:"LLDAP_DB_PASSWORD"`
	SeafileDBRootPassword string `json:"SEAFILE_DB_ROOT_PASSWORD"`
	SeafileDBPassword     string `json:"SEAFILE_DB_PASSWORD"`
	SeafileAdminPassword  string `json:"SEAFILE_ADMIN_PASSWORD"`
	SeafileOIDCSecret     string `json:"SEAFILE_OIDC_SECRET"`
	SeafileJWTKey         string `json:"SEAFILE_JWT_KEY"`
	RedisPassword         string `json:"REDIS_PASSWORD"`
	AffineDBPassword      string `json:"AFFINE_DB_PASSWORD"`
	AffineOIDCSecret      string `json:"AFFINE_OIDC_SECRET"`
	SMTPPassword          string `json:"SMTP_PASSWORD"`
	DESECToken            string `json:"DESEC_TOKEN"`
	ResticPassword        string `json:"RESTIC_PASSWORD"`
	B2AccountID           string `json:"B2_ACCOUNT_ID"`
	B2AccountKey          string `json:"B2_ACCOUNT_KEY"`
	FireflyDBPassword     string `json:"FIREFLY_DB_PASSWORD"`
	FireflyAppKey         string `json:"FIREFLY_APP_KEY"`
	FireflyCronToken      string `json:"FIREFLY_CRON_TOKEN"`
	KitchenowlDBPassword  string `json:"KITCHENOWL_DB_PASSWORD"`
	KitchenowlJWTSecret   string `json:"KITCHENOWL_JWT_SECRET"`
	KitchenowlOIDCSecret  string `json:"KITCHENOWL_OIDC_SECRET"`
	VaultwardenDBPassword string `json:"VAULTWARDEN_DB_PASSWORD"`
	VaultwardenOIDCSecret string `json:"VAULTWARDEN_OIDC_SECRET"`
	GrafanaAdminUser      string `json:"GRAFANA_ADMIN_USER"`
	GrafanaAdminPassword  string `json:"GRAFANA_ADMIN_PASSWORD"`
}

// ToEnvVars converts Secrets to a map of environment variable names to values.
// It uses reflection to automatically map struct fields using their JSON tags.
func (s Secrets) ToEnvVars() map[string]string {
	m := make(map[string]string)
	v := reflect.ValueOf(s)
	t := v.Type()

	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		jsonTag := field.Tag.Get("json")
		if jsonTag != "" {
			m[jsonTag] = v.Field(i).String()
		}
	}

	return m
}
