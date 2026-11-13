package onboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/render"
)

// base mimics the shipped sample's environment-agnostic shared block.
func testBase() config.Shared {
	return config.Shared{
		Images: config.Images{
			Caddy:    "caddy:2.11.3",
			Authelia: "authelia/authelia:4.39.20",
			LLDAP:    "lldap/lldap:v0.6.3",
			Postgres: "tensorchord/vchord-postgres:pg16-v1.1.1",
		},
		Postgres: config.PostgresBlock{Port: 5432, User: "postgres", DBName: "postgres"},
		Redis:    config.RedisBlock{CacheProvider: "redis", Host: "valkey", Port: 6379},
		Backup:   config.BackupShared{KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6},
	}
}

func testSpec(hosting Hosting) Spec {
	return Spec{
		ProjectSlug:      "mycloud",
		ProjectName:      "My Cloud",
		Hosting:          hosting,
		Domain:           "cloud.example.org",
		AdminEmail:       "admin@cloud.example.org",
		AcmeEmail:        "acme@cloud.example.org",
		RemoteHost:       "203.0.113.10",
		RemoteUser:       "deploy",
		Timezone:         "Europe/Berlin",
		SMTPHost:         "smtp.example.org",
		SMTPPort:         587,
		SMTPUser:         "hello@cloud.example.org",
		ResticRepository: "b2:my-bucket",
		Users: []config.LLDAPUser{
			{ID: "admin", Email: "admin@cloud.example.org", DisplayName: "Admin", Groups: []string{"admin"}},
			{ID: "fam", Email: "fam@cloud.example.org", DisplayName: "Family", Groups: []string{"family"}},
		},
		Base: testBase(),
	}
}

// loadGenerated runs the generated YAML through the real loader (temp file)
// so tests assert what the CLI would actually see.
func loadGenerated(t *testing.T, s Spec) (*config.Project, []byte) {
	t.Helper()
	data, err := s.YAML()
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	proj, err := (&config.Manager{}).Load(path)
	require.NoError(t, err)
	return proj, data
}

func TestProjectHomelab(t *testing.T) {
	proj, data := loadGenerated(t, testSpec(HostingHomelab))

	require.Contains(t, proj.Environments, "dev")
	require.Contains(t, proj.Environments, "homelab")
	assert.NotContains(t, proj.Environments, "prod")

	home := proj.Environments["homelab"]
	assert.Equal(t, "desec", home.TLS)
	assert.Equal(t, "cloud.example.org", home.Domain)
	assert.Equal(t, "22", home.RemotePort)          // defaulted at generation
	assert.Equal(t, "/opt/mycloud", home.RemoteDir) // ditto
	assert.True(t, home.CaddyAdminEnabled)
	assert.True(t, home.Compose.CaddyDesec)
	assert.True(t, home.Compose.Avatars)
	assert.Equal(t, "one_factor", home.Authelia.AppPolicy)
	// The notifier probes the notification mailbox (the SMTP identity),
	// not the human admin.
	assert.Equal(t, "hello@cloud.example.org", home.Authelia.Notifier.StartupCheckAddress)
	assert.Equal(t, "mycloud", home.Provision.HostAlias, "bare slug until the provisionAliases TODO lands")

	// dev carries the synthetic test identities, hosting env the real ones.
	assert.Len(t, proj.Environments["dev"].LLDAP.Users, 4)
	assert.Len(t, home.LLDAP.Users, 2)

	// Secrets are placeholders, never values.
	assert.Equal(t, `{{ env "SMTP_PASSWORD" }}`, home.Authelia.Notifier.Password)
	assert.Equal(t, "__SMTP_PASSWORD__", home.Affine.SMTPPassword)
	assert.NotContains(t, string(data), "SMTP_PASSWORD: \"")

	// Everything the loader refuses to default is written out.
	assert.Equal(t, "sha256", home.Authelia.TotpAlgorithm)
	assert.Equal(t, "tcp://0.0.0.0:9959", home.Authelia.MetricsAddress)
	assert.Equal(t, "http://lldap:17170", home.Compose.LLDAPURL)
	assert.Equal(t, "64MB", home.Compose.SharedBuffers) // 2 users -> small tier
}

func TestProjectVPS(t *testing.T) {
	proj, _ := loadGenerated(t, testSpec(HostingVPS))

	require.Contains(t, proj.Environments, "prod") // env name gates the manifests
	assert.NotContains(t, proj.Environments, "homelab")

	prod := proj.Environments["prod"]
	assert.Equal(t, "acme", prod.TLS)
	assert.False(t, prod.CaddyAdminEnabled)
	assert.False(t, prod.Compose.CaddyDesec)
	assert.False(t, prod.Compose.Avatars)
	assert.Equal(t, "two_factor", prod.Authelia.AppPolicy)
	assert.Equal(t, 12, prod.Authelia.PasswordPolicy.MinLength)
	assert.Equal(t, "mail.cloud.example.org", prod.Authelia.Notifier.Identifier)
	assert.Equal(t, "mycloud", prod.Provision.HostAlias, "same bare slug across profiles")
	assert.Equal(t, "vps_servers", prod.Provision.GroupAlias)
}

// TestRealmSharedAcrossEnvironments pins the branding rule: the realm is
// one string written to every environment, seeded from the project name by
// the wizard model and carried through untouched by the generator.
func TestRealmSharedAcrossEnvironments(t *testing.T) {
	s := testSpec(HostingHomelab)
	s.Realm = "My Cloud"
	proj, _ := loadGenerated(t, s)
	assert.Equal(t, "My Cloud", proj.Environments["dev"].Realm)
	assert.Equal(t, proj.Environments["dev"].Realm, proj.Environments["homelab"].Realm)

	// A spec without a realm still yields one realm everywhere (fallback).
	s.Realm = ""
	proj, _ = loadGenerated(t, s)
	assert.Equal(t, proj.Environments["dev"].Realm, proj.Environments["homelab"].Realm)
}

// TestGeneratedYAMLKeepsZeroValuesOut pins the omitempty contract: dev's
// blank knobs must not be written as explicit empty keys, so regenerated
// files stay as terse as hand-edited ones.
func TestGeneratedYAMLKeepsZeroValuesOut(t *testing.T) {
	_, data := loadGenerated(t, testSpec(HostingHomelab))
	for _, noise := range []string{
		`repository: ""`,
		`local_backup_mount: ""`,
		`shared_buffers: ""`,
		`seafile_smtp_host: ""`,
		`startup_check_address: ""`,
		`host_alias: ""`,
	} {
		assert.NotContainsf(t, string(data), noise, "generated yaml must omit %q", noise)
	}
	// dev never provisions: the block is skipped, not written empty, so the
	// key appears exactly once (the hosting env).
	assert.Equal(t, 1, strings.Count(string(data), "provision:"))
	assert.Equal(t, 1, strings.Count(string(data), "host_alias: mycloud"))
}

// TestResourcesPerTier pins the full per-tier limit map. The tier table is
// repo-owned preset data; this test is its regression net when the catalog
// is restructured (one service entry per tier, same values).
func TestResourcesPerTier(t *testing.T) {
	small := map[string]config.ServiceResource{
		"caddy":                   {Memory: "128M", CPUs: "0.5"},
		"authelia":                {Memory: "256M", CPUs: "0.5"},
		"lldap":                   {Memory: "128M", CPUs: "0.25"},
		"radicale":                {Memory: "64M", CPUs: "0.25"},
		"postgres":                {Memory: "384M", CPUs: "1.0"},
		"valkey":                  {Memory: "64M", CPUs: "0.25"},
		"immich-server":           {Memory: "1G", CPUs: "1.0"},
		"immich-machine-learning": {Memory: "512M", CPUs: "0.5"},
		"seafile":                 {Memory: "1G", CPUs: "0.5"},
		"seafile-db":              {Memory: "256M", CPUs: "0.5"},
		"affine-migration":        {Memory: "512M", CPUs: "0.5"},
		"affine":                  {Memory: "1G", CPUs: "1.0"},
		"firefly-app":             {Memory: "512M", CPUs: "0.5"},
		"firefly-cron":            {Memory: "64M", CPUs: "0.1"},
		"restic-scheduler":        {Memory: "256M", CPUs: "0.25"},
	}
	medium := map[string]config.ServiceResource{
		"caddy":                   {Memory: "256M", CPUs: "0.5"},
		"authelia":                {Memory: "512M", CPUs: "0.5"},
		"lldap":                   {Memory: "128M", CPUs: "0.25"},
		"radicale":                {Memory: "128M", CPUs: "0.25"},
		"postgres":                {Memory: "768M", CPUs: "2.0"},
		"valkey":                  {Memory: "256M", CPUs: "0.25"},
		"immich-server":           {Memory: "2G", CPUs: "2.0"},
		"immich-machine-learning": {Memory: "1G", CPUs: "1.0"},
		"seafile":                 {Memory: "1536M", CPUs: "1.0"},
		"seafile-db":              {Memory: "512M", CPUs: "0.5"},
		"affine-migration":        {Memory: "512M", CPUs: "0.5"},
		"affine":                  {Memory: "1G", CPUs: "1.0"},
		"firefly-app":             {Memory: "512M", CPUs: "0.5"},
		"firefly-cron":            {Memory: "64M", CPUs: "0.1"},
		"restic-scheduler":        {Memory: "256M", CPUs: "0.25"},
	}
	large := map[string]config.ServiceResource{
		"caddy":                   {Memory: "256M", CPUs: "0.5"},
		"authelia":                {Memory: "512M", CPUs: "0.5"},
		"lldap":                   {Memory: "128M", CPUs: "0.25"},
		"radicale":                {Memory: "128M", CPUs: "0.25"},
		"postgres":                {Memory: "1G", CPUs: "2.0"},
		"valkey":                  {Memory: "512M", CPUs: "0.5"},
		"immich-server":           {Memory: "4G", CPUs: "4.0"},
		"immich-machine-learning": {Memory: "2G", CPUs: "2.0"},
		"seafile":                 {Memory: "2G", CPUs: "1.5"},
		"seafile-db":              {Memory: "1G", CPUs: "1.0"},
		"affine-migration":        {Memory: "1G", CPUs: "1.0"},
		"affine":                  {Memory: "2G", CPUs: "2.0"},
		"firefly-app":             {Memory: "1G", CPUs: "1.0"},
		"firefly-cron":            {Memory: "128M", CPUs: "0.25"},
		"restic-scheduler":        {Memory: "512M", CPUs: "0.5"},
	}

	tiers := []struct {
		name string
		tier int
		want map[string]config.ServiceResource
	}{
		{"small", 0, small},
		{"medium", 1, medium},
		{"large", 2, large},
		{"out-of-range clamps to large", 9, large},
	}
	for _, tc := range tiers {
		t.Run(tc.name, func(t *testing.T) {
			got := resources(tc.tier)
			require.Len(t, got, len(tc.want))
			for name, want := range tc.want {
				g, ok := got[name]
				require.Truef(t, ok, "tier %s missing service %q", tc.name, name)
				assert.Equalf(t, want, *g, "tier %s service %q", tc.name, name)
			}
		})
	}
	// Every tier must carry the same service set: the compose templates
	// guard with {{ with }} and an absent key silently drops the limits.
	smallSet, mediumSet, largeSet := keySet(resources(0)), keySet(resources(1)), keySet(resources(2))
	assert.Equal(t, smallSet, mediumSet)
	assert.Equal(t, smallSet, largeSet)
}

func keySet(m map[string]*config.ServiceResource) map[string]struct{} {
	out := make(map[string]struct{}, len(m))
	for k := range m {
		out[k] = struct{}{}
	}
	return out
}

func TestResourceTiersFollowUserCount(t *testing.T) {
	cases := []struct {
		users  int
		memory string
	}{
		{1, "384M"}, // small
		{2, "384M"}, // small boundary
		{3, "768M"}, // medium boundary
		{6, "768M"}, // medium
		{7, "1G"},   // large boundary
		{12, "1G"},  // large
	}
	for _, tc := range cases {
		s := testSpec(HostingHomelab)
		s.Users = nil
		for i := 0; i < tc.users; i++ {
			s.Users = append(s.Users, config.LLDAPUser{ID: "u" + string(rune('a'+i)), DisplayName: "U", Groups: []string{"family"}})
		}
		proj, _ := loadGenerated(t, s)
		home := proj.Environments["homelab"]
		require.Contains(t, home.Compose.Resources, "postgres")
		assert.Equalf(t, tc.memory, home.Compose.Resources["postgres"].Memory, "users=%d", tc.users)
		// Every templated service must exist so the {{ with }} guards never
		// fire by accident.
		for _, svc := range []string{"caddy", "authelia", "immich-server", "restic-scheduler"} {
			require.Contains(t, home.Compose.Resources, svc)
		}
	}
}

func TestSharedBlockPassthroughAndOverrides(t *testing.T) {
	s := testSpec(HostingHomelab)
	s.Subdomains = map[string]string{"auth": "login", "drive": "files"}
	proj, _ := loadGenerated(t, s)

	assert.Equal(t, "mycloud", proj.Shared.Branding.ProjectSlug)
	assert.Equal(t, "My Cloud", proj.Shared.Branding.ProjectName)
	assert.Equal(t, "caddy:2.11.3", proj.Shared.Images.Caddy) // from Base, verbatim
	assert.Equal(t, "login", proj.Shared.Subdomains["auth"])  // custom
	assert.Equal(t, "Etc/UTC", proj.Shared.Timezone)
	assert.Equal(t, "Europe/Berlin", proj.Shared.AppTimezone)

	// Host() composes custom labels with the env domain post-injection.
	assert.Equal(t, "login.cloud.example.org", proj.Environments["homelab"].Host("auth"))
	assert.Equal(t, "https://files.cloud.example.org", proj.Environments["homelab"].URL("drive"))
}

func TestDefaultSubdomainsWhenUnset(t *testing.T) {
	s := testSpec(HostingVPS)
	s.Subdomains = nil
	proj, _ := loadGenerated(t, s)
	assert.Equal(t, DefaultSubdomains(), proj.Shared.Subdomains)
}

func TestEmptyRepoDisablesBackups(t *testing.T) {
	s := testSpec(HostingHomelab)
	s.ResticRepository = ""
	proj, _ := loadGenerated(t, s)
	home := proj.Environments["homelab"]
	assert.False(t, home.Restic.Enabled)
	assert.Equal(t, "", home.Backup.DailySchedule)
}

func TestValidateRejectsIncompleteSpecs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Spec)
		msg    string
	}{
		{"bad hosting", func(s *Spec) { s.Hosting = "bare-metal" }, "unknown hosting profile"},
		{"no slug", func(s *Spec) { s.ProjectSlug = "" }, "project slug is required"},
		{"no domain", func(s *Spec) { s.Domain = "" }, "domain is required"},
		{"uppercase slug", func(s *Spec) { s.ProjectSlug = "MyCloud" }, "project slug"},
		{"slug with dots", func(s *Spec) { s.ProjectSlug = "www.my.project" }, "project slug"},
		{"slug with spaces", func(s *Spec) { s.ProjectSlug = "my cloud" }, "project slug"},
		{"slug with slash", func(s *Spec) { s.ProjectSlug = "a/b" }, "project slug"},
		{"slug starting with hyphen", func(s *Spec) { s.ProjectSlug = "-cloud" }, "project slug"},
		{"overlong slug", func(s *Spec) { s.ProjectSlug = "a" + strings.Repeat("b", 63) }, "project slug"},
		{"no users", func(s *Spec) { s.Users = nil }, "at least one user"},
		{"smtp host without port", func(s *Spec) { s.SMTPPort = 0 }, "host set without port"},
		{"roster exceeds MaxUsers", func(s *Spec) {
			for i := 0; i < MaxUsers; i++ { // testSpec already carries 2
				s.Users = append(s.Users, config.LLDAPUser{ID: "u" + string(rune('a'+i)), Groups: []string{"family"}})
			}
		}, "at most"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testSpec(HostingVPS)
			tc.mutate(&s)
			_, err := s.YAML()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.msg)
		})
	}
}

// TestProjectSlugMatchesComposeRules pins the slug contract to its two
// consumers: compose-go's NormalizeProjectName (the docker compose project
// name validator) and plain Linux folder rules. Whatever the wizard accepts
// must survive normalization untouched, so generated compose files always
// carry a valid `name:`.
func TestProjectSlugMatchesComposeRules(t *testing.T) {
	t.Run("accepted slugs stay valid downstream", func(t *testing.T) {
		for _, slug := range []string{"a", "0", "familycloud", "my-cloud", "my_cloud", "cloud2", "a" + strings.Repeat("b", 62)} {
			require.NoErrorf(t, validateProjectSlug(slug), "slug %q must pass", slug)
			assert.Equalf(t, slug, loader.NormalizeProjectName(slug), "slug %q rejected by compose normalization", slug)
			assert.NotContainsf(t, slug, "/", "slug %q must be a safe folder name", slug)
			assert.Falsef(t, strings.HasPrefix(slug, "."), "slug %q must not hide the folder", slug)
		}
	})
	t.Run("rejected slugs", func(t *testing.T) {
		for _, slug := range []string{
			"", " ", "MyCloud", "MY_PROJECT", "www.my.project", "-cloud", "_cloud", "my cloud", "my/cloud", "..",
			"a" + strings.Repeat("b", 63), // 64 characters
		} {
			assert.Errorf(t, validateProjectSlug(slug), "slug %q must be rejected", slug)
		}
	})
}

// TestProjectSlugFromName pins the generator: every non-empty result must
// itself pass validateProjectSlug (and compose normalization), so a derived
// slug can never poison the rendered compose `name:`.
func TestProjectSlugFromName(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"Family Cloud", "family-cloud"},
		{"  My  Project! ", "my-project"},
		{"Cloud2", "cloud2"},
		{"My_Cloud", "my_cloud"},
		{"---", ""},
		{"", ""},
		{"www.my.project", "www-my-project"},
		{"203.0.113.10", "203-0-113-10"},
		{"Ünïcödé Cloud", "n-c-d-cloud"}, // non-ASCII folds away, not through
		{"  ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projectSlugFrom(tc.name)
			assert.Equal(t, tc.want, got)
			if got != "" {
				require.NoError(t, validateProjectSlug(got), "derived slug %q must pass validation", got)
				assert.Equal(t, got, loader.NormalizeProjectName(got), "derived slug %q must survive compose normalization", got)
			}
		})
	}
	t.Run("overlong names are capped at the pattern limit", func(t *testing.T) {
		got := projectSlugFrom(strings.Repeat("a", 100))
		assert.Len(t, got, 63)
		require.NoError(t, validateProjectSlug(got))
	})
	t.Run("cap never leaves a trailing separator", func(t *testing.T) {
		got := projectSlugFrom(strings.Repeat("a", 62) + " b")
		require.NoError(t, validateProjectSlug(got), "slug %q must pass after the cap trims", got)
	})
}

// TestGeneratedProjectRendersEndToEnd is the contract: whatever init writes,
// env generate must render for every generated environment with the real
// templates/ tree.
func TestGeneratedProjectRendersEndToEnd(t *testing.T) {
	for _, hosting := range []Hosting{HostingHomelab, HostingVPS} {
		t.Run(string(hosting), func(t *testing.T) {
			data, err := testSpec(hosting).YAML()
			require.NoError(t, err)

			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), data, 0o600))

			svc := render.NewService(project.At(root), nil)
			hostingEnv := "homelab"
			if hosting == HostingVPS {
				hostingEnv = "prod"
			}

			// Every environment must render cleanly.
			for _, name := range []string{"dev", hostingEnv} {
				files, err := svc.RenderEnv(name)
				require.NoError(t, err, name)
				require.NotEmpty(t, files)
			}

			files, err := svc.RenderEnv(hostingEnv)
			require.NoError(t, err)
			caddy := string(files["deploy/configs/caddy/Caddyfile."+hostingEnv])
			require.NotEmpty(t, caddy)
			assert.Contains(t, caddy, "https://auth.cloud.example.org {")
			if hosting == HostingHomelab {
				assert.Contains(t, caddy, "cert_issuer acme") // deSEC DNS-01
				assert.Contains(t, caddy, "admin caddy:2019")
			} else {
				assert.NotContains(t, caddy, "cert_issuer acme")
				assert.Contains(t, caddy, "admin off")
			}

			// Resource presets land in the override compose.
			compose := string(files["deploy/docker/docker-compose."+hostingEnv+".yml"])
			assert.Contains(t, compose, "memory: 384M") // 2 users -> small tier
		})
	}
}

func TestHeaderWritten(t *testing.T) {
	data, err := testSpec(HostingVPS).YAML()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "# Akalule Cloud — project source of truth."))
	assert.Contains(t, string(data), "Generated by `akalule init`")
}
