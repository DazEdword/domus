package stages

import (
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findReq(reqs []Requirement, key string) (Requirement, bool) {
	for _, req := range reqs {
		if req.Key == key {
			return req, true
		}
	}
	return Requirement{}, false
}

func TestRequiredSecretsConditions(t *testing.T) {
	cases := []struct {
		name     string
		cfg      config.Deployment
		key      string
		required bool
	}{
		{"mailpit beats smtp host", config.Deployment{
			SMTP:    config.SMTPConfig{Host: "smtp.internal"},
			Compose: config.ComposeConfig{Mailpit: true},
		}, "SMTP_PASSWORD", false},
		{"real relay requires password", config.Deployment{
			SMTP: config.SMTPConfig{Host: "smtp.example"},
		}, "SMTP_PASSWORD", true},
		{"no relay no password", config.Deployment{}, "SMTP_PASSWORD", false},
		{"desec profile requires token", config.Deployment{
			Compose: config.ComposeConfig{CaddyDesec: true},
		}, "DESEC_TOKEN", true},
		{"vps profile skips token", config.Deployment{
			SMTP: config.SMTPConfig{Host: "smtp.example"},
		}, "DESEC_TOKEN", false},
		{"b2 repo requires credentials", config.Deployment{
			Restic: config.ResticConfig{Repository: "b2://bucket/path"},
		}, "B2_ACCOUNT_KEY", true},
		{"other repo skips credentials", config.Deployment{
			Restic: config.ResticConfig{Repository: "s3://bucket/path"},
		}, "B2_ACCOUNT_KEY", false},
		{"local repo skips credentials", config.Deployment{
			Restic: config.ResticConfig{Repository: "/srv/restic"},
		}, "B2_ACCOUNT_ID", false},
		{"ordinary key always required", config.Deployment{}, "POSTGRES_PASSWORD", true},
		{"default key always required", config.Deployment{}, "GRAFANA_ADMIN_USER", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, found := findReq(RequiredSecrets(&tc.cfg), tc.key)
			assert.Equal(t, tc.required, found)
		})
	}
}

// The rules derive from configuration, never from the environment's
// name: an environment called "dev" without the Mailpit toggle still
// requires SMTP_PASSWORD, and one called "staging" with it still does
// not. This is the regression test for that decision.
func TestConditionsKeyOnConfigNotNames(t *testing.T) {
	named := config.Deployment{Name: "dev", Compose: config.ComposeConfig{Mailpit: true},
		SMTP: config.SMTPConfig{Host: "smtp.test"}}
	_, found := findReq(RequiredSecrets(&named), "SMTP_PASSWORD")
	assert.False(t, found, "mailpit means mailpit, regardless of name")

	plain := config.Deployment{Name: "dev"}
	_, found = findReq(RequiredSecrets(&plain), "SMTP_PASSWORD")
	assert.False(t, found)

	misnamed := config.Deployment{Name: "homelab", Compose: config.ComposeConfig{CaddyDesec: true}}
	_, found = findReq(RequiredSecrets(&misnamed), "DESEC_TOKEN")
	assert.True(t, found)
}

func TestSchemaCoverageDriftGuards(t *testing.T) {
	schema := schemaKeys()
	reqs := SecretRequirements()
	require.Len(t, reqs, len(schema), "every schema key is listed exactly once")

	for _, key := range schema {
		_, found := findReq(reqs, key)
		assert.True(t, found, "schema key %q missing from the requirements list", key)
	}
	// The reverse direction too: an override naming a renamed/vanished
	// field would otherwise rot silently.
	for _, req := range overrides {
		_, inSchema := findReq(reqs, req.Key)
		assert.True(t, inSchema, "override %q is not a schema key — stale table row", req.Key)
	}
}

func TestSeedsMatchHistoricalKnowledge(t *testing.T) {
	reqs := SecretRequirements()

	pins := map[string]struct {
		seed    SeedKind
		def     string
		purpose bool
	}{
		"AUTHELIA_OIDC_KEY":      {SeedRSAKey, "", false},
		"GRAFANA_ADMIN_USER":     {SeedDefault, "admin", false},
		"IMMICH_OIDC_SECRET":     {SeedLongSecret, "", false},
		"SEAFILE_OIDC_SECRET":    {SeedLongSecret, "", false},
		"AFFINE_OIDC_SECRET":     {SeedLongSecret, "", false},
		"KITCHENOWL_OIDC_SECRET": {SeedLongSecret, "", false},
		"DESEC_TOKEN":            {SeedUserSupplied, "", true},
		"SMTP_PASSWORD":          {SeedUserSupplied, "", true},
		"B2_ACCOUNT_ID":          {SeedUserSupplied, "", true},
		"B2_ACCOUNT_KEY":         {SeedUserSupplied, "", true},
	}

	for key, want := range pins {
		req, found := findReq(reqs, key)
		require.True(t, found, key)
		assert.Equal(t, want.seed, req.Seed, key)
		assert.Equal(t, want.def, req.Default, key)
		if want.purpose {
			assert.NotEmpty(t, req.Purpose, "%q is user-supplied: it must carry guidance", key)
		}
	}

	// Everything else is the plain baseline.
	for _, req := range reqs {
		if _, special := pins[req.Key]; !special {
			assert.Equal(t, SeedGenerated, req.Seed, req.Key)
			assert.Nil(t, req.When, req.Key)
		}
	}
}
