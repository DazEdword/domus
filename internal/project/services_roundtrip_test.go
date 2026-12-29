package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

func TestNewAnswersPrefillsServicesFromExisting(t *testing.T) {
	existing := &config.Project{Shared: config.Shared{
		Branding: config.Branding{ProjectSlug: "fam", ProjectName: "Fam"},
		Services: map[string]bool{"photos": false},
	}}

	a := NewAnswers(existing)
	assert.False(t, a.ServiceOn(config.ServicePhotos))
	assert.True(t, a.ServiceOn(config.ServiceDrive), "unlisted services stay enabled")
	assert.True(t, a.ServiceOn(config.ServicePasswords), "passwords is unlisted and ships enabled")

	// SetService ignores non-selectable ids.
	before := len(a.Services)
	a.SetService("caddy", false)
	a.SetService("nonexistent", false)
	assert.Len(t, a.Services, before, "no rows added for unselectable ids")
	assert.True(t, a.ServiceOn("caddy"), "locked rows always read as on")
	a.SetService(config.ServiceWiki, false)
	assert.False(t, a.ServiceOn(config.ServiceWiki))
}

// servicesForSpec writes only the deviations from the all-on default: a key
// per app the family switched off, nothing for the ones that ship enabled.
func TestServicesForSpecWritesOnlyDisabledKeys(t *testing.T) {
	a := NewAnswers(&config.Project{})
	assert.Nil(t, a.servicesForSpec(), "the all-on default keeps the file at the pre-selection shape")

	a.SetService(config.ServicePhotos, false)
	assert.Equal(t, map[string]bool{"photos": false}, a.servicesForSpec())

	// passwords takes the same rule as every other app: off writes a key,
	// back on removes it.
	a = NewAnswers(&config.Project{})
	a.SetService(config.ServicePasswords, false)
	assert.Equal(t, map[string]bool{"passwords": false}, a.servicesForSpec())

	a = NewAnswers(&config.Project{Shared: config.Shared{
		Services: map[string]bool{config.ServicePasswords: false},
	}})
	assert.Equal(t, map[string]bool{"passwords": false}, a.servicesForSpec())
	a.SetService(config.ServicePasswords, true)
	assert.Nil(t, a.servicesForSpec(), "switching it back on leaves no stale false behind")

	a = NewAnswers(&config.Project{Shared: config.Shared{
		Services: map[string]bool{config.ServicePasswords: false},
	}})
	a.SetService(config.ServicePhotos, false)
	assert.Equal(t, map[string]bool{"passwords": false, "photos": false}, a.servicesForSpec())
}

func TestSpecRoundTripsServicesThroughYAML(t *testing.T) {
	s := testSpec(HostingHomelab)
	s.Services = map[string]bool{"drive": false, "shopping": false}

	proj, data := loadGenerated(t, s)
	require.Contains(t, string(data), "services:")
	assert.Equal(t, map[string]bool{"drive": false, "shopping": false}, proj.Shared.Services)
	for _, env := range []string{EnvDev, EnvHomelab} {
		cfg := proj.Environments[env]
		assert.False(t, cfg.Enabled(config.ServiceDrive), "the switch is shared: %s loses drive too", env)
		assert.True(t, cfg.Enabled(config.ServiceWiki))
	}
}

func TestSpecValidateRejectsUnselectableServices(t *testing.T) {
	s := testSpec(HostingHomelab)
	s.Services = map[string]bool{"postgres": false}
	require.ErrorContains(t, s.Validate(), "not selectable")

	s.Services = map[string]bool{"drive": false}
	require.NoError(t, s.Validate())
}

func TestSummaryCarriesServicesLine(t *testing.T) {
	a := NewAnswers(&config.Project{})
	assert.Contains(t, a.Summary(), "services:   all enabled\n")

	a.SetService(config.ServiceWiki, false)
	a.SetService(config.ServicePhotos, false)
	summary := a.Summary()
	require.Contains(t, summary, "services:")
	line, _, _ := strings.Cut(strings.TrimPrefix(summary[strings.Index(summary, "services:"):], "services:"), "\n")
	assert.Contains(t, line, "wiki")
	assert.Contains(t, line, "photos")
	assert.NotContains(t, line, "drive")
}

func TestRegenerationPreservesPostgresUser(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.yaml")
	base, err := testSpec(HostingHomelab).YAML()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(basePath, base, 0o600))

	existing, err := (&config.Manager{}).Load(basePath)
	require.NoError(t, err)
	home := existing.Environments[EnvHomelab]
	home.Compose.PostgresUser = "fc_admin"
	existing.Environments[EnvHomelab] = home

	answers := NewAnswers(existing)
	answers.ApplySource(existing)
	regenerated, err := answers.ToSpec(existing.Shared).YAML()
	require.NoError(t, err)

	assert.Contains(t, string(regenerated), "postgres_user: fc_admin")
}

func TestRegenerationPreservesSourceUserAvatar(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.yaml")
	base, err := testSpec(HostingHomelab).YAML()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(basePath, base, 0o600))

	existing, err := (&config.Manager{}).Load(basePath)
	require.NoError(t, err)
	home := existing.Environments[EnvHomelab]
	home.LLDAP.Users[0].Avatar = "admin.png"
	existing.Environments[EnvHomelab] = home

	answers := NewAnswers(existing)
	answers.ApplySource(existing)
	regenerated, err := answers.ToSpec(existing.Shared).YAML()
	require.NoError(t, err)

	assert.Contains(t, string(regenerated), "avatar: admin.png")
}

func TestRegenerationPreservesDevUsers(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.yaml")
	base, err := testSpec(HostingHomelab).YAML()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(basePath, base, 0o600))

	existing, err := (&config.Manager{}).Load(basePath)
	require.NoError(t, err)
	dev := existing.Environments[EnvDev]
	dev.LLDAP.Users = append(dev.LLDAP.Users, config.LLDAPUser{
		ID: "playwright-bot", Email: "playwright-bot@dev.home", DisplayName: "Playwright Bot",
		Groups: []string{"family"}, Password: "pw-bot-dev-2026", Avatar: "bot.png",
	})
	existing.Environments[EnvDev] = dev

	answers := NewAnswers(existing)
	answers.ApplySource(existing)
	regenerated, err := answers.ToSpec(existing.Shared).YAML()
	require.NoError(t, err)

	assert.Contains(t, string(regenerated), "id: playwright-bot")
	assert.Contains(t, string(regenerated), "password: pw-bot-dev-2026")
	assert.Contains(t, string(regenerated), "avatar: bot.png")
}

func TestRegenerationPreservesSeafileSMTP(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.yaml")
	base, err := testSpec(HostingHomelab).YAML()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(basePath, base, 0o600))

	existing, err := (&config.Manager{}).Load(basePath)
	require.NoError(t, err)

	dev := existing.Environments[EnvDev]
	dev.Compose.SeafileSMTPOverride = true
	dev.Compose.SeafileSMTPHost = "mailpit"
	dev.Compose.SeafileSMTPPort = 1025
	dev.Compose.SeafileSMTPUser = "dev@dev.home"
	dev.Compose.SeafileSMTPInsecure = true
	existing.Environments[EnvDev] = dev

	home := existing.Environments[EnvHomelab]
	home.Compose.SeafileSMTPOverride = true
	home.Compose.SeafileSMTPHost = "localhost"
	home.Compose.SeafileSMTPPort = 1025
	home.Compose.SeafileSMTPUser = "admin@gottabegarabi.com"
	home.Compose.SeafileSMTPInsecure = true
	existing.Environments[EnvHomelab] = home

	answers := NewAnswers(existing)
	answers.ApplySource(existing)
	regenerated, err := answers.ToSpec(existing.Shared).YAML()
	require.NoError(t, err)

	regeneratedPath := filepath.Join(dir, "regenerated.yaml")
	require.NoError(t, os.WriteFile(regeneratedPath, regenerated, 0o600))
	out, err := (&config.Manager{}).Load(regeneratedPath)
	require.NoError(t, err)

	outDev := out.Environments[EnvDev].Compose
	assert.True(t, outDev.SeafileSMTPOverride)
	assert.Equal(t, "mailpit", outDev.SeafileSMTPHost)
	assert.Equal(t, 1025, outDev.SeafileSMTPPort)
	assert.Equal(t, "dev@dev.home", outDev.SeafileSMTPUser)
	assert.True(t, outDev.SeafileSMTPInsecure)

	outHome := out.Environments[EnvHomelab].Compose
	assert.True(t, outHome.SeafileSMTPOverride)
	assert.Equal(t, "localhost", outHome.SeafileSMTPHost)
	assert.Equal(t, 1025, outHome.SeafileSMTPPort)
	assert.Equal(t, "admin@gottabegarabi.com", outHome.SeafileSMTPUser)
	assert.True(t, outHome.SeafileSMTPInsecure)
	assert.Equal(t, "smtp.example.org", out.Environments[EnvHomelab].SMTP.Host, "relay config stays separate")
}

func TestRegenerationPreservesProvisionAliases(t *testing.T) {
	cases := []struct {
		name    string
		hosting Hosting
	}{
		{"homelab", HostingHomelab},
		{"vps", HostingVPS},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			basePath := filepath.Join(dir, "base.yaml")
			base, err := testSpec(tc.hosting).YAML()
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(basePath, base, 0o600))

			existing, err := (&config.Manager{}).Load(basePath)
			require.NoError(t, err)
			envName := tc.hosting.EnvName()
			env := existing.Environments[envName]
			env.Provision.HostAlias = "legacy-host"
			env.Provision.GroupAlias = "legacy_servers"
			existing.Environments[envName] = env

			answers := NewAnswers(existing)
			answers.ApplySource(existing)
			regenerated, err := answers.ToSpec(existing.Shared).YAML()
			require.NoError(t, err)

			assert.Contains(t, string(regenerated), "host_alias: legacy-host")
			assert.Contains(t, string(regenerated), "group_alias: legacy_servers")
		})
	}
}

// Regeneration preserves hand-maintained external_services per environment.
func TestRegenerationPreservesExternalServices(t *testing.T) {
	cases := []struct {
		name    string
		hosting Hosting
	}{
		{"homelab", HostingHomelab},
		{"vps", HostingVPS},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			basePath := filepath.Join(dir, "base.yaml")
			base, err := testSpec(tc.hosting).YAML()
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(basePath, base, 0o600))

			existing, err := (&config.Manager{}).Load(basePath)
			require.NoError(t, err)

			devExt := map[string]config.ExternalService{
				"sample": {Subdomain: "sample", Upstream: "sample-nginx:5999", Description: "dev api"},
			}
			hostExt := map[string]config.ExternalService{
				"jellyfin": {Subdomain: "media", Upstream: "jellyfin:8096", Description: "living-room media"},
			}
			dev := existing.Environments[EnvDev]
			dev.ExternalServices = devExt
			existing.Environments[EnvDev] = dev
			envName := tc.hosting.EnvName()
			host := existing.Environments[envName]
			host.ExternalServices = hostExt
			existing.Environments[envName] = host

			answers := NewAnswers(existing)
			answers.ApplySource(existing)
			answers.SetService(config.ServicePhotos, false)

			regenerated, err := answers.ToSpec(existing.Shared).YAML()
			require.NoError(t, err)
			outPath := filepath.Join(dir, "project.yaml")
			require.NoError(t, os.WriteFile(outPath, regenerated, 0o600))
			got, err := (&config.Manager{}).Load(outPath)
			require.NoError(t, err)

			assert.Equal(t, devExt, got.Environments[EnvDev].ExternalServices)
			assert.Equal(t, hostExt, got.Environments[envName].ExternalServices)
			assert.FileExists(t, outPath)
		})
	}
}
