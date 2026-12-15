package project

import (
	"strconv"

	"github.com/dazedword/domus/internal/config"
)

// The presets below are the single home for per-knob defaults. They mirror
// the shipped sample project.yaml: dev loosens everything a local loopback
// allows; the hosting profile (homelab | vps) splits on the axis the wizard
// explained — hardware you own vs. a public box.

// devEnv is the always-generated local environment. Fixed synthetic users
// with plaintext creds: dev-only test identities, never deployed.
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

// hostingEnv builds the one chosen profile. Secrets are referenced, never
// written: the SOPS password placeholders match what deploy/ consumes.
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
			PostgresUser: s.ProjectSlug + "_admin",
			LLDAPURL:     "http://lldap:17170",
			Resources:    resources(s.tier()),
		},
		Provision: config.ProvisionConfig{HostAlias: provHost, GroupAlias: provGroup},
	}

	// Mail is optional; without a host no notifier, AFFiNE mailer, or
	// Seafile override is emitted — rather than an "smtp://:0" ghost.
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
			// The startup check probes the notification mailbox (the
			// SMTP identity, e.g. hello@), not the human admin:
			// delivery must work for whoever mail is sent through.
			// Falls back to the admin email when SMTP has no user.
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

	if homelab {
		d.TLS = "desec"
		d.LogLevel = "info"
		d.CaddyAdminEnabled = true // admin API is handy on a LAN you own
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

	// Backups only activate with a repository; an empty one leaves restic
	// disabled and schedules blank rather than failing at 3 AM.
	if s.ResticRepository != "" {
		d.Restic = config.ResticConfig{Enabled: true, Repository: s.ResticRepository}
		if homelab {
			d.Backup = config.BackupConfig{DailySchedule: "0 2 * * *", WeeklySchedule: "0 3 * * 0", LocalCopy: true}
		} else {
			d.Backup = config.BackupConfig{DailySchedule: "0 3 * * *", WeeklySchedule: "0 4 * * 0"}
		}
	}

	// DB/valkey/immich tuning scales with the resource tier — explicit in
	// the generated file, never defaulted by the loader.
	d.Compose.SharedBuffers, d.Compose.ValkeyMemory, d.Compose.ImmichNodeOptions = dbTuning(s.tier())
	return d
}

// tier buckets the resource presets by household size (expected users).
func (s Spec) tier() int {
	switch {
	case len(s.Users) <= 2:
		return 0 // small
	case len(s.Users) <= 6:
		return 1 // medium
	default:
		return 2 // large
	}
}

func dbTuning(tier int) (sharedBuffers, valkeyMemory, immichNodeOptions string) {
	switch tier {
	case 0:
		// The small postgres cap is sized so a full bootstrap (7 databases,
		// immich's pgvector/vchord migrations) fits in one cgroup: 128MB of
		// shared_buffers plus backend/maintenance headroom. The old
		// 64MB/384M pair OOM-killed postgres mid-migration on 3.7G boxes,
		// which is what turned a partial bootstrap into a restart cascade.
		// Immich's own requirement doc asks for >=2GB of RAM for postgres
		// under Docker limits on a dedicated machine; the shared family
		// stack starts at 1536M here and the deploy preflight (internal/
		// deploy/resources.go) names the shortfall on hosts under immich's
		// stated minimum, recommending immich_machine_learning: false.
		return "128MB", "256mb", "--max-old-space-size=768"
	case 1:
		return "128MB", "512mb", "--max-old-space-size=1024"
	default:
		return "256MB", "1gb", "--max-old-space-size=2048"
	}
}

// tierLimits is one service's docker-compose resource limits per tier.
type tierLimits struct {
	service string
	limits  [3]config.ServiceResource // indexed by tier: small, medium, large
}

// limitCatalog lists every service the compose templates look up in
// resources(). Adding a service here covers all tiers at once — an absent
// key renders no limits (valid, but an accident waiting to happen on a
// shared box), and init's whole job is to not leave accidents.
var limitCatalog = []tierLimits{
	{"caddy", [3]config.ServiceResource{{Memory: "128M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}, {Memory: "256M", CPUs: "0.5"}}},
	{"authelia", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}}},
	{"lldap", [3]config.ServiceResource{{Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}}},
	{"radicale", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}, {Memory: "128M", CPUs: "0.25"}}},
	{"postgres", [3]config.ServiceResource{{Memory: "1536M", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}, {Memory: "3G", CPUs: "2.0"}}},
	{"valkey", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.25"}, {Memory: "256M", CPUs: "0.25"}, {Memory: "512M", CPUs: "0.5"}}},
	{"immich-server", [3]config.ServiceResource{{Memory: "2G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}, {Memory: "4G", CPUs: "4.0"}}}, // small tier: immich's stated DB-under-limits posture, not a throughput budget
	{"immich-machine-learning", [3]config.ServiceResource{{Memory: "1G", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}}},
	{"seafile", [3]config.ServiceResource{{Memory: "1G", CPUs: "0.5"}, {Memory: "1536M", CPUs: "1.0"}, {Memory: "2G", CPUs: "1.5"}}},
	{"seafile-db", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"affine-migration", [3]config.ServiceResource{{Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"affine", [3]config.ServiceResource{{Memory: "1G", CPUs: "1.0"}, {Memory: "1G", CPUs: "1.0"}, {Memory: "2G", CPUs: "2.0"}}},
	{"firefly-app", [3]config.ServiceResource{{Memory: "512M", CPUs: "0.5"}, {Memory: "512M", CPUs: "0.5"}, {Memory: "1G", CPUs: "1.0"}}},
	{"firefly-cron", [3]config.ServiceResource{{Memory: "64M", CPUs: "0.1"}, {Memory: "64M", CPUs: "0.1"}, {Memory: "128M", CPUs: "0.25"}}},
	{"restic-scheduler", [3]config.ServiceResource{{Memory: "256M", CPUs: "0.25"}, {Memory: "256M", CPUs: "0.25"}, {Memory: "512M", CPUs: "0.5"}}},
}

// resources returns deploy.resources.limits entries for one tier. Out-of
// range tiers fall back to the largest, mirroring the tier() buckets' default.
func resources(tier int) map[string]*config.ServiceResource {
	last := len(limitCatalog[0].limits) - 1
	if tier < 0 || tier > last {
		tier = last
	}
	out := make(map[string]*config.ServiceResource, len(limitCatalog))
	for _, svc := range limitCatalog {
		limits := svc.limits // local copy: each entry gets its own address
		if len(limits) == 0 {
			continue
		}

		out[svc.service] = &limits[min(tier, len(limits)-1)]
	}
	return out
}
