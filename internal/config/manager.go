// Package config owns the project, user, and workspace configuration surfaces.
package config

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dazedword/domus/internal/validate"
)

// Manager reads project configuration files.
type Manager struct {
}

// Project is the root schema of project.yaml.
type Project struct {
	Shared       Shared                `yaml:"shared"`
	Environments map[string]Deployment `yaml:"environments"`
}

// ErrEnvNotInProject reports a name missing from the project's environments.
func ErrEnvNotInProject(name string) error {
	return fmt.Errorf("invalid environment: %s (run 'domus env list' to see options)", name)
}

// DefaultTimezone is the fallback when timezone and app_timezone are unset.
const DefaultTimezone = "Etc/UTC"

// Shared holds values identical across all environments.
type Shared struct {
	Branding Branding `yaml:"branding"`
	Images   Images   `yaml:"images"`
	// Subdomains maps a service key to its hostname label.
	Subdomains map[string]string `yaml:"subdomains"`
	// Services selects optional apps; absent means enabled.
	Services map[string]bool `yaml:"services,omitempty"`
	// Timezone is the infrastructure TZ and the AppTimezone fallback.
	Timezone string        `yaml:"timezone"`
	Postgres PostgresBlock `yaml:"postgres"`
	Authelia AutheliaBlock `yaml:"authelia"`
	Redis    RedisBlock    `yaml:"redis"`
	Seafile  SeafileBlock  `yaml:"seafile"`
	Backup   BackupShared  `yaml:"backup"`
	// AppTimezone is the TZ for user-facing apps.
	AppTimezone string `yaml:"app_timezone"`
}

// resolveDefaults fills timezone fallbacks (explicit > Timezone > UTC) and
// backfills the canonical hostname label for every enabled service a
// pre-dating file lacks; a disabled service gets none.
func (s *Shared) resolveDefaults() {
	if s.Timezone == "" {
		s.Timezone = DefaultTimezone
	}
	if s.AppTimezone == "" {
		s.AppTimezone = s.Timezone
	}
	for id, pol := range selectableServices {
		if !ServiceEnabled(s.Services, id) {
			continue
		}
		for _, key := range pol.owned {
			if _, ok := s.Subdomains[key]; ok {
				continue
			}
			if s.Subdomains == nil {
				s.Subdomains = make(map[string]string)
			}
			s.Subdomains[key] = key
		}
	}
}

// EdgeNetwork returns the shared external-service network name.
func (s Shared) EdgeNetwork() string {
	return s.Branding.ProjectSlug + "-edge"
}

// BackupShared holds restic retention policy common to all environments.
type BackupShared struct {
	KeepDaily   int `yaml:"keep_daily"`
	KeepWeekly  int `yaml:"keep_weekly"`
	KeepMonthly int `yaml:"keep_monthly"`
}

// Branding groups the project's two names.
type Branding struct {
	// ProjectName is the human-readable project name.
	ProjectName string `yaml:"project_name"`
	// ProjectSlug renders into compose names, volumes, and the deploy directory.
	ProjectSlug string `yaml:"project_slug"`
}

// Images pins container image tags (kept in one place for upgrades).
type Images struct {
	Caddy          string `yaml:"caddy"`
	CaddyDesec     string `yaml:"caddy_desec"`
	Authelia       string `yaml:"authelia"`
	Radicale       string `yaml:"radicale"`
	Immich         string `yaml:"immich"`
	ImmichML       string `yaml:"immich_ml"`
	Postgres       string `yaml:"postgres"`
	Valkey         string `yaml:"valkey"`
	Seafile        string `yaml:"seafile"`
	SeafileDB      string `yaml:"seafile_db"`
	Affine         string `yaml:"affine"`
	AffineRevision string `yaml:"affine_revision"`
	LLDAP          string `yaml:"lldap"`
	Firefly        string `yaml:"firefly"`
	KitchenOwlWeb  string `yaml:"kitchenowl_web"`
	KitchenOwlBack string `yaml:"kitchenowl_back"`
	Vaultwarden    string `yaml:"vaultwarden"`
	Restic         string `yaml:"restic"`
	Alpine         string `yaml:"alpine"`
	Mailpit        string `yaml:"mailpit"`
}

// PostgresBlock holds shared PostgreSQL settings.
type PostgresBlock struct {
	Port   int    `yaml:"port"`
	User   string `yaml:"user"`
	DBName string `yaml:"db_name"`
}

// AutheliaBlock holds shared Authelia settings.
type AutheliaBlock struct {
	InternalURL string `yaml:"internal_url"`
	Theme       string `yaml:"theme"`
}

// RedisBlock holds shared cache/queue settings.
type RedisBlock struct {
	CacheProvider string `yaml:"cache_provider"`
	Host          string `yaml:"host"`
	Port          int    `yaml:"port"`
}

// SeafileBlock holds shared Seafile settings.
type SeafileBlock struct {
	Protocol    string `yaml:"protocol"`
	MySQLPort   int    `yaml:"mysql_port"`
	CCNetDB     string `yaml:"ccnet_db"`
	SeafileDB   string `yaml:"seafile_db"`
	SeahubDB    string `yaml:"seahub_db"`
	LogToStdout bool   `yaml:"log_to_stdout"`
	ServiceURL  string `yaml:"service_url"`
}

// SMTPConfig describes the outbound mail relay for an environment.
type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	From     string `yaml:"from"`
	Insecure bool   `yaml:"insecure"`
}

// FireflyConfig describes Firefly III per-environment settings.
type FireflyConfig struct {
	AppEnv         string `yaml:"app_env"`
	AppDebug       bool   `yaml:"app_debug"`
	MailFrom       string `yaml:"mail_from"`
	MailEncryption string `yaml:"mail_encryption"`
}

// ExternalService is an edge-hosted service outside this compose project.
type ExternalService struct {
	// Subdomain is the public hostname label.
	Subdomain string `yaml:"subdomain"`
	// Upstream is the Caddy reverse_proxy target.
	Upstream string `yaml:"upstream"`
	// Description documents the service in the generated Caddyfile.
	Description string `yaml:"description,omitempty"`
}

// AffineConfig describes AFFiNE's per-environment mailer settings.
type AffineConfig struct {
	SMTPName                string `yaml:"smtp_name,omitempty"`
	SMTPHost                string `yaml:"smtp_host"`
	SMTPPort                int    `yaml:"smtp_port"`
	SMTPUsername            string `yaml:"smtp_username"`
	SMTPPassword            string `yaml:"smtp_password"`
	SMTPSender              string `yaml:"smtp_sender"`
	SMTPIgnoreTLS           bool   `yaml:"smtp_ignore_tls"`
	OIDCAllowPrivateNetwork bool   `yaml:"oidc_allow_private_network"`
}

// BackupConfig holds per-environment backup schedules.
type BackupConfig struct {
	DailySchedule  string `yaml:"daily_schedule"`
	WeeklySchedule string `yaml:"weekly_schedule"`
	LocalCopy      bool   `yaml:"local_copy,omitempty"`
}

// LLDAPUser is one bootstrap user.
type LLDAPUser struct {
	ID          string   `yaml:"id"`
	Email       string   `yaml:"email"`
	DisplayName string   `yaml:"display_name"`
	Groups      []string `yaml:"groups"`
	Password    string   `yaml:"password,omitempty"`
	Avatar      string   `yaml:"avatar,omitempty"`
}

// LLDAPConfig describes the per-environment LLDAP bootstrap.
type LLDAPConfig struct {
	Groups []string    `yaml:"groups"`
	Users  []LLDAPUser `yaml:"users"`
}

// ServiceResource is a docker-compose deploy.resources.limits entry.
type ServiceResource struct {
	Memory string `yaml:"memory"`
	CPUs   string `yaml:"cpus"`
}

// ComposeConfig holds per-environment compose override knobs.
type ComposeConfig struct {
	PostgresUser        string                      `yaml:"postgres_user"`
	CaddyDesec          bool                        `yaml:"caddy_desec"`
	LLDAPURL            string                      `yaml:"lldap_url"`
	Mailpit             bool                        `yaml:"mailpit"`
	Avatars             bool                        `yaml:"avatars"`
	LocalBackup         bool                        `yaml:"local_backup"`
	LocalBackupMount    string                      `yaml:"local_backup_mount,omitempty"`
	SharedBuffers       string                      `yaml:"shared_buffers,omitempty"`
	ValkeyMemory        string                      `yaml:"valkey_memory,omitempty"`
	ImmichNodeOptions   string                      `yaml:"immich_node_options,omitempty"`
	SeafileSMTPOverride bool                        `yaml:"seafile_smtp_override"`
	SeafileSMTPHost     string                      `yaml:"seafile_smtp_host,omitempty"`
	SeafileSMTPPort     int                         `yaml:"seafile_smtp_port,omitempty"`
	SeafileSMTPUser     string                      `yaml:"seafile_smtp_user,omitempty"`
	SeafileSMTPInsecure bool                        `yaml:"seafile_smtp_insecure,omitempty"`
	Resources           map[string]*ServiceResource `yaml:"resources"`
}

// ProvisionConfig holds Ansible inventory/vars values that vary per env.
type ProvisionConfig struct {
	HostAlias  string `yaml:"host_alias,omitempty"`
	GroupAlias string `yaml:"group_alias,omitempty"`
}

// ResticConfig describes the backup target for an environment.
type ResticConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Repository string `yaml:"repository,omitempty"`
}

// Deployment is one environment's full configuration.
type Deployment struct {
	Name        string            `yaml:"name"`
	DisplayName string            `yaml:"display_name,omitempty"`
	RemoteHost  string            `yaml:"remote_host,omitempty"`
	RemoteUser  string            `yaml:"remote_user,omitempty"`
	RemotePort  string            `yaml:"remote_port,omitempty"`
	RemoteDir   string            `yaml:"remote_dir,omitempty"`
	AccessURLs  map[string]string `yaml:"access_urls,omitempty"`
	AccessNote  string            `yaml:"access_note,omitempty"`

	EnvironmentLabel string `yaml:"environment_label"`
	Domain           string `yaml:"domain"`
	TLS              string `yaml:"tls"`
	ACMEEmail        string `yaml:"acme_email"`
	// subdomains is injected from Shared at load time.
	subdomains map[string]string
	// services is injected from Shared at load time; read it through Enabled.
	services                            map[string]bool
	LogLevel                            string         `yaml:"log_level"`
	CaddyAdminEnabled                   bool           `yaml:"caddy_admin_enabled"`
	Realm                               string         `yaml:"realm"`
	AutheliaNotifierDisableStartupCheck bool           `yaml:"authelia_notifier_disable_startup_check"`
	DebugFeatures                       bool           `yaml:"debug_features"`
	ImmichWorkers                       int            `yaml:"immich_workers"`
	ImmichMachineLearning               *bool          `yaml:"immich_machine_learning,omitempty"`
	SeafileHTTPPort                     int            `yaml:"seafile_http_port"`
	SeafileDebug                        bool           `yaml:"seafile_debug"`
	AdminEmail                          string         `yaml:"admin_email"`
	SMTP                                SMTPConfig     `yaml:"smtp"`
	Firefly                             FireflyConfig  `yaml:"firefly"`
	Restic                              ResticConfig   `yaml:"restic"`
	Backup                              BackupConfig   `yaml:"backup"`
	Authelia                            AutheliaConfig `yaml:"authelia"`
	Affine                              AffineConfig   `yaml:"affine"`
	LLDAP                               LLDAPConfig    `yaml:"lldap"`
	// ExternalServices is the per-environment registry of edge-hosted stacks.
	ExternalServices map[string]ExternalService `yaml:"external_services,omitempty"`
	Compose          ComposeConfig              `yaml:"compose"`
	Provision        ProvisionConfig            `yaml:"provision,omitempty"`
}

// AutheliaNotifierConfig describes the Authelia email notifier.
type AutheliaNotifierConfig struct {
	SMTPAddress         string `yaml:"smtp_address"`
	Username            string `yaml:"username,omitempty"`
	Sender              string `yaml:"sender"`
	Identifier          string `yaml:"identifier"`
	Password            string `yaml:"password"`
	StartupCheckAddress string `yaml:"startup_check_address,omitempty"`
}

// AutheliaPasswordPolicy mirrors authelia password_policy.standard.
type AutheliaPasswordPolicy struct {
	MinLength        int  `yaml:"min_length"`
	RequireUppercase bool `yaml:"require_uppercase"`
	RequireLowercase bool `yaml:"require_lowercase"`
	RequireSpecial   bool `yaml:"require_special"`
}

// AutheliaConfig holds per-environment Authelia policy knobs.
type AutheliaConfig struct {
	Notifier            AutheliaNotifierConfig `yaml:"notifier"`
	DriveAPIBypass      bool                   `yaml:"drive_api_bypass"`
	FamilySubjectGroups []string               `yaml:"family_subject_groups,omitempty"`
	AppPolicy           string                 `yaml:"app_policy"`
	PasswordPolicy      AutheliaPasswordPolicy `yaml:"password_policy"`
	TotpAlgorithm       string                 `yaml:"totp_algorithm"`
	MetricsAddress      string                 `yaml:"metrics_address"`
}

// accessLabel returns the title-cased key (drive -> Drive).
func accessLabel(key string) string {
	if key == "" {
		return key
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

// Subdomain returns the bare label for a service key.
func (d Deployment) Subdomain(service string) string {
	return d.subdomains[service]
}

// Host returns the fully-qualified hostname for a service subdomain key.
func (d Deployment) Host(service string) string {
	sub, ok := d.subdomains[service]
	if !ok {
		return ""
	}
	return sub + "." + d.Domain
}

// URL returns the public https URL for a service subdomain key.
func (d Deployment) URL(service string) string {
	host := d.Host(service)
	if host == "" {
		return ""
	}
	return "https://" + host
}

func (d Deployment) IsDev() bool {
	return strings.EqualFold(d.Name, "dev")
}

func (d *Deployment) InternalAccessURLs() map[string]string {
	if len(d.AccessURLs) == 0 {
		return nil
	}
	out := make(map[string]string, len(d.AccessURLs))
	for label, url := range d.AccessURLs {
		out[label] = url
	}
	for name := range d.ExternalServices {
		delete(out, accessLabel(name))
	}
	return out
}

// ApplySharedSelection propagates shared subdomains and services to all environments.
func (p *Project) ApplySharedSelection() {
	for name, d := range p.Environments {
		d.subdomains = p.Shared.Subdomains
		d.services = p.Shared.Services
		p.Environments[name] = d
	}
}

// resolve fills derived access URLs on a loaded environment.
func (d *Deployment) resolve() {
	if len(d.AccessURLs) == 0 && len(d.subdomains) > 0 {
		d.AccessURLs = make(map[string]string, len(d.subdomains)+len(d.ExternalServices))
		for key := range d.subdomains {
			if !d.subdomainEnabled(key) {
				continue
			}
			d.AccessURLs[accessLabel(key)] = d.URL(key)
		}
	}
	for name, svc := range d.ExternalServices {
		if svc.Subdomain == "" {
			continue
		}
		if d.AccessURLs == nil {
			d.AccessURLs = make(map[string]string)
		}
		d.AccessURLs[accessLabel(name)] = "https://" + svc.Subdomain + "." + d.Domain
	}
	d.resolveLLDAP()
}

// validateExternalServices checks required fields, uniqueness, and managed collisions.
func (d *Deployment) validateExternalServices() error {
	claimedSubdomains := map[string]string{}
	claimedLabels := map[string]string{}
	managedKeys := slices.Sorted(maps.Keys(d.subdomains))
	for _, name := range slices.Sorted(maps.Keys(d.ExternalServices)) {
		svc := d.ExternalServices[name]
		if svc.Subdomain == "" {
			return fmt.Errorf("external service %q: subdomain is required", name)
		}
		if svc.Upstream == "" {
			return fmt.Errorf("external service %q: upstream is required", name)
		}
		if prev, dup := claimedSubdomains[svc.Subdomain]; dup {
			return fmt.Errorf("external services %q and %q both claim subdomain %q", prev, name, svc.Subdomain)
		}
		claimedSubdomains[svc.Subdomain] = name
		label := accessLabel(name)
		if prev, dup := claimedLabels[label]; dup {
			return fmt.Errorf("external services %q and %q both claim access label %q", prev, name, label)
		}
		claimedLabels[label] = name
		for _, managed := range managedKeys {
			if d.subdomains[managed] == svc.Subdomain {
				return fmt.Errorf("external service %q: subdomain %q collides with managed service %q",
					name, svc.Subdomain, managed)
			}
			if accessLabel(managed) == label {
				return fmt.Errorf("external service %q: access label %q collides with managed service %q",
					name, label, managed)
			}
		}
	}
	return nil
}

var LLDAPContractGroups = []string{"admin", "family"}

// resolveLLDAP appends missing contract groups to the in-memory list.
func (d *Deployment) resolveLLDAP() {
	present := make(map[string]bool, len(d.LLDAP.Groups))
	for _, g := range d.LLDAP.Groups {
		present[g] = true
	}
	for _, g := range LLDAPContractGroups {
		if !present[g] {
			d.LLDAP.Groups = append(d.LLDAP.Groups, g)
			present[g] = true
		}
	}
}

// validateLLDAP enforces the directory requirements at load.
func (d *Deployment) validateLLDAP() error {
	declared := make(map[string]bool, len(d.LLDAP.Groups))
	for _, g := range d.LLDAP.Groups {
		// Group names render into bootstrap JSON and Authelia subjects.
		if err := validate.Token(g); err != nil {
			return fmt.Errorf("lldap group: %w", err)
		}
		declared[g] = true
	}
	seen := map[string]bool{}
	for _, u := range d.LLDAP.Users {
		if u.ID == "" {
			return fmt.Errorf("lldap user with empty id (email %q)", u.Email)
		}
		// IDs and emails render into unescaped bootstrap JSON.
		if err := validate.Token(u.ID); err != nil {
			return fmt.Errorf("lldap user id: %w", err)
		}
		if u.Email != "" {
			if err := validate.EmailShape(u.Email); err != nil {
				return fmt.Errorf("lldap user %q email: %w", u.ID, err)
			}
		}
		if u.DisplayName != "" {
			if err := validate.Label(u.DisplayName); err != nil {
				return fmt.Errorf("lldap user %q display_name: %w", u.ID, err)
			}
		}
		if u.Avatar != "" {
			if err := validate.PlainText(u.Avatar); err != nil {
				return fmt.Errorf("lldap user %q avatar: %w", u.ID, err)
			}
		}
		if u.Password != "" {
			// Dev-only plaintext credentials inside a quoted JSON value.
			if err := validate.EnvRefOrPlainText(u.Password); err != nil {
				return fmt.Errorf("lldap user %q password: %w", u.ID, err)
			}
		}
		if seen[u.ID] {
			return fmt.Errorf("lldap user %q declared twice", u.ID)
		}
		seen[u.ID] = true
		for _, g := range u.Groups {
			if !declared[g] {
				return fmt.Errorf("lldap user %q references undeclared group %q", u.ID, g)
			}
		}
	}
	return nil
}

// AdminCandidates returns users that belong to the admin group.
func (d *Deployment) AdminCandidates() []LLDAPUser {
	var out []LLDAPUser
	for _, u := range d.LLDAP.Users {
		for _, g := range u.Groups {
			if g == "admin" {
				out = append(out, u)
				break
			}
		}
	}
	return out
}

func (d *Deployment) AdminEmails() string {
	var out []string
	for _, u := range d.AdminCandidates() {
		if u.Email != "" {
			out = append(out, u.Email)
		}
	}
	return strings.Join(out, ",")
}

// SortedEnvironmentNames returns environment names in stable order.
func (p *Project) SortedEnvironmentNames() []string {
	names := make([]string, 0, len(p.Environments))
	for name := range p.Environments {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (m *Manager) loadConfigs(path string) (*Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read deploy config: %w", err)
	}

	var cfg Project
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse deploy config: %w", err)
	}

	cfg.Shared.resolveDefaults()

	if err := validateShared(&cfg.Shared); err != nil {
		return nil, fmt.Errorf("shared: %w", err)
	}

	for name, env := range cfg.Environments {
		if env.Name == "" {
			env.Name = name
		}
		env.subdomains = cfg.Shared.Subdomains
		env.services = cfg.Shared.Services
		env.resolve()
		if err := validateDeployment(name, &env); err != nil {
			return nil, fmt.Errorf("environment %q: %w", name, err)
		}
		if err := env.validateExternalServices(); err != nil {
			return nil, fmt.Errorf("environment %q: %w", name, err)
		}
		if err := env.validateLLDAP(); err != nil {
			return nil, fmt.Errorf("environment %q: %w", name, err)
		}
		cfg.Environments[name] = env
	}
	return &cfg, nil
}

// Load reads and validates the full project configuration.
func (m *Manager) Load(path string) (*Project, error) {
	return m.loadConfigs(path)
}

// GetConfig returns a single environment's configuration.
func (m *Manager) GetConfig(envName, configPath string) (*Deployment, error) {
	cfg, err := m.loadConfigs(configPath)
	if err != nil {
		return nil, err
	}

	envCfg, ok := cfg.Environments[envName]
	if !ok {
		return nil, ErrEnvNotInProject(envName)
	}
	return &envCfg, nil
}

// All loads every environment configuration from the given file.
func (m *Manager) All(configPath string) (*Project, error) {
	return m.loadConfigs(configPath)
}
