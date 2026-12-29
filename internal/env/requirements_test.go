package env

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

// Conditions key on config, never the environment name.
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
	// Overrides must also name real schema keys.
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
		when    bool
	}{
		"AUTHELIA_OIDC_KEY":        {SeedRSAKey, "", false, false},
		"GRAFANA_ADMIN_USER":       {SeedDefault, "admin", false, false},
		"IMMICH_OIDC_SECRET":       {SeedLongSecret, "", false, true},
		"SEAFILE_OIDC_SECRET":      {SeedLongSecret, "", false, true},
		"AFFINE_OIDC_SECRET":       {SeedLongSecret, "", false, true},
		"KITCHENOWL_OIDC_SECRET":   {SeedLongSecret, "", false, true},
		"VAULTWARDEN_DB_PASSWORD":  {SeedGenerated, "", false, true},
		"VAULTWARDEN_OIDC_SECRET":  {SeedLongSecret, "", false, true},
		"IMMICH_DB_PASSWORD":       {SeedGenerated, "", false, true},
		"IMMICH_JWT_SECRET":        {SeedGenerated, "", false, true},
		"SEAFILE_DB_ROOT_PASSWORD": {SeedGenerated, "", false, true},
		"SEAFILE_DB_PASSWORD":      {SeedGenerated, "", false, true},
		"SEAFILE_ADMIN_PASSWORD":   {SeedGenerated, "", false, true},
		"SEAFILE_JWT_KEY":          {SeedGenerated, "", false, true},
		"AFFINE_DB_PASSWORD":       {SeedGenerated, "", false, true},
		"REDIS_PASSWORD":           {SeedGenerated, "", false, true},
		"FIREFLY_DB_PASSWORD":      {SeedGenerated, "", false, true},
		"FIREFLY_APP_KEY":          {SeedGenerated, "", false, true},
		"FIREFLY_CRON_TOKEN":       {SeedGenerated, "", false, true},
		"KITCHENOWL_DB_PASSWORD":   {SeedGenerated, "", false, true},
		"KITCHENOWL_JWT_SECRET":    {SeedGenerated, "", false, true},
		"DESEC_TOKEN":              {SeedUserSupplied, "", true, true},
		"SMTP_PASSWORD":            {SeedUserSupplied, "", true, true},
		"B2_ACCOUNT_ID":            {SeedUserSupplied, "", true, true},
		"B2_ACCOUNT_KEY":           {SeedUserSupplied, "", true, true},
	}

	for key, want := range pins {
		req, found := findReq(reqs, key)
		require.True(t, found, key)
		assert.Equal(t, want.seed, req.Seed, key)
		assert.Equal(t, want.def, req.Default, key)
		if want.purpose {
			assert.NotEmpty(t, req.Purpose, "%q is user-supplied: it must carry guidance", key)
		}
		if want.when {
			assert.NotNil(t, req.When, "%q must be conditionally required", key)
		} else {
			assert.Nil(t, req.When, "%q must always be required", key)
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

func TestServiceGatedSecrets(t *testing.T) {
	allOn := &config.Deployment{}
	p := &config.Project{Shared: config.Shared{Services: map[string]bool{
		config.ServiceCalendar: false, config.ServicePhotos: false, config.ServiceDrive: false,
		config.ServiceWiki: false, config.ServiceAccounting: false, config.ServiceShopping: false,
		config.ServicePasswords: false,
	}}, Environments: map[string]config.Deployment{"dev": {}}}
	p.ApplySharedSelection()
	allOffDeployment := p.Environments["dev"]
	allOff := &allOffDeployment

	requiredKeys := func(cfg *config.Deployment) map[string]bool {
		out := map[string]bool{}
		for _, req := range RequiredSecrets(cfg) {
			out[req.Key] = true
		}
		return out
	}
	on := requiredKeys(allOn)
	off := requiredKeys(allOff)
	for _, key := range []string{
		"IMMICH_DB_PASSWORD", "IMMICH_JWT_SECRET", "IMMICH_OIDC_SECRET",
		"SEAFILE_DB_ROOT_PASSWORD", "SEAFILE_DB_PASSWORD", "SEAFILE_ADMIN_PASSWORD",
		"SEAFILE_OIDC_SECRET", "SEAFILE_JWT_KEY",
		"AFFINE_DB_PASSWORD", "AFFINE_OIDC_SECRET",
		"FIREFLY_DB_PASSWORD", "FIREFLY_APP_KEY", "FIREFLY_CRON_TOKEN",
		"KITCHENOWL_DB_PASSWORD", "KITCHENOWL_JWT_SECRET", "KITCHENOWL_OIDC_SECRET",
		"VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET",
		"REDIS_PASSWORD",
	} {
		assert.Truef(t, on[key], "%s is required when all apps run", key)
		assert.Falsef(t, off[key], "%s is not required with every app disabled", key)
	}
	// Foundation secrets stay required regardless of app selection.
	for _, key := range []string{"POSTGRES_PASSWORD", "AUTHELIA_DB_PASSWORD", "AUTHELIA_JWT_SECRET", "LLDAP_ADMIN_PASSWORD"} {
		assert.True(t, off[key], key)
	}

	// One app off suppresses only its keys; valkey stays for other apps.
	p = &config.Project{Shared: config.Shared{Services: map[string]bool{config.ServicePhotos: false}},
		Environments: map[string]config.Deployment{"dev": {}}}
	p.ApplySharedSelection()
	d := p.Environments["dev"]
	one := requiredKeys(&d)
	assert.False(t, one["IMMICH_OIDC_SECRET"])
	assert.True(t, one["SEAFILE_OIDC_SECRET"])
	assert.True(t, one["REDIS_PASSWORD"])
}
