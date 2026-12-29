package project

import (
	"strconv"

	"github.com/dazedword/domus/internal/config"
)

// devEnv builds the local environment with synthetic test identities.
func (s Spec) devEnv() config.Deployment {
	domain := devDomain
	return config.Deployment{
		Name:                                EnvDev,
		DisplayName:                         "development",
		EnvironmentLabel:                    "development",
		Domain:                              domain,
		TLS:                                 "internal",
		ACMEEmail:                           "dev@local",
		LogLevel:                            "debug",
		CaddyAdminEnabled:                   true,
		Realm:                               orDefault(s.Realm, defaultRealmName),
		AutheliaNotifierDisableStartupCheck: true,
		DebugFeatures:                       true,
		ImmichWorkers:                       1,
		SeafileHTTPPort:                     8000,
		SeafileDebug:                        true,
		AdminEmail:                          "admin@" + domain,
		SMTP: config.SMTPConfig{
			Host: "localhost", Port: 1025,
			User: "dev@example.com", From: "dev@example.com",
			Insecure: true,
		},
		Firefly: config.FireflyConfig{
			AppEnv: "local", AppDebug: true,
			MailFrom: "noreply@" + domain, MailEncryption: "null",
		},
		Restic: config.ResticConfig{Enabled: false},
		Backup: config.BackupConfig{},
		Authelia: config.AutheliaConfig{
			Notifier: config.AutheliaNotifierConfig{
				SMTPAddress: "smtp://mailpit:1025",
				Sender:      "no-reply@" + domain,
				Identifier:  "mail." + domain,
				Password:    "dev-mailpit",
			},
			DriveAPIBypass: false,
			AppPolicy:      "one_factor",
			PasswordPolicy: config.AutheliaPasswordPolicy{MinLength: 8},
			TotpAlgorithm:  "sha1",
			MetricsAddress: "tcp://:9959/metrics",
		},
		Affine: config.AffineConfig{
			SMTPHost: "mailpit", SMTPPort: 1025,
			SMTPSender:              "AFFiNE <dev@" + domain + ">",
			SMTPIgnoreTLS:           true,
			OIDCAllowPrivateNetwork: true,
		},
		LLDAP: config.LLDAPConfig{
			Groups: []string{"admin", "family"},
			Users: []config.LLDAPUser{
				{ID: "fc-admin", Email: "admin@" + domain, DisplayName: "Admin", Groups: []string{"admin"}, Password: "dev-admin-2026"},
				{ID: "parent1", Email: "parent1@" + domain, DisplayName: "Parent One", Groups: []string{"admin", "family"}, Password: "parent1dev"},
				{ID: "parent2", Email: "parent2@" + domain, DisplayName: "Parent Two", Groups: []string{"admin", "family"}, Password: "parent2dev"},
				{ID: "child", Email: "child@" + domain, DisplayName: "Child", Groups: []string{"family"}, Password: "childdev2026"},
			},
		},
		Compose: config.ComposeConfig{
			PostgresUser: orDefault(s.Base.Postgres.User, "postgres"),
			LLDAPURL:     "http://lldap:17170",
			Mailpit:      true,
		},
		AccessNote: "Uses self-signed TLS (tls internal). Make sure local DNS resolves (via hosts file or router config) for every service subdomain of " + domain + ".",
	}
}

// hostingEnv builds the chosen profile with SOPS secret references.
func (s Spec) hostingEnv(groups []string) config.Deployment {
	homelab := s.Hosting == HostingHomelab
	name := s.Hosting.EnvName()
	provHost, provGroup := s.provisionAliases()

	d := config.Deployment{
		Name:              name,
		DisplayName:       name,
		EnvironmentLabel:  name,
		Domain:            s.Domain,
		RemoteHost:        s.RemoteHost,
		RemoteUser:        s.RemoteUser,
		RemotePort:        s.remotePort(),
		RemoteDir:         s.remoteDir(),
		TLS:               "acme",
		ACMEEmail:         orDefault(s.AcmeEmail, s.AdminEmail),
		LogLevel:          "warn",
		CaddyAdminEnabled: false,
		Realm:             orDefault(s.Realm, defaultRealmName),
		DebugFeatures:     false,
		ImmichWorkers:     2,
		SeafileHTTPPort:   80,
		AdminEmail:        s.AdminEmail,
		SMTP: config.SMTPConfig{
			Host: s.SMTPHost, Port: s.SMTPPort,
			User: s.SMTPUser, From: s.SMTPUser,
		},
		Firefly: config.FireflyConfig{
			AppEnv: "production", MailFrom: orDefault(s.SMTPUser, s.AdminEmail), MailEncryption: "tls",
		},
		Authelia: config.AutheliaConfig{
			DriveAPIBypass:      true,
			FamilySubjectGroups: groups,
			AppPolicy:           "two_factor",
			PasswordPolicy: config.AutheliaPasswordPolicy{
				MinLength: 12, RequireUppercase: true, RequireLowercase: true, RequireSpecial: true,
			},
			TotpAlgorithm:  "sha256",
			MetricsAddress: "tcp://:9959/metrics",
		},
		LLDAP: config.LLDAPConfig{Groups: groups, Users: s.Users},
		Compose: config.ComposeConfig{
			PostgresUser: orDefault(s.PostgresUser, s.ProjectSlug+"_admin"),
			LLDAPURL:     "http://lldap:17170",
			Resources:    resources(s.tier(), s.Services),
		},
		Provision: config.ProvisionConfig{HostAlias: provHost, GroupAlias: provGroup},
	}

	// Omit mail configuration when no host is set.
	if s.SMTPHost != "" {
		identifier := "mail." + s.Domain
		affinePort := s.SMTPPort
		var affineName string
		if s.Hosting == HostingHomelab {
			identifier, affinePort, affineName = s.Domain, 465, s.Domain
		}
		d.Authelia.Notifier = config.AutheliaNotifierConfig{
			SMTPAddress: "smtp://" + s.SMTPHost + ":" + strconv.Itoa(s.SMTPPort),
			Username:    s.SMTPUser,
			Sender:      s.SMTPUser,
			Identifier:  identifier,
			Password:    `{{ env "SMTP_PASSWORD" }}`,
			// Probe the sender mailbox, falling back to the admin email.
			StartupCheckAddress: orDefault(s.SMTPUser, s.AdminEmail),
		}
		d.Affine = config.AffineConfig{
			SMTPName: affineName, SMTPHost: s.SMTPHost, SMTPPort: affinePort,
			SMTPUsername: s.SMTPUser, SMTPPassword: "__SMTP_PASSWORD__",
			SMTPSender: "AFFiNE <" + s.SMTPUser + ">",
		}
		d.Compose.SeafileSMTPOverride = true
		d.Compose.SeafileSMTPHost = s.SMTPHost
		d.Compose.SeafileSMTPPort = s.SMTPPort
		d.Compose.SeafileSMTPUser = s.SMTPUser
	}

	s.SeafileSMTP.apply(&d.Compose)

	if homelab {
		d.TLS = "desec"
		d.LogLevel = "info"
		d.CaddyAdminEnabled = true
		d.ImmichWorkers = 1
		d.Authelia.AppPolicy = "one_factor"
		d.Authelia.PasswordPolicy = config.AutheliaPasswordPolicy{MinLength: 8, RequireUppercase: true, RequireLowercase: true}
		d.Authelia.MetricsAddress = "tcp://0.0.0.0:9959"
		d.Affine.OIDCAllowPrivateNetwork = true
		d.Compose.CaddyDesec = true
		d.Compose.Avatars = true
		d.Compose.LocalBackup = true
		d.Compose.LocalBackupMount = orDefault(s.LocalBackupMount, defaultLocalBackupMount)
		d.AccessNote = "DNS managed via deSEC (DNS-01 challenge). Certificates provisioned automatically."
	} else {
		d.AccessNote = "Ensure DNS records point " + s.Domain + " and all service subdomains to your server IP."
	}

	// Enable backups only when a repository is configured.
	if s.ResticRepository != "" {
		d.Restic = config.ResticConfig{Enabled: true, Repository: s.ResticRepository}
		if homelab {
			d.Backup = config.BackupConfig{DailySchedule: "0 2 * * *", WeeklySchedule: "0 3 * * 0", LocalCopy: true}
		} else {
			d.Backup = config.BackupConfig{DailySchedule: "0 3 * * *", WeeklySchedule: "0 4 * * 0"}
		}
	}

	// Tier-derived database, cache, and Node tuning.
	d.Compose.SharedBuffers, d.Compose.ValkeyMemory, d.Compose.ImmichNodeOptions = dbTuning(s.tier())
	return d
}

// tier returns the resource tier for household size.
func (s Spec) tier() int {
	return tierForUsers(len(s.Users))
}

func dbTuning(tier int) (sharedBuffers, valkeyMemory, immichNodeOptions string) {
	switch tier {
	case 0:
		// Sized for a full bootstrap in one cgroup.
		return "128MB", "256mb", "--max-old-space-size=768"
	case 1:
		return "128MB", "512mb", "--max-old-space-size=1024"
	default:
		return "256MB", "1gb", "--max-old-space-size=2048"
	}
}

// tierLimits is one service's limits per tier.
type tierLimits struct {
	service string
	limits  [3]config.ServiceResource // indexed by tier: small, medium, large
}

// limitCatalog lists limits for every compose service by tier.
var limitCatalog = []tierLimits{
	{"caddy", [3]config.ServiceResource{{Memory: "128M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}}},
	{"authelia", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}}},
	{"lldap", [3]config.ServiceResource{{Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}}},
	{"radicale", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}}},
	{"postgres", [3]config.ServiceResource{{Memory: "1536M", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}, {Memory: "3G", CPUs: "2.0"}}},
	{"valkey", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.25"}, {Memory: "256M", CPUs: "0.25"}, {Memory: "512M", CPUs: "0.5"}}},
	{"immich-server", [3]config.ServiceResource{{Memory: "2G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}, {Memory: "4G", CPUs: "4.0"}}},
	{"immich-machine-learning", [3]config.ServiceResource{{Memory: "1G", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}}},
	{"seafile", [3]config.ServiceResource{{Memory: "1G", CPUs: "0.5"}, {Memory: "1536M", CPUs: "1.0"}, {Memory: "2G", CPUs: "1.5"}}},
	{"seafile-db", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"affine-migration", [3]config.ServiceResource{{Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"affine", [3]config.ServiceResource{{Memory: "1G", CPUs: "1.0"}, {Memory: "1G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}}},
	{"firefly-app", [3]config.ServiceResource{{Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"firefly-cron", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.1"}, {Memory: "64M", CPUs: "0.1"}, {Memory: "128M", CPUs: "0.25"}}},
	{"kitchenowl-back", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}}},
	{"kitchenowl-web", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.1"}, {Memory: "64M", CPUs: "0.1"}, {Memory: "64M", CPUs: "0.1"}}},
	{"vaultwarden", [3]config.ServiceResource{{Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"restic-scheduler", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.25"}, {Memory: "256M", CPUs: "0.25"}, {Memory: "512M", CPUs: "0.5"}}},
}

// resources returns limits for the active containers at one tier.
func resources(tier int, services map[string]bool) map[string]*config.ServiceResource {
	last := len(limitCatalog[0].limits) - 1
	if tier < 0 || tier > last {
		tier = last
	}
	active := make(map[string]bool)
	for _, id := range ActiveServices(services) {
		if entry, ok := EntryByID(id); ok {
			for _, container := range entry.Containers {
				active[container] = true
			}
		}
	}
	catalogOwned := make(map[string]bool)
	for _, entry := range Catalog {
		for _, container := range entry.Containers {
			catalogOwned[container] = true
		}
	}
	out := make(map[string]*config.ServiceResource, len(limitCatalog))
	for _, svc := range limitCatalog {
		if catalogOwned[svc.service] && !active[svc.service] {
			continue
		}
		limits := svc.limits
		if len(limits) == 0 {
			continue
		}

		out[svc.service] = &limits[min(tier, len(limits)-1)]
	}
	return out
}
