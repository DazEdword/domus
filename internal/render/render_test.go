package render

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/state"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// repoTemplatesService renders the embedded payload against testproject.yaml.
func repoTemplatesService(t *testing.T) *Service {
	t.Helper()

	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	return serviceWithConfig(t, fixture)
}

// serviceWithConfig renders the embedded payload against custom project bytes.
func serviceWithConfig(t *testing.T, projectYAML []byte) *Service {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), projectYAML, 0o600))

	return NewService(project.At(root), &console.Recorder{})
}

const testProjectYAML = `shared:
  timezone: Etc/UTC
  subdomains:
    auth: auth
environments:
  dev:
    name: dev
    display_name: development
    domain: dev.test
    debug_features: true
  prod:
    name: prod
    display_name: production
    domain: example.com
    debug_features: false
`

const testManifest = `entries:
  - template: hello.tmpl
    output: deploy/out/{{env}}.txt
    header: "#"
  - template: json.tmpl
    output: deploy/out/{{env}}.json
  - template: devonly.tmpl
    output: deploy/out/{{env}}-only.txt
    header: "#"
    envs: [dev]
`

// newTestProject builds a temp project and in-memory payload.
func newTestProject(t *testing.T, projectYAML, manifest string, templates map[string]string) (project.Paths, fs.FS) {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte(projectYAML), 0o600))

	src := fstest.MapFS{}
	src["templates/manifest.yaml"] = &fstest.MapFile{Data: []byte(manifest)}
	for name, body := range templates {
		src["templates/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return project.At(root), src
}

// withStatic adds a static/ file to a payload MapFS.
func withStatic(t *testing.T, src fs.FS, rel string, mode fs.FileMode, content string) {
	t.Helper()

	m, ok := src.(fstest.MapFS)
	require.True(t, ok)
	m["static/"+rel] = &fstest.MapFile{Data: []byte(content), Mode: mode}
}

func testTemplates() map[string]string {
	return map[string]string{
		"hello.tmpl":   "env={{ .Env }}\ndomain={{ .Cfg.Domain }}\ndebug={{ boolStr .Cfg.DebugFeatures }}\n",
		"json.tmpl":    "{\"domain\": \"{{ .Cfg.Domain }}\"}\n",
		"devonly.tmpl": "only for {{ .Env }}\n",
	}
}

func newTestService(t *testing.T, paths project.Paths, src fs.FS) (*Service, *console.Recorder) {
	t.Helper()
	rec := &console.Recorder{}
	svc := NewService(paths, rec)
	svc.Sources = src
	return svc, rec
}

func mustGenerate(t *testing.T, svc *Service, envName string) *GenerateResult {
	t.Helper()
	res, err := svc.Generate(envName, ApplyOptions{})
	require.NoError(t, err)
	return res
}

func mustGenerateAll(t *testing.T, svc *Service) *ApplyResult {
	t.Helper()
	res, err := svc.GenerateAll(ApplyOptions{})
	require.NoError(t, err)
	return res
}

func driftMessages(entries []DriftEntry) []string {
	msgs := make([]string, 0, len(entries))
	for _, e := range entries {
		msgs = append(msgs, e.Message())
	}
	return msgs
}

func TestGenerateWritesAllEntries(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)

	res, err := svc.Generate("dev", ApplyOptions{})
	require.NoError(t, err)
	assert.Equal(t, "dev", res.Env)
	assert.Contains(t, res.Files, "deploy/out/dev.txt")

	got, err := os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/out/dev.txt"))
	require.NoError(t, err)
	assert.Equal(t, "# GENERATED from project.yaml by `domus env generate` — do not edit.\n"+
		"env=dev\ndomain=dev.test\ndebug=true\n", string(got))

	got, err = os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/out/dev.json"))
	require.NoError(t, err)
	assert.Equal(t, "{\"domain\": \"dev.test\"}\n", string(got), "header-less entries get no marker")

	got, err = os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/out/dev-only.txt"))
	require.NoError(t, err)
	assert.Contains(t, string(got), "only for dev")

	_, err = os.Stat(filepath.Join(paths.ProjectRoot, "deploy/out/prod.txt"))
	assert.True(t, os.IsNotExist(err), "Generate must not touch other environments")
}

func TestGenerateAllEnvironments(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	got, err := os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/out/prod.txt"))
	require.NoError(t, err)
	assert.Contains(t, string(got), "domain=example.com")
	assert.Contains(t, string(got), "debug=false")

	_, err = os.Stat(filepath.Join(paths.ProjectRoot, "deploy/out/prod-only.txt"))
	assert.True(t, os.IsNotExist(err), "envs filter must exclude prod")
}

func TestGenerateUnknownEnvironment(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)

	_, err := svc.Generate("staging", ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment")
}

func TestCheckPassesAfterGenerate(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	drift, err := svc.Check(nil)
	assert.NoError(t, err)
	assert.Empty(t, drift)
}

func TestCheckDetectsDriftAndMissing(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	drifted := filepath.Join(paths.ProjectRoot, "deploy/out/dev.txt")
	require.NoError(t, os.WriteFile(drifted, []byte("hand edited\n"), 0o600))
	removed := filepath.Join(paths.ProjectRoot, "deploy/out/prod.json")
	require.NoError(t, os.Remove(removed))

	drift, err := svc.Check(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 generated file(s) differ")
	msgs := driftMessages(drift)
	assert.Contains(t, msgs, "drift: deploy/out/dev.txt")
	assert.Contains(t, msgs, "missing (not generated yet): deploy/out/prod.json")

	// Hand edits are kept with staged content; out-of-plan files stay missing.
	res := mustGenerate(t, svc, "dev")
	require.Len(t, res.Conflicts, 1)
	assert.Equal(t, "deploy/out/dev.txt", res.Conflicts[0].Path)
	edited, err := os.ReadFile(drifted)
	require.NoError(t, err)
	assert.Equal(t, "hand edited\n", string(edited), "conflicted files must keep the local content")
	staged, err := os.ReadFile(drifted + ".domus-new")
	require.NoError(t, err)
	assert.Contains(t, string(staged), "env=dev")

	drift, err = svc.Check([]string{"prod"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1 generated file(s) differ")
	assert.Len(t, drift, 1)
}

func TestCheckMissingManifest(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte(testProjectYAML), 0o600))
	svc, _ := newTestService(t, project.At(root), fstest.MapFS{})

	_, err := svc.Check([]string{"dev"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "template manifest")
}

func TestGenerateUnknownCollection(t *testing.T) {
	manifestYAML := `entries:
  - for: nonexistent
    template: hello.tmpl
    output: deploy/out/{{env}}.txt
`
	paths, src := newTestProject(t, testProjectYAML, manifestYAML, testTemplates())
	svc, _ := newTestService(t, paths, src)

	_, err := svc.Generate("dev", ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown collection "nonexistent"`)
}

func TestGenerateMissingTemplateFile(t *testing.T) {
	manifestYAML := `entries:
  - template: nope.tmpl
    output: deploy/out/{{env}}.txt
`
	paths, src := newTestProject(t, testProjectYAML, manifestYAML, testTemplates())
	svc, _ := newTestService(t, paths, src)

	_, err := svc.Generate("dev", ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read template nope.tmpl")
}

func TestGenerateBrokenTemplateSyntax(t *testing.T) {
	manifestYAML := `entries:
  - template: broken.tmpl
    output: deploy/out/{{env}}.txt
`
	templates := testTemplates()
	templates["broken.tmpl"] = "{{ if .Cfg.Domain }} unclosed\n"
	paths, src := newTestProject(t, testProjectYAML, manifestYAML, templates)
	svc, _ := newTestService(t, paths, src)

	_, err := svc.Generate("dev", ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse template broken.tmpl")
}

func TestGenerateRejectsPathEscapingOutput(t *testing.T) {
	projYAML := `shared: {}
environments:
  dev:
    name: dev
    lldap:
      users:
        - {id: ua}
`
	manifestYAML := `entries:
  - for: lldap.users
    template: u.tmpl
    output: ../../../escaped.json
`
	paths, src := newTestProject(t, projYAML, manifestYAML, map[string]string{
		"u.tmpl": "{\"id\":\"{{ .Item.ID }}\"}\n",
	})
	svc, _ := newTestService(t, paths, src)

	_, err := svc.Generate("dev", ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "escapes the project root")

	_, statErr := os.Stat(filepath.Join(filepath.Dir(paths.ProjectRoot), "escaped.json"))
	assert.True(t, os.IsNotExist(statErr), "nothing must be written outside the project root")
}

// TestAutheliaConfigPerEnvironment locks per-env Authelia config shapes.
func TestAutheliaConfigPerEnvironment(t *testing.T) {
	svc := repoTemplatesService(t)

	cases := []struct {
		env     string
		path    string
		want    []string
		notWant []string
	}{
		{
			env:  "dev",
			path: "deploy/configs/authelia/configuration.yml",
			want: []string{
				`password: '{{ env "LLDAP_ADMIN_PASSWORD" }}'`,
				`password: '{{ env "AUTHELIA_STORAGE_POSTGRES_PASSWORD" }}'`,
				"same_site: lax",
				"domain: dev.test",
				"disable_require_tls: true",
				"algorithm: sha1",
				`issuer: "Test Cloud"`,
			},
			notWant: []string{
				"startup_check_address",
				`env "AUTHELIA_DB_PASSWORD"`,
				"require_special: true",
			},
		},
		{
			env:  "homelab",
			path: "deploy/configs/authelia/configuration.homelab.yml",
			want: []string{
				"same_site: strict",
				"startup_check_address: ops@homelab.test",
				"minimum_version: TLS1.2",
				"policy: one_factor",
				"algorithm: sha256",
				`issuer: "Homelab"`,
			},
			// The vault /admin gate follows authelia.app_policy (one_factor here),
			// and no rule pairs the admin subject with family anywhere.
			notWant: []string{"tls internal", `- "group:family"`, "disable_starttls"},
		},
		{
			env:  "prod",
			path: "deploy/configs/authelia/configuration.prod.yml",
			want: []string{
				`      subject:
        - "group:admin"
        - "group:family"`,
				"policy: two_factor",
				"min_length: 12",
				"require_special: true",
				"startup_check_address: test@prod.test",
			},
			notWant: []string{"same_site: lax", "min_length: 8"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			files, err := svc.RenderEnv(tc.env)
			require.NoError(t, err)
			got := string(files[tc.path])
			for _, w := range tc.want {
				assert.Contains(t, got, w)
			}
			for _, n := range tc.notWant {
				assert.NotContains(t, got, n)
			}
		})
	}
}

// TestForeachLLDAPBootstrap locks foreach expansion for LLDAP bootstrap.
func TestForeachLLDAPBootstrap(t *testing.T) {
	projYAML := `shared: {}
environments:
  withusers:
    name: withusers
    lldap:
      groups: [admin, family]
      users:
        - {id: alice, email: alice@x, display_name: Alice, groups: [admin], password: s3cret}
        - {id: bob, email: bob@x, display_name: Bob, groups: [family], avatar: bob.png}
  empty:
    name: empty
    lldap:
      groups: []
      users: []
`
	manifestYAML := `entries:
  - for: lldap.groups
    template: g.tmpl
    output: out/{{env}}/groups/{{.Item}}.json
  - for: lldap.users
    template: u.tmpl
    output: out/{{env}}/users/{{.Item.ID}}.json
  - ensure_dirs:
      - out/{{env}}/groups
      - out/{{env}}/users
`
	userTmpl := "{\"id\":\"{{ .Item.ID }}\"" +
		"{{ if .Item.Password }},\"password\":\"{{ .Item.Password }}\"{{ end }}" +
		"{{ if .Item.Avatar }},\"avatar\":\"{{ .Item.Avatar }}\"{{ end }}}\n"
	paths, src := newTestProject(t, projYAML, manifestYAML, map[string]string{
		"g.tmpl": "{\"name\":\"{{ .Item }}\"}\n",
		"u.tmpl": userTmpl,
	})
	svc, _ := newTestService(t, paths, src)

	mustGenerateAll(t, svc)

	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(paths.ProjectRoot, rel))
		require.NoError(t, err, rel)
		return string(b)
	}
	assert.Equal(t, "{\"name\":\"admin\"}\n", read("out/withusers/groups/admin.json"))
	assert.Equal(t, "{\"name\":\"family\"}\n", read("out/withusers/groups/family.json"))
	assert.Equal(t, "{\"id\":\"alice\",\"password\":\"s3cret\"}\n", read("out/withusers/users/alice.json"))
	assert.Equal(t, "{\"id\":\"bob\",\"avatar\":\"bob.png\"}\n", read("out/withusers/users/bob.json"))

	_, err := os.Stat(filepath.Join(paths.ProjectRoot, "out/empty/users/alice.json"))
	assert.True(t, os.IsNotExist(err))
	for _, d := range []string{"out/empty/groups", "out/empty/users"} {
		info, err := os.Stat(filepath.Join(paths.ProjectRoot, d))
		require.NoError(t, err, d)
		assert.True(t, info.IsDir())
	}

	drift, err := svc.Check(nil)
	assert.NoError(t, err)
	assert.Empty(t, drift)
}

// TestComposeOverrides locks per-env compose overrides.
func TestComposeOverrides(t *testing.T) {
	svc := repoTemplatesService(t)

	cases := []struct {
		env     string
		path    string
		want    []string
		notWant []string
	}{
		{
			env:  "dev",
			path: "deploy/docker/docker-compose.dev.yml",
			want: []string{"mailpit:", "restart: no", "on-failure:5", "17170:17170",
				// Edge binds loopback; services reach auth by network alias.
				`"127.0.0.1:443:443"`, "aliases:\n          - auth.dev.test",
			},
			notWant: []string{
				// No resources in fixture means no deploy blocks.
				"    deploy:", "caddy-desec", "POSTGRES_USER=", "host-gateway",
			},
		},
		{
			env:  "homelab",
			path: "deploy/docker/docker-compose.homelab.yml",
			want: []string{
				"image: registry.example/testproject/caddy-desec:2.11.3", "DESEC_TOKEN",
				"POSTGRES_USER=pg_owner", "127.0.0.1:5433:5432",
				"/bootstrap/avatars:ro", "/srv/backups:/local-backup",
				"http://lldap:17170",
			},
			notWant: []string{"mailpit:", "image: caddy:2.11.3", "limits:"},
		},
		{
			env:  "prod",
			path: "deploy/docker/docker-compose.prod.yml",
			want: []string{
				"POSTGRES_USER=pg_owner", "http://localhost:17170",
				"smtp.test",
			},
			notWant: []string{
				"mailpit:", "DESEC_TOKEN", "caddy-desec",
				"127.0.0.1:5433", "/local-backup", "/bootstrap/avatars",
				"limits:",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			files, err := svc.RenderEnv(tc.env)
			require.NoError(t, err)
			got := string(files[tc.path])
			require.NotEmpty(t, got, "compose override not rendered")
			for _, w := range tc.want {
				assert.Contains(t, got, w)
			}
			for _, n := range tc.notWant {
				assert.NotContains(t, got, n)
			}
		})
	}

	// Base compose is env-agnostic with no dev fallbacks.
	base, err := svc.RenderEnv("dev")
	require.NoError(t, err)
	gotBase := string(base["deploy/docker/docker-compose.yml"])
	leakedDevDefaults := []string{
		"auth.dev.test",
		"accounting.dev.test",
		"admin@dev.test",
		"dev@example.com",
		"noreply@dev.test",
		"smtp.gmail.com", // legacy fallback
	}
	for _, n := range leakedDevDefaults {
		assert.NotContains(t, gotBase, n, "base compose must not embed dev-flavored defaults")
	}

	// KitchenOwl waits on Authelia's health, not just startup.
	assert.Contains(t, gotBase, "authelia:\n        condition: service_healthy",
		"kitchenowl-back must wait on authelia health, not just start")
}

// projectWithServices re-encodes the fixture with a services selection.
func projectWithServices(t *testing.T, services map[string]bool) *Service {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var proj config.Project
	require.NoError(t, yaml.Unmarshal(fixture, &proj))
	proj.Shared.Services = services
	raw, err := yaml.Marshal(&proj)
	require.NoError(t, err)
	return serviceWithConfig(t, raw)
}

func TestDisabledServicesAreAbsentFromRenderedDeployTree(t *testing.T) {
	allOff := map[string]bool{
		config.ServiceCalendar: false, config.ServicePhotos: false, config.ServiceDrive: false,
		config.ServiceWiki: false, config.ServiceAccounting: false, config.ServiceShopping: false,
		config.ServicePasswords: false,
	}
	svc := projectWithServices(t, allOff)

	overlay := map[string]string{
		"dev":     "deploy/docker/docker-compose.dev.yml",
		"homelab": "deploy/docker/docker-compose.homelab.yml",
		"prod":    "deploy/docker/docker-compose.prod.yml",
	}
	appServices := []string{
		"radicale", "immich-server", "immich-machine-learning", "seafile", "seafile-db",
		"affine-migration", "affine", "firefly-app", "firefly-cron",
		"kitchenowl-back", "kitchenowl-web", "vaultwarden", "valkey",
	}
	domains := map[string]string{"dev": "dev.test", "homelab": "homelab.test", "prod": "prod.test"}
	hostKeys := []string{"calendar", "contacts", "photos", "drive", "wiki", "accounting", "shopping", "passwords"}

	for _, env := range []string{"dev", "homelab", "prod"} {
		t.Run(env, func(t *testing.T) {
			files, err := svc.RenderEnv(env)
			require.NoError(t, err)
			domain := domains[env]

			base := string(files["deploy/docker/docker-compose.yml"])
			for _, service := range appServices {
				assert.NotContainsf(t, base, "\n  "+service+":\n", "base compose still declares %s", service)
				assert.NotContainsf(t, string(files[overlay[env]]), "\n  "+service+":\n", "overlay still declares %s", service)
			}

			caddy := string(files["deploy/configs/caddy/Caddyfile."+env])
			for _, key := range hostKeys {
				assert.NotContainsf(t, caddy, key+"."+domain, "Caddy still routes %s", key)
			}
			assert.Contains(t, caddy, "auth."+domain, "the mandatory SSO portal stays")
			assert.NotContains(t, caddy, "reverse_proxy immich", "no app upstreams")

			autheliaPath := "deploy/configs/authelia/configuration." + env + ".yml"
			if env == "dev" {
				autheliaPath = "deploy/configs/authelia/configuration.yml"
			}
			authelia := string(files[autheliaPath])
			require.NotEmpty(t, authelia)
			for _, client := range []string{"client_id: immich", "client_id: seafile", "client_id: affine", "client_id: kitchenowl", "client_id: vaultwarden"} {
				assert.NotContains(t, authelia, client)
			}
			for _, key := range hostKeys {
				assert.NotContainsf(t, authelia, key+"."+domain, "Authelia still lists %s", key)
			}

			initScript := string(files["deploy/configs/postgresql/init-databases.sh"])
			assert.Contains(t, initScript, `EXPECTED_DBS="authelia"`)
			for _, absent := range []string{"IMMICH_DB_PASSWORD", "IMMICH_PASSWORD", "AFFINE_DB_PASSWORD", "AFFINE_PASSWORD", "dbname immich", "CREATE EXTENSION"} {
				assert.NotContainsf(t, initScript, absent, "postgres init still carries %s", absent)
			}

			preBackup := string(files["deploy/configs/backup/pre-backup.sh"])
			assert.Contains(t, preBackup, "dump_pg authelia")
			for _, absent := range []string{"dump_pg immich", "dump_pg affine", "dump_pg firefly", "dump_pg kitchenowl", "dump_pg vaultwarden", "dump_mysql"} {
				assert.NotContainsf(t, preBackup, absent, "pre-backup still carries %s", absent)
			}

			runBackup := string(files["deploy/configs/backup/run-backup.sh"])
			assert.Contains(t, runBackup, `EXPECTED_PATHS="/data/postgres /data/db_dumps"`)
			backupList := runBackup[strings.Index(runBackup, "restic backup \\"):]
			for _, path := range []string{"/data/immich", "/data/radicale", "/data/seafile", "/data/affine", "/data/firefly_upload", "/data/kitchenowl", "/data/vaultwarden"} {
				assert.NotContainsf(t, backupList, path, "run-backup still snapshots %s", path)
			}
		})
	}

	restore := string(filesFor(t, svc, "dev")["deploy/docker/docker-compose.dev.restore.yml"])
	for _, service := range []string{"immich-server", "seafile", "seafile-db", "affine", "affine-migration", "radicale", "firefly-app", "vaultwarden"} {
		assert.NotContainsf(t, restore, "\n  "+service+":\n", "restore overlay still declares %s", service)
	}
	for _, path := range []string{"/data/immich", "/data/radicale", "/data/seafile", "/data/affine", "/data/firefly_upload", "/data/vaultwarden"} {
		assert.NotContainsf(t, restore, path, "restore restic mounts still include %s", path)
	}
	assert.Contains(t, restore, "/data/postgres:ro", "shared postgres data stays restorable")
}

// TestVaultwardenRendersTheWholeContract is the counterpart of the disable
// checks: the vault ships enabled, so the plain fixture must produce every
// piece of its contract, because a half-rendered vault is either broken (no
// client, no database) or open (no gate). Each assertion is a seam another
// file could silently miss.
func TestVaultwardenRendersTheWholeContract(t *testing.T) {
	svc := repoTemplatesService(t)

	base := string(filesFor(t, svc, "prod")["deploy/docker/docker-compose.yml"])
	for _, w := range []string{
		"  vaultwarden:\n    image: registry.example/testproject/vaultwarden:1.38.0-test",
		"- vaultwarden_data:/data",
		"- DOMAIN=${VAULTWARDEN_DOMAIN}",
		"- SSO_ENABLED=true",
		"- SSO_ONLY=true",
		"- SSO_AUTHORITY=${VAULTWARDEN_OIDC_ISSUER}",
		"- SSO_CLIENT_ID=${VAULTWARDEN_OIDC_CLIENT_ID}",
		"- SSO_CLIENT_SECRET=${VAULTWARDEN_OIDC_SECRET}",
		"- SSO_SCOPES=email profile",
		"- SSO_AUTH_ONLY_NOT_SESSION=true",
		"- SIGNUPS_ALLOWED=false",
		// Org membership is invite-based: invitations stay open, signups do not.
		"- INVITATIONS_ALLOWED=true",
		"- ORG_CREATION_USERS=${VAULTWARDEN_ORG_CREATION_USERS}",
		// Mail rides the environment's global relay, never a vault-only secret.
		"- SMTP_HOST=${SMTP_HOST}",
		"- SMTP_PASSWORD=${SMTP_PASSWORD}",
		"- SMTP_FROM_NAME=Test Project",
		"- DISABLE_ICON_DOWNLOAD=true",
		"- DISABLE_ADMIN_TOKEN=true",
		"- DATABASE_URL=postgresql://vaultwarden:${VAULTWARDEN_DB_PASSWORD}@postgres:5432/vaultwarden",
		"- VAULTWARDEN_DB_PASSWORD=${VAULTWARDEN_DB_PASSWORD}",
		"- VAULTWARDEN_OIDC_SECRET=${VAULTWARDEN_OIDC_SECRET}",
		"- vaultwarden_data:/data/vaultwarden:ro",
		"  vaultwarden_data:",
	} {
		assert.Contains(t, base, w)
	}
	assert.NotContains(t, base, "- INVITATIONS_ALLOWED=false", "invites must stay open for org membership")
	// Tokenless admin means no secret of its own: an ADMIN_TOKEN here would be a
	// second, unrotated path into the panel.
	assert.NotContains(t, base, "- ADMIN_TOKEN=")

	for _, env := range []string{"homelab", "prod"} {
		override := string(filesFor(t, svc, env)["deploy/docker/docker-compose."+env+".yml"])
		assert.Contains(t, override, "  vaultwarden:\n    restart: unless-stopped")
		assert.Contains(t, override, "vaultwarden_data:/data/vaultwarden:ro")
	}

	dev := string(filesFor(t, svc, "dev")["deploy/docker/docker-compose.dev.yml"])
	assert.Contains(t, dev, `"127.0.0.1:8091:80"`)
	// Dev's OIDC authority sits behind Caddy's private CA: without the import the
	// first SSO login dies at 503 and nothing else notices.
	assert.Contains(t, dev, "update-ca-certificates")
	restore := string(filesFor(t, svc, "dev")["deploy/docker/docker-compose.dev.restore.yml"])
	assert.Contains(t, restore, "vaultwarden_data_restored:/data")
	assert.Contains(t, restore, "vaultwarden_data_restored:/data/vaultwarden:ro")
	assert.Contains(t, restore, "- SMTP_SECURITY=off", "the restored vault talks to the same mailpit")

	domains := map[string]string{"dev": "dev.test", "homelab": "homelab.test", "prod": "prod.test"}
	for env, domain := range domains {
		caddy := string(filesFor(t, svc, env)["deploy/configs/caddy/Caddyfile."+env])
		for _, w := range []string{
			"http://passwords." + domain,
			"https://passwords." + domain,
			"@admin path /admin /admin/*",
			"forward_auth @admin authelia:9091",
			"reverse_proxy vaultwarden:80",
			// Vaultwarden's IP_HEADER is X-Real-IP; Caddy must actually send it
			// (header_up overwrites whatever the client forged) or the admin
			// panel warns and every login rate limit keys on one address.
			"header_up X-Real-IP {http.request.remote.host}",
		} {
			assert.Containsf(t, caddy, w, "%s Caddyfile", env)
		}
		// The gate is a prefix, never the host: vault clients carry their own
		// tokens and an ungated reverse_proxy is the point.
		site := caddy[strings.Index(caddy, "https://passwords."+domain):]
		assert.NotContainsf(t, site, "forward_auth authelia:9091", "%s gates the whole vault host", env)

		path := "deploy/configs/authelia/configuration." + env + ".yml"
		if env == "dev" {
			path = "deploy/configs/authelia/configuration.yml"
		}
		authelia := string(filesFor(t, svc, env)[path])
		// The /admin gate follows the same factor convention as every other
		// app: the fixture's authelia.app_policy (one_factor on dev/homelab,
		// two_factor on prod), never a hardcoded policy.
		adminPolicy := "one_factor"
		if env == "prod" {
			adminPolicy = "two_factor"
		}
		for _, w := range []string{
			"- domain: passwords." + domain + `
      resources:
        - "^/admin(/.*)?$"
      policy: ` + adminPolicy + `
      subject:
        - "group:admin"`,
			"- client_id: vaultwarden",
			`client_secret: '{{ env "VAULTWARDEN_OIDC_SECRET" }}'`,
			"require_pkce: true",
			"pkce_challenge_method: S256",
			"- https://passwords." + domain + "/identity/connect/oidc-signin",
			"consent_mode: implicit",
			"grant_types:\n          - authorization_code\n        redirect_uris:",
		} {
			assert.Containsf(t, authelia, w, "%s authelia", env)
		}

		dotenv := string(filesFor(t, svc, env)["deploy/env/.env."+env])
		assert.Contains(t, dotenv, "VAULTWARDEN_DOMAIN=https://passwords."+domain)
		assert.Contains(t, dotenv, "VAULTWARDEN_OIDC_ISSUER=https://auth."+domain)
		assert.Contains(t, dotenv, "VAULTWARDEN_LOG_LEVEL")
		// The fixture declares no LLDAP admin users, so org creation falls
		// back to "none" (an empty value would mean "everyone").
		assert.Contains(t, dotenv, "VAULTWARDEN_ORG_CREATION_USERS=none")
		// One SMTP transport var in the dotenv (the bool Seafile and the mail
		// probe read); Vaultwarden's enum dialect is derived per environment.
		assert.NotContains(t, dotenv, "SMTP_SECURITY=", "no second SMTP var in .env")
		assert.Contains(t, dotenv, "SMTP_INSECURE=")
		override := string(filesFor(t, svc, env)["deploy/docker/docker-compose."+env+".yml"])
		if env == "dev" {
			assert.Contains(t, override, "- SMTP_SECURITY=off", "mailpit's 1025 is plaintext")
		} else {
			assert.Contains(t, override, "- SMTP_SECURITY=starttls")
		}
	}
}

// TestVaultwardenPinBackfilledWhenManifestPredatesIt is the existing-install
// regression: a project.yaml whose images block predates the vault (key
// absent, so it loads as "") must not render `image: ` into the compose.
// Rendering falls back to this build's default pin — the same empty-means-
// unset rule the validator applies — and 'domus upgrade' writes it back.
func TestVaultwardenPinBackfilledWhenManifestPredatesIt(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var proj config.Project
	require.NoError(t, yaml.Unmarshal(fixture, &proj))
	proj.Shared.Images.Vaultwarden = ""
	raw, err := yaml.Marshal(&proj)
	require.NoError(t, err)
	require.Contains(t, string(raw), `vaultwarden: ""`, "the blank survives the re-encode")

	svc := serviceWithConfig(t, raw)
	for _, env := range []string{"dev", "homelab", "prod"} {
		compose := string(filesFor(t, svc, env)["deploy/docker/docker-compose.yml"])
		assert.Containsf(t, compose, "  vaultwarden:\n    image: "+project.DefaultBase().Images.Vaultwarden,
			"%s: the unset pin renders this build's default", env)
		assert.NotContainsf(t, compose, "\n    image: \n", env, "no empty image line anywhere")
	}

	initScript := string(filesFor(t, svc, "prod")["deploy/configs/postgresql/init-databases.sh"])
	assert.Contains(t, initScript, `EXPECTED_DBS="authelia immich affine vaultwarden"`)
	assert.Contains(t, initScript, "CREATE ROLE vaultwarden WITH LOGIN PASSWORD")
	assert.Contains(t, initScript, "CREATE DATABASE vaultwarden OWNER vaultwarden")

	preBackup := string(filesFor(t, svc, "prod")["deploy/configs/backup/pre-backup.sh"])
	assert.Contains(t, preBackup, "dump_pg vaultwarden")
	runBackup := string(filesFor(t, svc, "prod")["deploy/configs/backup/run-backup.sh"])
	assert.Contains(t, runBackup, `/data/vaultwarden /data/db_dumps"`)
	assert.Contains(t, runBackup, "  /data/vaultwarden \\")

	// The dump precedes the volume read; the scripts say why.
	assert.Contains(t, preBackup, "Runs consistent SQL dumps before restic snapshots to avoid corrupted backups")
	assert.Contains(t, runBackup, "Step 1: Database dumps")
}

// TestPreVaultUpgradeRendersTheWholeVault pins the load-time hostname backfill
// at the render seam: a file predating the vault (no passwords subdomain key,
// no services key) must come out with the same coherent contract as one that
// declares it. An empty VAULTWARDEN_DOMAIN — a hostless Caddy site, a
// hostless redirect_uri — is the failure this guards.
func TestPreVaultUpgradeRendersTheWholeVault(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var proj config.Project
	require.NoError(t, yaml.Unmarshal(fixture, &proj))
	delete(proj.Shared.Subdomains, "passwords")
	raw, err := yaml.Marshal(&proj)
	require.NoError(t, err)
	svc := serviceWithConfig(t, raw)

	for env, domain := range map[string]string{"dev": "dev.test", "homelab": "homelab.test", "prod": "prod.test"} {
		files := filesFor(t, svc, env)

		dotenv := string(files["deploy/env/.env."+env])
		assert.Containsf(t, dotenv, "VAULTWARDEN_DOMAIN=https://passwords."+domain, "%s .env", env)
		assert.NotContainsf(t, dotenv, "VAULTWARDEN_DOMAIN=\n", "%s .env keeps no empty value", env)

		caddy := string(files["deploy/configs/caddy/Caddyfile."+env])
		assert.Containsf(t, caddy, "https://passwords."+domain+" {", "%s Caddyfile", env)

		path := "deploy/configs/authelia/configuration." + env + ".yml"
		if env == "dev" {
			path = "deploy/configs/authelia/configuration.yml"
		}
		assert.Containsf(t, string(files[path]),
			"- https://passwords."+domain+"/identity/connect/oidc-signin", "%s authelia redirect", env)
	}
}

// TestVaultwardenDisabledMeansNoVault is the disable guarantee: a project that
// turns the service off renders no vault at all — no hostname, no client, no
// secret reference — while everything else stays intact.
func TestVaultwardenDisabledMeansNoVault(t *testing.T) {
	svc := projectWithServices(t, map[string]bool{config.ServicePasswords: false})
	for _, env := range []string{"dev", "homelab", "prod"} {
		files := filesFor(t, svc, env)
		base := string(files["deploy/docker/docker-compose.yml"])
		assert.NotContains(t, base, "\n  vaultwarden:\n", "the vault service is not declared")
		assert.NotContains(t, base, "SSO_ENABLED")
		assert.NotContains(t, base, "VAULTWARDEN_DB_PASSWORD=")
		// The named volume stays declared on purpose: toggling the service off
		// must not delete the vault a family already stored passwords in.
		assert.Contains(t, base, "  vaultwarden_data:\n")
		assert.NotContains(t, string(files["deploy/configs/authelia/configuration."+env+".yml"]), "vaultwarden")
		assert.NotContains(t, string(files["deploy/configs/caddy/Caddyfile."+env]), "passwords."+env)
		assert.NotContains(t, string(files["deploy/configs/postgresql/init-databases.sh"]), "vaultwarden")
		assert.NotContains(t, string(files["deploy/configs/backup/pre-backup.sh"]), "vaultwarden")
	}
}

func filesFor(t *testing.T, svc *Service, env string) map[string][]byte {
	t.Helper()
	files, err := svc.RenderEnv(env)
	require.NoError(t, err)
	return files
}

func TestDisablingOneServiceLeavesTheRestRendered(t *testing.T) {
	svc := projectWithServices(t, map[string]bool{config.ServicePhotos: false})
	for _, env := range []string{"dev", "homelab", "prod"} {
		t.Run(env, func(t *testing.T) {
			files, err := svc.RenderEnv(env)
			require.NoError(t, err)
			domain := map[string]string{"dev": "dev.test", "homelab": "homelab.test", "prod": "prod.test"}[env]

			assert.NotContains(t, string(files["deploy/docker/docker-compose.yml"]), "\n  immich-server:\n")
			assert.Contains(t, string(files["deploy/docker/docker-compose.yml"]), "\n  seafile:\n", "drive stays")
			assert.Contains(t, string(files["deploy/docker/docker-compose.yml"]), "\n  valkey:\n", "valkey is still needed by drive/wiki/accounting")

			caddy := string(files["deploy/configs/caddy/Caddyfile."+env])
			assert.NotContains(t, caddy, "photos."+domain)
			assert.Contains(t, caddy, "https://drive."+domain+" {", "enabled app keeps its site block")

			autheliaPath := "deploy/configs/authelia/configuration." + env + ".yml"
			if env == "dev" {
				autheliaPath = "deploy/configs/authelia/configuration.yml"
			}
			authelia := string(files[autheliaPath])
			assert.NotContains(t, authelia, "client_id: immich")
			assert.NotContains(t, authelia, "photos."+domain)
			assert.Contains(t, authelia, "client_id: seafile")

			initScript := string(files["deploy/configs/postgresql/init-databases.sh"])
			assert.NotContains(t, initScript, "IMMICH_DB_PASSWORD")
			assert.Contains(t, initScript, `EXPECTED_DBS="authelia affine vaultwarden"`, "wiki and the default vault keep their databases")

			runBackup := string(files["deploy/configs/backup/run-backup.sh"])
			assert.NotContains(t, runBackup, "/data/immich")
			assert.Contains(t, runBackup, "/data/seafile")
		})
	}
}

func TestDevResourceCapsAndMachineLearning(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)

	var proj config.Project
	require.NoError(t, yaml.Unmarshal(fixture, &proj))

	dev, ok := proj.Environments["dev"]
	require.True(t, ok)
	dev.Compose.Resources = map[string]*config.ServiceResource{
		"immich-server": {Memory: "1G", CPUs: "1.0"},
	}
	off := false
	dev.ImmichMachineLearning = &off
	proj.Environments["dev"] = dev

	raw, err := yaml.Marshal(&proj)
	require.NoError(t, err)

	files, err := serviceWithConfig(t, raw).RenderEnv("dev")
	require.NoError(t, err)

	compose := string(files["deploy/docker/docker-compose.dev.yml"])
	assert.Contains(t, compose,
		"    deploy:\n      resources:\n        limits:\n          memory: 1G\n          cpus: \"1.0\"")
	assert.NotContains(t, compose, "memory: 128M", "services absent from resources must not be capped")

	cfg := string(files["deploy/configs/immich/immich.json"])
	assert.Contains(t, cfg, "\"machineLearning\": {\n    \"enabled\": false\n  }")

	// Unset keeps the default: no block, ML on.
	files, err = repoTemplatesService(t).RenderEnv("dev")
	require.NoError(t, err)
	assert.NotContains(t, string(files["deploy/configs/immich/immich.json"]), "machineLearning")
}

// TestCaddyfilePerEnvironment locks dev and public Caddyfile shapes.
func TestCaddyfilePerEnvironment(t *testing.T) {
	svc := repoTemplatesService(t)

	cases := []struct {
		env     string
		want    []string
		notWant []string
	}{
		{
			env: "dev",
			want: []string{
				"tls internal",
				"redir https://{host}{uri} 302",
				"@api path /api2/*",
				"@shared path /f/* /d/*",
				"@api path /api/* /socket.io/* /mcp /mcp/*",
				"reverse_proxy @api kitchenowl-web:8080",
				`realm=\"Test Cloud\"`,
				"email dev@local",
				"admin caddy:2019",
			},
			notWant: []string{"import header_security", "cert_issuer acme", "@passthrough", "{host}{uri} 301"},
		},
		{
			env: "homelab",
			want: []string{
				"import header_security",
				"cert_issuer acme",
				"token {env.DESEC_TOKEN}",
				"resolvers ns1.desec.io ns2.desec.io",
				"redir https://{host}{uri} 301",
				"@passthrough path",
				"@api path /api/* /socket.io/* /mcp /mcp/*",
				"reverse_proxy @api kitchenowl-web:8080",
				"https://shopping.homelab.test",
				`realm=\"Homelab\"`,
				"email admin@homelab.test",
				"admin caddy:2019",
			},
			notWant: []string{"tls internal", "@api path /api2/*", "admin off"},
		},
		{
			env: "prod",
			want: []string{
				"import header_security",
				"@passthrough path",
				"@api path /api/* /socket.io/* /mcp /mcp/*",
				"https://shopping.prod.test",
				`realm=\"Test Cloud\"`,
				"email hello@prod.test",
				"admin off",
			},
			notWant: []string{"tls internal", "cert_issuer acme", "admin caddy:2019"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			files, err := svc.RenderEnv(tc.env)
			require.NoError(t, err)
			got := string(files["deploy/configs/caddy/Caddyfile."+tc.env])
			for _, w := range tc.want {
				assert.Contains(t, got, w)
			}
			for _, n := range tc.notWant {
				assert.NotContains(t, got, n)
			}
		})
	}
}

func TestCalDAVAuthzFailsClosed(t *testing.T) {
	svc := repoTemplatesService(t)

	for _, env := range []string{"dev", "homelab", "prod"} {
		t.Run(env, func(t *testing.T) {
			files, err := svc.RenderEnv(env)
			require.NoError(t, err)
			got := string(files["deploy/configs/caddy/Caddyfile."+env])

			for _, h := range []string{"Remote-User", "Remote-Groups", "Remote-Email", "Remote-Name"} {
				assert.Contains(t, got, "request_header -"+h,
					"identity header %s must be stripped from client input", h)
			}
			// Two sites mean two catch-all terminations.
			assert.Equal(t, 2, strings.Count(got, "handle_response {\n      respond 502\n    }"),
				"both Radicale sites must fail closed on a non-verdict answer")
		})
	}
}

func TestAutheliaTrustsTheEdge(t *testing.T) {
	svc := repoTemplatesService(t)

	for _, env := range []string{"dev", "homelab", "prod"} {
		files, err := svc.RenderEnv(env)
		require.NoError(t, err)
		got := string(files["deploy/configs/authelia/configuration."+env+".yml"])
		if got == "" {
			got = string(files["deploy/configs/authelia/configuration.yml"]) // dev is single-tenant
		}
		require.NotEmpty(t, got)

		assert.Contains(t, got, "forward-auth:")
		assert.Contains(t, got, "basic-auth:")
	}
}

// TestEdgeNetworkInertWithoutExternalServices checks the edge-network off switch.
func TestEdgeNetworkInertWithoutExternalServices(t *testing.T) {
	svc := repoTemplatesService(t)

	for _, env := range []string{"dev", "homelab", "prod"} {
		files, err := svc.RenderEnv(env)
		require.NoError(t, err)
		require.NotEmpty(t, files)
		for path, content := range files {
			got := string(content)
			assert.NotContains(t, got, "-edge", "%s leaked the edge network name", path)
			assert.NotContains(t, got, "external: true", "%s leaked an external network declaration", path)
			assert.NotContains(t, got, "# External service", "%s leaked an edge-hosted site block", path)
		}
	}
}

// TestEdgeNetworkRendersOnlyForDeclaringEnv checks per-env edge-network gating.
func TestEdgeNetworkRendersOnlyForDeclaringEnv(t *testing.T) {
	svc := serviceWithConfig(t, withExternalServicesFixture(t))

	dev, err := svc.RenderEnv("dev")
	require.NoError(t, err)
	gotCompose := string(dev["deploy/docker/docker-compose.dev.yml"])
	assert.Contains(t, gotCompose, "testproject-edge:")
	assert.Contains(t, gotCompose, "testproject-edge:\n    volumes:")
	assert.NotContains(t, gotCompose, "testproject-edge:    volumes:")
	assert.Contains(t, gotCompose, "external: true")
	gotCaddy := string(dev["deploy/configs/caddy/Caddyfile.dev"])
	assert.Contains(t, gotCaddy, `# External service "sample"`)
	assert.Contains(t, gotCaddy, "reverse_proxy sample:5999")

	other, err := svc.RenderEnv("homelab")
	require.NoError(t, err)
	for path, content := range other {
		got := string(content)
		assert.NotContains(t, got, "-edge", "%s leaked dev's edge network into another env", path)
		assert.NotContains(t, got, "external: true", path)
	}
}

func TestEdgeNetworkComposeVolumesNewline(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	envs := doc["environments"].(map[string]any)
	for _, name := range []string{"dev", "homelab", "prod"} {
		env := envs[name].(map[string]any)
		env["external_services"] = map[string]any{
			"sample": map[string]any{"subdomain": "sample", "upstream": "sample:5999"},
		}
	}
	fixture, err := yaml.Marshal(doc)
	require.NoError(t, err)
	svc := serviceWithConfig(t, fixture)

	cases := []struct{ env, path string }{
		{"dev", "deploy/docker/docker-compose.dev.yml"},
		{"homelab", "deploy/docker/docker-compose.homelab.yml"},
		{"prod", "deploy/docker/docker-compose.prod.yml"},
	}
	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			files, err := svc.RenderEnv(tc.env)
			require.NoError(t, err)
			got := string(files[tc.path])
			assert.Contains(t, got, "testproject-edge:\n    volumes:")
			assert.NotContains(t, got, "testproject-edge:    volumes:")
		})
	}
}

func TestKitchenOwlLimitsRender(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var proj config.Project
	require.NoError(t, yaml.Unmarshal(fixture, &proj))
	home := proj.Environments["homelab"]
	home.Compose.Resources = map[string]*config.ServiceResource{
		"kitchenowl-back": {Memory: "256M", CPUs: "0.5"},
		"kitchenowl-web":  {Memory: "64M", CPUs: "0.1"},
	}
	proj.Environments["homelab"] = home
	raw, err := yaml.Marshal(&proj)
	require.NoError(t, err)

	files, err := serviceWithConfig(t, raw).RenderEnv("homelab")
	require.NoError(t, err)
	compose := string(files["deploy/docker/docker-compose.homelab.yml"])
	assert.Contains(t, compose, "  kitchenowl-back:\n    restart: unless-stopped\n    deploy:\n      resources:\n        limits:\n          memory: 256M\n          cpus: \"0.5\"")
	assert.Contains(t, compose, "  kitchenowl-web:\n    restart: unless-stopped\n    deploy:\n      resources:\n        limits:\n          memory: 64M\n          cpus: \"0.1\"")
}

// withExternalServicesFixture adds external_services to the render fixture.
func withExternalServicesFixture(t *testing.T) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	dev := doc["environments"].(map[string]any)["dev"].(map[string]any)
	dev["external_services"] = map[string]any{
		"sample": map[string]any{"subdomain": "sample", "upstream": "sample:5999"},
	}
	out, err := yaml.Marshal(doc)
	require.NoError(t, err)
	return out
}

const copyManifest = `entries:
  - template: hello.tmpl
    output: deploy/out/{{env}}.txt
    header: "#"
  - copy: deploy/configs/run-backup.sh
    mode: "755"
  - copy: deploy/configs/otel
`

func TestGenerateCopiesStaticAssets(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, copyManifest, testTemplates())
	withStatic(t, src, "deploy/configs/run-backup.sh", 0o755, "#!/bin/sh\necho backup\n")
	withStatic(t, src, "deploy/configs/otel/loki.yml", 0o644, "auth_enabled: false\n")
	withStatic(t, src, "deploy/configs/otel/grafana/dashboards/a.json", 0o644, "{}\n")
	svc, _ := newTestService(t, paths, src)

	mustGenerateAll(t, svc)

	script := filepath.Join(paths.ProjectRoot, "deploy/configs/run-backup.sh")
	content, err := os.ReadFile(script)
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\necho backup\n", string(content))
	info, err := os.Stat(script)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(), "exec bit must come from the payload")

	nested, err := os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/configs/otel/grafana/dashboards/a.json"))
	require.NoError(t, err)
	assert.Equal(t, "{}\n", string(nested), "directory copies recurse")

	plain, err := os.Stat(filepath.Join(paths.ProjectRoot, "deploy/configs/otel/loki.yml"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), plain.Mode().Perm())
}

func TestCheckDetectsPermissionsDrift(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, copyManifest, testTemplates())
	withStatic(t, src, "deploy/configs/run-backup.sh", 0o755, "#!/bin/sh\n")
	withStatic(t, src, "deploy/configs/otel/loki.yml", 0o644, "auth_enabled: false\n")
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	require.NoError(t, os.Chmod(filepath.Join(paths.ProjectRoot, "deploy/configs/run-backup.sh"), 0o644))
	drift, err := svc.Check(nil)
	require.Error(t, err)
	msgs := driftMessages(drift)
	assert.Contains(t, msgs, "permissions drift: deploy/configs/run-backup.sh")
}

func TestSyncProtocolConflictForceAdopt(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	svc.Version = "v1.2.3"
	mustGenerateAll(t, svc)

	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", st.AssetsVersion)
	assert.NotEmpty(t, st.Managed["deploy/out/dev.txt"])

	edited := filepath.Join(paths.ProjectRoot, "deploy/out/dev.txt")
	require.NoError(t, os.WriteFile(edited, []byte("mine\n"), 0o600))

	res, err := svc.GenerateAll(ApplyOptions{})
	require.NoError(t, err)
	require.Len(t, res.Conflicts, 1)
	got, err := os.ReadFile(edited)
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(got))

	// Adopt leaves the operator's file unmanaged.
	res, err = svc.GenerateAll(ApplyOptions{Adopt: true})
	require.NoError(t, err)
	assert.Contains(t, res.Adopted, "deploy/out/dev.txt")
	st, err = state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.True(t, st.IsOptedOut("deploy/out/dev.txt"))
	drift, err := svc.Check(nil)
	require.NoError(t, err)
	assert.Empty(t, drift)

	// Force overwrites a fresh conflict on still-managed prod.txt.
	prod := filepath.Join(paths.ProjectRoot, "deploy/out/prod.txt")
	require.NoError(t, os.WriteFile(prod, []byte("scratch\n"), 0o600))
	res, err = svc.GenerateAll(ApplyOptions{Force: true})
	require.NoError(t, err)
	assert.Empty(t, res.Conflicts)
	got, err = os.ReadFile(prod)
	require.NoError(t, err)
	assert.Contains(t, string(got), "domain=example.com")
}

func TestPerEnvGenerateKeepsOtherBaselines(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Contains(t, st.Managed, "deploy/out/prod.txt")

	mustGenerate(t, svc, "dev") // subset plan must NOT retire prod entries
	st, err = state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Contains(t, st.Managed, "deploy/out/prod.txt")
	_, err = os.Stat(filepath.Join(paths.ProjectRoot, "deploy/out/prod.txt"))
	require.NoError(t, err)
}

func TestGenerateAllRetiresDroppedFiles(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	mustGenerateAll(t, svc)

	m := src.(fstest.MapFS)
	m["templates/manifest.yaml"] = &fstest.MapFile{Data: []byte(`entries:
  - template: hello.tmpl
    output: deploy/out/{{env}}.txt
    header: "#"
`)}

	// Edited prod.json is kept; untouched dev.json is retired.
	require.NoError(t, os.WriteFile(filepath.Join(paths.ProjectRoot, "deploy/out/prod.json"), []byte("theirs\n"), 0o600))
	res, err := svc.GenerateAll(ApplyOptions{})
	require.NoError(t, err)
	assert.Contains(t, res.Deleted, "deploy/out/dev.json")
	assert.Contains(t, res.Unmanaged, "deploy/out/prod.json")

	_, err = os.Stat(filepath.Join(paths.ProjectRoot, "deploy/out/dev.json"))
	assert.True(t, os.IsNotExist(err))
	got, err := os.ReadFile(filepath.Join(paths.ProjectRoot, "deploy/out/prod.json"))
	require.NoError(t, err)
	assert.Equal(t, "theirs\n", string(got))

	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.NotContains(t, st.Managed, "deploy/out/prod.json", "unmanaged files leave the baseline")
}

func TestCopyInvalidModeErrors(t *testing.T) {
	manifest := "entries:\n  - copy: deploy/x.sh\n    mode: \"9998\"\n"
	paths, src := newTestProject(t, testProjectYAML, manifest, nil)
	withStatic(t, src, "deploy/x.sh", 0, "x\n")
	svc, _ := newTestService(t, paths, src)

	_, err := svc.GenerateAll(ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid mode "9998"`)
}

func TestGenerateRefusesSymlinkedTargetOutsideRoot(t *testing.T) {
	manifestYAML := `entries:
  - template: hello.tmpl
    output: deploy/out.json
`
	paths, src := newTestProject(t, testProjectYAML, manifestYAML, testTemplates())
	svc, _ := newTestService(t, paths, src)

	outside := filepath.Join(t.TempDir(), "authorized_keys")
	require.NoError(t, os.WriteFile(outside, []byte("original\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(paths.ProjectRoot, "deploy"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(paths.ProjectRoot, "deploy", "out.json")))

	_, err := svc.Generate("dev", ApplyOptions{Force: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resolves outside the project root")

	b, readErr := os.ReadFile(outside)
	require.NoError(t, readErr)
	assert.Equal(t, "original\n", string(b), "the symlink target must survive untouched")
}

func TestGenerateRefusesDanglingSymlinkOutsideRoot(t *testing.T) {
	cases := map[string]func(t *testing.T, link string) string{
		"dangling": func(t *testing.T, link string) string {
			target := filepath.Join(t.TempDir(), "authorized_keys")
			require.NoError(t, os.Symlink(target, link))
			return target
		},
		"relative escape": func(t *testing.T, link string) string {
			target := filepath.Join("..", "..", "escaped.json")
			require.NoError(t, os.Symlink(target, link))
			return filepath.Clean(filepath.Join(filepath.Dir(link), target))
		},
		"chained through root": func(t *testing.T, link string) string {
			hop := filepath.Join(filepath.Dir(link), "hop.json")
			target := filepath.Join(t.TempDir(), "authorized_keys")
			require.NoError(t, os.Symlink(hop, link))
			require.NoError(t, os.Symlink(target, hop))
			return target
		},
		"outside directory ancestor": func(t *testing.T, link string) string {
			sub := filepath.Join(t.TempDir(), "sub")
			require.NoError(t, os.Mkdir(sub, 0o755))
			require.NoError(t, os.Remove(filepath.Dir(link)))
			require.NoError(t, os.Symlink(sub, filepath.Dir(link)))

			target := filepath.Join(sub, "gone.json")
			require.NoError(t, os.Symlink(target, link))
			return target
		},
	}

	for name, plant := range cases {
		t.Run(name, func(t *testing.T) {
			manifestYAML := `entries:
  - template: hello.tmpl
    output: deploy/out.json
`
			paths, src := newTestProject(t, testProjectYAML, manifestYAML, testTemplates())
			svc, _ := newTestService(t, paths, src)
			link := filepath.Join(paths.ProjectRoot, "deploy", "out.json")
			require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
			target := plant(t, link)

			_, err := svc.Generate("dev", ApplyOptions{Force: true})
			require.Error(t, err, "%s must not be written through", target)
			assert.Contains(t, err.Error(), "resolves outside the project root")

			_, statErr := os.Stat(target)
			assert.True(t, errors.Is(statErr, os.ErrNotExist),
				"the write must not create the outside target: %v", statErr)
		})
	}
}

func TestGenerateWritesThroughInRootSymlink(t *testing.T) {
	manifestYAML := `entries:
  - template: hello.tmpl
    output: deploy/out.json
`
	paths, src := newTestProject(t, testProjectYAML, manifestYAML, testTemplates())
	svc, _ := newTestService(t, paths, src)

	require.NoError(t, os.MkdirAll(filepath.Join(paths.ProjectRoot, "deploy"), 0o755))
	real := filepath.Join(paths.ProjectRoot, "deploy", "real.json")
	link := filepath.Join(paths.ProjectRoot, "deploy", "out.json")
	require.NoError(t, os.Symlink(real, link))

	_, err := svc.Generate("dev", ApplyOptions{Force: true})
	require.NoError(t, err)

	b, readErr := os.ReadFile(real)
	require.NoError(t, readErr)
	assert.Contains(t, string(b), "env=dev")
}
