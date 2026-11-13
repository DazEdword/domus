package backup

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// testProjectSlug is the project_slug carried by the fixture project.yaml.
// Compose volume names in assertions are derived from it (<project>_<volume>).
const testProjectSlug = "testproject"

func newTestBackupService(t *testing.T, ctrl *gomock.Controller, mockRunner command.Runner, root string) (*BackupService, *MockComposeManager) {
	t.Helper()
	mockCompose := NewMockComposeManager(ctrl)
	bs, err := NewBackupService(root,
		WithRunner(mockRunner),
		WithEnvLoader(env.NewLoader(mockRunner, root)),
		WithComposeManager(mockCompose),
		WithLogger(slog.New(slog.DiscardHandler)),
	)
	require.NoError(t, err)
	return bs, mockCompose
}

type fixtureOpts struct {
	repo        string
	secrets     bool
	sopsKey     bool
	envName     string
	domain      string
	environment string
}

type FixtureOption func(*fixtureOpts)

func withRepo(repo string) FixtureOption {
	return func(o *fixtureOpts) {
		o.repo = repo
	}
}

func withSecrets() FixtureOption {
	return func(o *fixtureOpts) {
		o.secrets = true
	}
}

func withSopsKey() FixtureOption {
	return func(o *fixtureOpts) {
		o.sopsKey = true
	}
}

func withEnvName(name string) FixtureOption {
	return func(o *fixtureOpts) {
		o.envName = name
	}
}

func withDomain(domain string) FixtureOption {
	return func(o *fixtureOpts) {
		o.domain = domain
	}
}

func withEnvironment(environment string) FixtureOption {
	return func(o *fixtureOpts) {
		o.environment = environment
	}
}

func setupFixture(t *testing.T, opts ...FixtureOption) string {
	t.Helper()

	o := fixtureOpts{
		envName:     "dev",
		domain:      "dev.local",
		environment: "development",
	}
	for _, opt := range opts {
		opt(&o)
	}

	root := t.TempDir()

	// Restore loads dev's deployment (and the volume name prefix) from
	// project.yaml, so every fixture needs a parseable project file.
	projectContent := "shared:\n" +
		"  branding:\n" +
		"    project_slug: " + testProjectSlug + "\n" +
		"  subdomains:\n" +
		"    auth: auth\n" +
		"environments:\n" +
		"  dev:\n" +
		"    name: dev\n" +
		"    domain: dev.test\n"
	if err := os.WriteFile(filepath.Join(root, "project.yaml"), []byte(projectContent), 0644); err != nil {
		t.Fatal(err)
	}

	envDir := filepath.Join(root, "deploy", "env")
	if err := os.MkdirAll(envDir, 0755); err != nil {
		t.Fatal(err)
	}

	envContent := "DOMAIN=" + o.domain + "\nENVIRONMENT=" + o.environment + "\n" +
		// Real env files carry the postgres user; restore's staged
		// startup requires it (waitForPostgresReady probes as this user).
		"POSTGRES_USER=postgres\n"
	if o.repo != "" {
		envContent += "RESTIC_REPOSITORY=" + o.repo + "\n"
	}
	if err := os.WriteFile(filepath.Join(envDir, ".env."+o.envName), []byte(envContent), 0644); err != nil {
		t.Fatal(err)
	}

	if o.secrets {
		if err := os.WriteFile(filepath.Join(envDir, "secrets."+o.envName+".enc.yaml"), []byte("encrypted: fake-encrypted-content"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if o.sopsKey {
		sopsDir := filepath.Join(root, ".sops", o.envName)
		if err := os.MkdirAll(sopsDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sopsDir, "keys.txt"), []byte("key"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}
