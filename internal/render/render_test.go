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

// repoTemplatesService renders the payload shipped in the test binary
// (internal/assets — the same bytes users get) against
// testdata/testproject.yaml. The template contract tests therefore assert
// against synthetic, fixture-owned values instead of the live deployment
// config in the repo's own project.yaml.
func repoTemplatesService(t *testing.T) *Service {
	t.Helper()

	fixture, err := os.ReadFile(filepath.Join("testdata", "testproject.yaml"))
	require.NoError(t, err)
	return serviceWithConfig(t, fixture)
}

// serviceWithConfig renders the embedded payload against the given
// project.yaml bytes, for behaviors the checked-in fixture cannot express
// (e.g. external_services variants).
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

// newTestProject builds a minimal project (project.yaml in a temp dir) plus
// an in-memory payload (manifest + templates) and returns both. The payload
// is a MapFS standing in for the embedded assets, so copy tests can add a
// static/ subtree with explicit modes.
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

// withStatic seeds a static/ payload file (relative to the static/ root,
// matching a manifest `copy:` path) into a MapFS built by newTestProject.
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

	// The sync protocol keeps the hand edit (a fresh generate does not
	// clobber it silently) and stages the incoming content beside it;
	// prod.json is outside dev's plan and stays missing.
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

// The committed-tree drift guard (formerly TestRepoTemplatesUpToDate) moved
// with the instance split: the tooling-side equivalent is the sample
// round-trip in internal/cli (TestEnvGenerateSampleRoundTrip), and real
// projects self-check with `domus env generate --check --all`.

// TestAutheliaConfigPerEnvironment locks the authelia template's per-env
// shapes and the envRef escape (Authelia's `{{ env ... }}` filters must pass
// through the Go template untouched).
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
				`"group:admin"`,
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
			notWant: []string{"tls internal", `"group:admin"`, "disable_starttls", "policy: two_factor"},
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

// TestForeachLLDAPBootstrap locks the foreach mechanism: one template expands
// to one file per user/group, password/avatar are conditional, and empty
// collections still ensure their directories.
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

	// Empty collections: no user files, but the dirs are ensured.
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

// TestComposeOverrides locks the per-env compose override shapes.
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
				// Edge publishes on loopback only (runner hosts can hold :443,
				// actions/runner-images#15496) and services reach auth through
				// the caddy network alias, never a host-gateway hairpin.
				`"127.0.0.1:443:443"`, "aliases:\n          - auth.dev.test",
			},
			notWant: []string{
				// No compose.resources in the fixture: no service gets a
				// deploy block (caps render only for listed services).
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

	// Base compose is env-agnostic (shared scope) and must not carry the
	// dev-flavored fallbacks it used to.
	base, err := svc.RenderEnv("dev")
	require.NoError(t, err)
	gotBase := string(base["deploy/docker/docker-compose.yml"])
	leakedDevDefaults := []string{
		"auth.dev.test",
		"accounting.dev.test",
		"admin@dev.test",
		"dev@example.com",
		"noreply@dev.test",
		"smtp.gmail.com", // legacy template fallback, must be gone
	}
	for _, n := range leakedDevDefaults {
		assert.NotContains(t, gotBase, n, "base compose must not embed dev-flavored defaults")
	}

	// kitchenowl-back fetches the issuer's OIDC discovery document at
	// startup and exits when it is unreachable; authelia must be SERVING,
	// not merely started — dev's restart:no turns that race into a failed
	// deploy (the cold-start e2e abort CI saw).
	assert.Contains(t, gotBase, "authelia:\n        condition: service_healthy",
		"kitchenowl-back must wait on authelia health, not just start")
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

	// Unset (nil) keeps the pre-existing behavior: no block, ML on.
	files, err = repoTemplatesService(t).RenderEnv("dev")
	require.NoError(t, err)
	assert.NotContains(t, string(files["deploy/configs/immich/immich.json"]), "machineLearning")
}

// TestCaddyfilePerEnvironment locks the structural differences between the
// internal (dev) and public (homelab/prod) Caddyfile shapes.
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
			// Two sites (calendar + contacts), so two catch-all terminations.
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

		// The endpoints Caddy's forward_auth targets must stay declared.
		assert.Contains(t, got, "forward-auth:")
		assert.Contains(t, got, "basic-auth:")
	}
}

// TestEdgeNetworkInertWithoutExternalServices pins the off switch: an
// environment with no external_services renders zero references to the shared
// edge network, so deploy up/down never require the network to exist. If an
// {{ if .Cfg.ExternalServices }} guard were ever dropped, this fails here
// instead of on a host that never adopted external services.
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

// TestEdgeNetworkRendersOnlyForDeclaringEnv is the on-switch twin: declaring
// externals for dev flips its overlay and Caddyfile to the network, while a
// sibling environment in the same project stays inert.
func TestEdgeNetworkRendersOnlyForDeclaringEnv(t *testing.T) {
	svc := serviceWithConfig(t, withExternalServicesFixture(t))

	dev, err := svc.RenderEnv("dev")
	require.NoError(t, err)
	gotCompose := string(dev["deploy/docker/docker-compose.dev.yml"])
	assert.Contains(t, gotCompose, "testproject-edge:")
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

// withExternalServicesFixture returns the render fixture with the exact
// dev external_services block the templates guard on, spliced in via YAML so
// the rest of the fixture keeps its fixture-owned values.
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

// --- payload copies (static assets) -------------------------------------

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

// --- sync protocol: baselines, conflicts, adopt, force, retire -----------

func TestSyncProtocolConflictForceAdopt(t *testing.T) {
	paths, src := newTestProject(t, testProjectYAML, testManifest, testTemplates())
	svc, _ := newTestService(t, paths, src)
	svc.Version = "v1.2.3"
	mustGenerateAll(t, svc)

	// The baseline recorded every managed file and stamped the version.
	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", st.AssetsVersion)
	assert.NotEmpty(t, st.Managed["deploy/out/dev.txt"])

	edited := filepath.Join(paths.ProjectRoot, "deploy/out/dev.txt")
	require.NoError(t, os.WriteFile(edited, []byte("mine\n"), 0o600))

	// Conflict: edits kept, incoming staged, no silent loss.
	res, err := svc.GenerateAll(ApplyOptions{})
	require.NoError(t, err)
	require.Len(t, res.Conflicts, 1)
	got, err := os.ReadFile(edited)
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(got))

	// Adopt: the operator wins durably — unmanaged from now on, and
	// --check stops reporting it as drift.
	res, err = svc.GenerateAll(ApplyOptions{Adopt: true})
	require.NoError(t, err)
	assert.Contains(t, res.Adopted, "deploy/out/dev.txt")
	st, err = state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.True(t, st.IsOptedOut("deploy/out/dev.txt"))
	drift, err := svc.Check(nil)
	require.NoError(t, err)
	assert.Empty(t, drift)

	// Force on a fresh conflict overwrites (checked on prod.txt, which
	// adopt left managed).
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

	// Upstream drops json.tmpl from the manifest.
	m := src.(fstest.MapFS)
	m["templates/manifest.yaml"] = &fstest.MapFile{Data: []byte(`entries:
  - template: hello.tmpl
    output: deploy/out/{{env}}.txt
    header: "#"
`)}

	// prod.json is edited on disk → kept, unmanaged; dev.json untouched →
	// retired for real.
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
			// "../../escaped.json" from <root>/deploy lands beside the root.
			target := filepath.Join("..", "..", "escaped.json")
			require.NoError(t, os.Symlink(target, link))
			return filepath.Clean(filepath.Join(filepath.Dir(link), target))
		},
		"chained through root": func(t *testing.T, link string) string {
			// link -> in-root hop -> outside: only the whole chain shows it.
			hop := filepath.Join(filepath.Dir(link), "hop.json")
			target := filepath.Join(t.TempDir(), "authorized_keys")
			require.NoError(t, os.Symlink(hop, link))
			require.NoError(t, os.Symlink(target, hop))
			return target
		},
		"outside directory ancestor": func(t *testing.T, link string) string {
			// deploy/ is the escape: a link to an outside directory with a
			// dangling leaf inside it.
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
