package project

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

// TestCatalogMatchesConfigVocabulary guards catalog/config vocabulary drift.
func TestCatalogMatchesConfigVocabulary(t *testing.T) {
	var apps, required []string
	for _, e := range Catalog {
		switch e.Kind {
		case EntryApp:
			apps = append(apps, e.ID)
		case EntryRequired:
			required = append(required, e.ID)
		}
	}
	slices.Sort(apps)
	assert.Equal(t, config.SelectableServices(), apps)
	assert.ElementsMatch(t, config.MandatoryServices(), required)
}

func TestCatalogSubdomainOwnership(t *testing.T) {
	// Ownership lives in the config policy table; every non-auth canonical
	// hostname key must have exactly one owning selectable entry.
	owned := map[string]int{}
	for _, e := range Catalog {
		if !e.Selectable() {
			continue
		}
		for _, key := range config.ServiceSubdomains(e.ID) {
			owned[key]++
		}
	}
	for _, key := range canonicalServices {
		if key == "auth" {
			assert.Zero(t, owned[key], "auth belongs to mandatory authelia")
			continue
		}
		require.Equal(t, 1, owned[key], "subdomain %q must have exactly one owning entry", key)
	}
}

func TestEntryByID(t *testing.T) {
	drive, ok := EntryByID(config.ServiceDrive)
	require.True(t, ok)
	assert.Equal(t, []string{"valkey", "seafile-db"}, drive.Needs)
	assert.True(t, drive.Selectable())

	caddy, ok := EntryByID("caddy")
	require.True(t, ok)
	assert.False(t, caddy.Selectable())

	_, ok = EntryByID("nonexistent")
	assert.False(t, ok)
}

func TestEnabledServicesDefaultsToFullStack(t *testing.T) {
	all := EnabledServices(nil)
	require.Len(t, all, len(config.SelectableServices()))
	for id, on := range all {
		assert.Truef(t, on, "%s: absence means enabled", id)
	}

	off := EnabledServices(map[string]bool{"photos": false, "bogus": false})
	assert.False(t, off["photos"])
	assert.Len(t, off, len(config.SelectableServices()), "unknown keys are dropped, not adopted")
}

// Passwords ships enabled with the rest of the stack; only an explicit false
// takes the vault out.
func TestPasswordsServiceFollowsTheStackDefault(t *testing.T) {
	assert.Contains(t, ActiveServices(nil), config.ServicePasswords)
	assert.NotContains(t, ActiveServices(map[string]bool{config.ServicePasswords: false}), config.ServicePasswords)
}

func TestActiveServicesImplication(t *testing.T) {
	cases := []struct {
		name   string
		sel    map[string]bool
		expect []string
	}{
		{
			name:   "full stack",
			sel:    nil,
			expect: []string{"caddy", "authelia", "lldap", "postgres", "valkey", "seafile-db", "calendar", "photos", "drive", "wiki", "accounting", "shopping", "passwords"},
		},
		{
			// Postgres rides on mandatory services; valkey/MariaDB on apps.
			name:   "identity and directory only",
			sel:    map[string]bool{"calendar": false, "photos": false, "drive": false, "wiki": false, "accounting": false, "shopping": false, "passwords": false},
			expect: []string{"caddy", "authelia", "lldap", "postgres"},
		},
		{
			name:   "shopping keeps postgres only",
			sel:    map[string]bool{"photos": false, "drive": false, "wiki": false, "accounting": false, "calendar": false, "passwords": false},
			expect: []string{"caddy", "authelia", "lldap", "postgres", "shopping"},
		},
		{
			name:   "drive drags its own mariadb",
			sel:    map[string]bool{"photos": false, "wiki": false, "accounting": false, "shopping": false, "calendar": false, "passwords": false},
			expect: []string{"caddy", "authelia", "lldap", "postgres", "valkey", "seafile-db", "drive"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expect, ActiveServices(tc.sel))
		})
	}
}
