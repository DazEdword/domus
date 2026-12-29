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
	assert.True(t, cfg.Enabled(ServicePasswords), "passwords ships enabled like every other app")
}

func TestPreSwitchProjectTakesCanonicalHostnames(t *testing.T) {
	path := writeTestConfig(t, `shared:
  subdomains:
    auth: auth
    drive: files
environments:
  dev:
    name: dev
    domain: dev.test
`)

	cfg, err := (&Manager{}).GetConfig("dev", path)
	require.NoError(t, err)
	assert.Equal(t, "passwords.dev.test", cfg.Host("passwords"), "the upgrade fills the canonical vault label")
	assert.Equal(t, "https://passwords.dev.test", cfg.AccessURLs["Passwords"], "the filled hostname is a promise")
	assert.Equal(t, "files.dev.test", cfg.Host("drive"), "a declared label is kept")
	assert.Equal(t, "calendar", cfg.Subdomain("calendar"), "every enabled app's label rides the same rule")

	path = writeTestConfig(t, `shared:
  services:
    passwords: false
  subdomains:
    auth: auth
environments:
  dev:
    name: dev
    domain: dev.test
`)
	cfg, err = (&Manager{}).GetConfig("dev", path)
	require.NoError(t, err)
	assert.Empty(t, cfg.Subdomain("passwords"), "a disabled service gets no hostname")
	_, promised := cfg.AccessURLs["Passwords"]
	assert.False(t, promised)
}

func TestPasswordsDisabledDropsHostname(t *testing.T) {
	path := writeTestConfig(t, `shared:
  services:
    passwords: false
  subdomains:
    auth: auth
    passwords: passwords
environments:
  dev:
    name: dev
    domain: dev.test
`)

	cfg, err := (&Manager{}).GetConfig("dev", path)
	require.NoError(t, err)
	assert.False(t, cfg.Enabled(ServicePasswords))
	_, hasPasswords := cfg.AccessURLs["Passwords"]
	assert.False(t, hasPasswords, "a disabled vault's hostname is not a promise")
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

func TestDeclaredDefaultEffectiveAreDistinctQuestions(t *testing.T) {
	off := map[string]bool{ServicePasswords: false}
	on := map[string]bool{ServicePasswords: true}
	none := map[string]bool{ServiceDrive: false}

	assert.False(t, ServiceDeclared(none, ServicePasswords), "absence is no opinion, not an answer")
	assert.True(t, ServiceDeclared(off, ServicePasswords))
	assert.True(t, ServiceDeclared(on, ServicePasswords))

	assert.True(t, ServiceDefaultOn(ServicePasswords))
	assert.True(t, ServiceDefaultOn("caddy"), "non-selectable ids always run")
	assert.True(t, ServiceDefaultOn("bogus"), "unknown ids are nobody to toggle: always on")

	assert.False(t, ServiceEnabled(off, ServicePasswords), "declared false is the operator's answer")
	assert.True(t, ServiceEnabled(on, ServicePasswords), "declared true is an explicit no-op")
	assert.True(t, ServiceEnabled(none, ServicePasswords), "undeclared takes the default")

	assert.Equal(t, []string{"calendar", "contacts"}, ServiceSubdomains(ServiceCalendar))
	assert.Nil(t, ServiceSubdomains("caddy"), "services outside the table own nothing")
}

// A nil deployment is "no config loaded": the full stack, so call sites stop
// spelling out cfg == nil ||.
func TestNilDeploymentEnabledIsFullStack(t *testing.T) {
	var d *Deployment
	assert.True(t, d.Enabled(ServicePhotos))
	assert.True(t, d.Enabled(ServicePasswords))
}

func TestSelectableVocabularyOrder(t *testing.T) {
	assert.Equal(t, []string{"accounting", "calendar", "drive", "passwords", "photos", "shopping", "wiki"}, SelectableServices())
}
