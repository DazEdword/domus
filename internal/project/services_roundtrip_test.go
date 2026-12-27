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

	// SetService ignores non-selectable ids.
	before := len(a.Services)
	a.SetService("caddy", false)
	a.SetService("nonexistent", false)
	assert.Len(t, a.Services, before, "no rows added for unselectable ids")
	assert.True(t, a.ServiceOn("caddy"), "locked rows always read as on")
	a.SetService(config.ServiceWiki, false)
	assert.False(t, a.ServiceOn(config.ServiceWiki))
}

func TestServicesForSpecWritesOnlyDisabledKeys(t *testing.T) {
	a := NewAnswers(&config.Project{})
	assert.Nil(t, a.servicesForSpec(), "the all-on default keeps the file at the pre-selection shape")

	a.SetService(config.ServicePhotos, false)
	off := a.servicesForSpec()
	assert.Equal(t, map[string]bool{"photos": false}, off)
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
