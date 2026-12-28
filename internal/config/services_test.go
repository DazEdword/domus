package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServicesAbsentMeansAllEnabled(t *testing.T) {
	path := writeTestConfig(t, `shared:
  subdomains:
    auth: auth
    photos: photos
environments:
  dev:
    name: dev
    domain: dev.test
`)

	cfg, err := (&Manager{}).GetConfig("dev", path)
	require.NoError(t, err)
	assert.True(t, cfg.Enabled(ServicePhotos), "a project predating the switch runs the full stack")
	assert.True(t, cfg.Enabled(ServiceDrive))
}

func TestServicesSelectionInjectedPerDeployment(t *testing.T) {
	path := writeTestConfig(t, `shared:
  services:
    photos: false
    wiki: true
  subdomains:
    auth: auth
    photos: photos
    wiki: wiki
    drive: drive
environments:
  homelab:
    name: homelab
    domain: cloud.test
`)

	cfg, err := (&Manager{}).GetConfig("homelab", path)
	require.NoError(t, err)

	assert.False(t, cfg.Enabled(ServicePhotos))
	assert.True(t, cfg.Enabled(ServiceWiki), "an explicit true is a legal no-op")
	assert.True(t, cfg.Enabled(ServiceDrive), "absent keys stay enabled")
}

func TestDisabledServicesDropAccessURLs(t *testing.T) {
	path := writeTestConfig(t, `shared:
  services:
    photos: false
    calendar: false
  subdomains:
    auth: auth
    calendar: calendar
    contacts: contacts
    photos: photos
    drive: drive
environments:
  dev:
    name: dev
    domain: dev.test
`)

	cfg, err := (&Manager{}).GetConfig("dev", path)
	require.NoError(t, err)

	_, hasPhotos := cfg.AccessURLs["Photos"]
	assert.False(t, hasPhotos, "a disabled service's hostname is not a promise")
	_, hasCalendar := cfg.AccessURLs["Calendar"]
	_, hasContacts := cfg.AccessURLs["Contacts"]
	assert.False(t, hasCalendar && hasContacts, "one calendar switch owns both labels")
	assert.NotEmpty(t, cfg.AccessURLs["Auth"], "auth belongs to mandatory authelia, never a switch")
	assert.NotEmpty(t, cfg.AccessURLs["Drive"])
}

func TestServiceSelectionValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown id", "nonsense: false", "unknown service"},
		{"mandatory off", "caddy: false", "mandatory"},
		{"mandatory on", "authelia: true", "mandatory"},
		{"infra not stored", "postgres: false", "unknown service"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTestConfig(t, "shared:\n  services:\n    "+tc.yaml+`
  subdomains:
    auth: auth
environments:
  dev:
    name: dev
    domain: dev.test
`)
			_, err := (&Manager{}).GetConfig("dev", path)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestServiceSelectionShapeRules(t *testing.T) {
	// Invalid keys fail the sharedSchema rule before vocabulary validation.
	path := writeTestConfig(t, `shared:
  services:
    "two\nlines": false
  subdomains:
    auth: auth
environments:
  dev:
    name: dev
    domain: dev.test
`)
	_, err := (&Manager{}).GetConfig("dev", path)
	require.Error(t, err)
}

func TestSharedEnabledReadsTheSelection(t *testing.T) {
	s := Shared{Services: map[string]bool{ServiceDrive: false}}
	assert.False(t, s.Enabled(ServiceDrive))
	assert.True(t, s.Enabled(ServiceWiki))
	assert.True(t, Shared{}.Enabled(ServicePhotos))
}

func TestSelectableVocabularyOrder(t *testing.T) {
	assert.Equal(t, []string{"accounting", "calendar", "drive", "photos", "shopping", "wiki"}, SelectableServices())
}
