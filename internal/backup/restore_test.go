package backup

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func newTestRestoreService(t *testing.T, ctrl *gomock.Controller, mockRunner *command.MockRunner, root string) (*RestoreService, *MockComposeManager) {
	t.Helper()
	mockCompose := NewMockComposeManager(ctrl)
	rs := NewRestoreService(mockRunner, env.NewLoader(mockRunner, root), mockCompose, file.NewFileManager(), root)
	// Per-run restore dirs are created under TempRoot; point it at a
	// test-owned dir so cleanup is verifiable and isolated.
	rs.TempRoot = t.TempDir()
	rs.HealthyWait = 1 * time.Millisecond
	rs.HealthyMaxRetries = 3
	return rs, mockCompose
}

func restoreFileFor(root string) string {
	return filepath.Join(root, "deploy", "docker", "docker-compose.dev.restore.yml")
}

// expectTempDirCleanup stubs the alpine temp-dir cleanup that Restore defers
// on EVERY path (success included). The per-run dir path is dynamic, so only
// the mount arg is wildcarded; tests that assert cleanup behavior stub Run
// themselves instead of calling this.
func expectTempDirCleanup(mockRunner *command.MockRunner, ctx context.Context) {
	mockRunner.EXPECT().Run(ctx, "docker", "run", "--rm", "-v", gomock.Any(),
		"alpine", "sh", "-c", "find /to-delete -mindepth 1 -delete").Return(nil)
}

func snapshotJSON(id, ts string) string {
	return `[{"id":"` + id + `","time":"` + ts + `","hostname":"dev","tags":[],"paths":[]}]`
}

func baseRestoreConfig() RestoreConfig {
	return RestoreConfig{
		Source:       env.SourceBackblaze,
		From:         env.EnvDev,
		Destination:  env.EnvDev,
		VolumeSuffix: VolumeSuffixRestored,
	}
}

func TestVolumeSuffixValidate(t *testing.T) {
	cases := []struct {
		name    string
		suffix  VolumeSuffix
		wantErr bool
	}{
		{"primary is valid", VolumeSuffixPrimary, false},
		{"restore is valid", VolumeSuffixRestored, false},
		{"unknown suffix rejected", VolumeSuffix("tmp"), true},
		{"case must match exactly", VolumeSuffix("RESTORE"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.suffix.Validate()
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid volume suffix")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestVolumeSuffixApply(t *testing.T) {
	assert.Equal(t, "immich_data", VolumeSuffixPrimary.apply("immich_data"))
	assert.Equal(t, "immich_data_restored", VolumeSuffixRestored.apply("immich_data"))
	assert.True(t, VolumeSuffixPrimary.IsPrimary())
	assert.False(t, VolumeSuffixRestored.IsPrimary())
	assert.Equal(t, testProjectSlug+"_immich_data_restored", volumeName(testProjectSlug, "immich_data", VolumeSuffixRestored))
	assert.Equal(t, testProjectSlug+"_immich_data", volumeName(testProjectSlug, "immich_data", VolumeSuffixPrimary))
}

func TestRestoreConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     RestoreConfig
		wantErr string
	}{
		{"primary dev ok", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvDev, Destination: env.EnvDev}, ""},
		{"primary non-dev in-env ok", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvProd, Destination: env.EnvProd}, ""},
		{"primary cross-env rejected", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvHomelab, Destination: env.EnvProd}, "restricted to each environment"},
		{"verify cross-env restored ok", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvHomelab, Destination: env.EnvDev, VolumeSuffix: VolumeSuffixRestored}, ""},
		{"restore suffix ok", baseRestoreConfig(), ""},
		{"restored suffix off dev rejected", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvProd, Destination: env.EnvProd, VolumeSuffix: VolumeSuffixRestored}, "does not support volume"},
		{"invalid source", RestoreConfig{Source: env.RestoreSource("nfs"), From: env.EnvDev, Destination: env.EnvDev}, "invalid source"},
		{"invalid from env", RestoreConfig{Source: env.SourceBackblaze, From: "staging", Destination: env.EnvDev}, "invalid environment"},
		{"invalid suffix", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvDev, Destination: env.EnvDev, VolumeSuffix: "tmp"}, "invalid volume suffix"},
		{"unknown destination", RestoreConfig{Source: env.SourceBackblaze, From: env.EnvDev, Destination: "staging"}, "invalid environment"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestRestoreReturnsDevDeployment(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)
	expectTempDirCleanup(mockRunner, ctx)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile}).AnyTimes()

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("restore ok", nil)

	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)
	mockCompose.EXPECT().UpServices(ctx, "dev", gomock.Any(), []string{"postgres", "valkey"}, restoreFile).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", gomock.Any(), gomock.Any(), restoreFile).Return("", nil)
	mockCompose.EXPECT().Up(ctx, "dev", gomock.Any(), restoreFile).Return(nil)

	cfg := baseRestoreConfig()
	destination, err := rs.Restore(ctx, cfg)
	require.NoError(t, err)

	// The service loads dev's project.yaml deployment and hands it back for
	// the CLI to print — the backup package renders nothing itself.
	assert.Equal(t, "dev.test", destination.Domain)
	assert.Equal(t, "https://auth.dev.test", destination.AccessURLs["Auth"])
}

func TestRestoreFailsFastWhenDestinationMissing(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	// Empty root: no project.yaml, so the destination load must fail before
	// any environment config is decrypted or any volume is touched (strict
	// gomock — no runner expectations — proves nothing else ran).
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	cfg := RestoreConfig{
		Source:      env.SourceBackblaze,
		From:        env.EnvDev,
		Destination: env.EnvDev,
	}
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load destination deployment")
}

func TestRestoreRejectsInvalidConfigBeforeAnyWork(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	_, err := rs.Restore(ctx, RestoreConfig{
		Source:      env.RestoreSource("invalid"),
		From:        env.EnvDev,
		Destination: env.EnvDev,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid source")

	_, err = rs.Restore(ctx, RestoreConfig{
		Source:       env.SourceBackblaze,
		From:         env.EnvDev,
		Destination:  env.EnvDev,
		VolumeSuffix: VolumeSuffix("tmp"),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid volume suffix")
}

func TestRestoreFailsOnEnvLoad(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	// Destination (project.yaml) loads fine; the missing .env.prod is what
	// must fail next. The restored suffix keeps the cross-env pairing legal:
	// it is the one mode where source and destination may differ.
	root := setupFixture(t)

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	cfg := RestoreConfig{
		Source:       env.SourceBackblaze,
		From:         env.EnvProd,
		Destination:  env.EnvDev,
		VolumeSuffix: VolumeSuffixRestored,
	}
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load environment config")
}

func TestRestoreFailsFastWhenResticUnconfigured(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	// No withRepo: the environment has no RESTIC_REPOSITORY configured.
	root := setupFixture(t, withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	cfg := baseRestoreConfig()
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_REPOSITORY not set for dev")
	// The mock compose manager has no expectations: any docker command here
	// (which would create the *_restored volumes) fails the test via strict
	// gomock — proving the workflow aborts before side effects.
}

func TestRestoreFailsOnSnapshotLookup(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile})

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("", errors.New("no snapshots"))

	cfg := baseRestoreConfig()
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get snapshots")
}

func TestRestoreRejectsUnknownSnapshotID(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile})
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)

	cfg := baseRestoreConfig()
	cfg.SnapshotID = "zzz999"
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "snapshot zzz999 not found")
	// Strict gomock: the failed lookup stopped the workflow before the stack
	// was stopped or any volume was touched.
}

func TestRestoreFailsOnStopStack(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile})
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(errors.New("down failed"))
	expectTempDirCleanup(mockRunner, ctx)

	cfg := baseRestoreConfig()
	cfg.SnapshotID = "abc123"
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to stop the destination stack")
}

func TestRestoreFailsOnResticRestore(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile}).AnyTimes()
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("", errors.New("restore failed"))
	expectTempDirCleanup(mockRunner, ctx)

	cfg := baseRestoreConfig()
	cfg.SnapshotID = "abc123"
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "restic restore failed")
	// The per-run temp dir is emptied on FAILURE paths too — partial
	// restored data must not linger. Only the empty dir shell survives
	// (the mount point cannot delete itself), so assert content-free.
	entries, readErr := os.ReadDir(rs.TempRoot)
	require.NoError(t, readErr)
	require.Len(t, entries, 1, "per-run restore dir shell is all that may remain")
	leftovers, readErr := os.ReadDir(filepath.Join(rs.TempRoot, entries[0].Name()))
	require.NoError(t, readErr)
	assert.Empty(t, leftovers, "temp dir must be emptied even when restore fails")
}

func TestRestoreFailsOnStartServices(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile}).AnyTimes()
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("restore ok", nil)
	mockCompose.EXPECT().UpServices(ctx, "dev", gomock.Any(), []string{"postgres", "valkey"}, restoreFile).Return(errors.New("up failed"))
	expectTempDirCleanup(mockRunner, ctx)

	cfg := baseRestoreConfig()
	cfg.SnapshotID = "abc123"
	_, err := rs.Restore(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to start services")
}

func TestRestorePrimarySuffixOmitsOverlayAndUsesPrimaryVolumes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	// Primary suffix: compose files are plain dev — every compose call is
	// matched with NO extra overlay file. Strict gomock fails if the overlay
	// leaks into primary mode.
	mockCompose.EXPECT().BuildComposeFilesWith("dev").Return([]string{"base.yml", "dev.yml"}).AnyTimes()
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false).Return(nil)
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("restore ok", nil)

	mockCompose.EXPECT().UpServices(ctx, "dev", gomock.Any(), []string{"postgres", "valkey"}).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", gomock.Any(), gomock.Any()).Return("", nil)
	mockCompose.EXPECT().Up(ctx, "dev", gomock.Any()).Return(nil)
	expectTempDirCleanup(mockRunner, ctx)

	cfg := RestoreConfig{
		Source:      env.SourceBackblaze,
		From:        env.EnvDev,
		Destination: env.EnvDev,
		SnapshotID:  "abc123",
	}
	_, err := rs.Restore(ctx, cfg)
	require.NoError(t, err)
}

func TestStartServicesFailsOnUpServices(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}
	restoreFile := restoreFileFor(root)

	mockCompose.EXPECT().UpServices(ctx, "dev", envVars, []string{"postgres", "valkey"}, restoreFile).Return(errors.New("up services failed"))

	err := rs.startServices(ctx, env.EnvDev, envVars, []string{restoreFile})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to start infrastructure")
}

func TestStartServicesFailsOnWaitForHealthy(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}
	restoreFile := restoreFileFor(root)

	mockCompose.EXPECT().UpServices(ctx, "dev", envVars, []string{"postgres", "valkey"}, restoreFile).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", []string{"pg_isready"}, envVars, restoreFile).Return("", errors.New("exec failed")).Times(3)

	err := rs.startServices(ctx, env.EnvDev, envVars, []string{restoreFile})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "postgres failed to become healthy")
}

func TestStartServicesFailsOnFinalUp(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}
	restoreFile := restoreFileFor(root)

	mockCompose.EXPECT().UpServices(ctx, "dev", envVars, []string{"postgres", "valkey"}, restoreFile).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", []string{"pg_isready"}, envVars, restoreFile).Return("", nil)
	mockCompose.EXPECT().Up(ctx, "dev", envVars, restoreFile).Return(errors.New("final up failed"))

	err := rs.startServices(ctx, env.EnvDev, envVars, []string{restoreFile})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "final up failed")
}

func TestStartServicesSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}

	mockCompose.EXPECT().UpServices(ctx, "dev", envVars, []string{"postgres", "valkey"}).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", []string{"pg_isready"}, envVars).Return("", nil)
	mockCompose.EXPECT().Up(ctx, "dev", envVars).Return(nil)

	// Primary mode: empty files slice must produce no variadic expectations.
	err := rs.startServices(ctx, env.EnvDev, envVars, nil)
	assert.NoError(t, err)
}

func TestWaitForPostgresReadyContextCancelled(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}
	restoreFile := restoreFileFor(root)

	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", []string{"pg_isready"}, envVars, restoreFile).Return("", errors.New("exec failed")).AnyTimes()

	err := rs.waitForPostgresReady(ctx, env.EnvDev, envVars, []string{restoreFile})
	require.Error(t, err)
	assert.Equal(t, context.Canceled, err)
}

func TestWaitForPostgresReadySucceedsOnFirstTry(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	envVars := map[string]string{}

	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", []string{"pg_isready"}, envVars).Return("", nil)

	err := rs.waitForPostgresReady(ctx, env.EnvDev, envVars, nil)
	assert.NoError(t, err)
}

func TestCopyToVolumesSkipsMissingSources(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	// No RunWithOutput expectations: strict gomock fails if any copy runs.
	err := rs.copyToVolumes(ctx, testProjectSlug, VolumeSuffixRestored, t.TempDir())
	assert.NoError(t, err)
}

func TestCopyToVolumesWipesAndCopiesWithSuffix(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "data/immich"), 0755))

	var copyArgs []string
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, args ...string) (string, error) {
		copyArgs = args
		return "", nil
	})

	err := rs.copyToVolumes(ctx, testProjectSlug, VolumeSuffixRestored, tmpDir)
	require.NoError(t, err)
	assert.Contains(t, copyArgs, "testproject_immich_data_restored:/dst")
	assert.Contains(t, copyArgs, "find /dst -mindepth 1 -delete && cp -a /src/. /dst/ && find /src -mindepth 1 -delete")
	// The src mount must be writable: the copy container deletes the
	// root-owned restored files from it after copying.
	assert.NotContains(t, copyArgs, filepath.Join(tmpDir, "data/immich")+":/src:ro")
	assert.Contains(t, copyArgs, filepath.Join(tmpDir, "data/immich")+":/src")
}

func TestCopyToVolumesPrimaryModeTargetsDefaultVolumes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "data/postgres"), 0755))

	var copyArgs []string
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, args ...string) (string, error) {
		copyArgs = args
		return "", nil
	})

	err := rs.copyToVolumes(ctx, testProjectSlug, VolumeSuffixPrimary, tmpDir)
	require.NoError(t, err)
	assert.Contains(t, copyArgs, "testproject_postgres_data:/dst")
	assert.NotContains(t, copyArgs, "testproject_postgres_data_restored:/dst")
}

func TestCopyToVolumesFailsOnCopyError(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "data/immich"), 0755))

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", gomock.Any()).Return("", errors.New("copy failed"))

	err := rs.copyToVolumes(ctx, testProjectSlug, VolumeSuffixRestored, tmpDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to copy")
}

func TestCopyToVolumesFailsOnStatError(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	tmpDir := t.TempDir()

	// data is a regular file, so stat'ing data/immich returns ENOTDIR —
	// an error distinct from "not found" that must abort the restore.
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "data"), []byte("not a dir"), 0644))

	err := rs.copyToVolumes(ctx, testProjectSlug, VolumeSuffixRestored, tmpDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to stat restore source")
}

func TestVolumeStatesMeasuresExistingOnly(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	names := []string{"testproject_immich_data", "testproject_postgres_data"}
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").
		Return("testproject_immich_data\ntestproject_other\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "run", "--rm", "-v", "testproject_immich_data:/v:ro", "alpine", "du", "-sb", "/v").
		Return("1234\t/v\n", nil)

	states, err := rs.volumeStates(ctx, names)
	require.NoError(t, err)
	require.Len(t, states, 2)
	assert.Equal(t, VolumeState{Name: "testproject_immich_data", Exists: true, UsedBytes: 1234}, states[0])
	assert.Equal(t, VolumeState{Name: "testproject_postgres_data"}, states[1])
}

func TestVolumeStatesFailsOnList(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").Return("", errors.New("daemon down"))

	_, err := rs.volumeStates(ctx, []string{"testproject_immich_data"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to list docker volumes")
}

func TestVolumeStatesFailsOnBadDuOutput(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").Return("testproject_immich_data\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "run", "--rm", "-v", "testproject_immich_data:/v:ro", "alpine", "du", "-sb", "/v").Return("garbage", nil)

	_, err := rs.volumeStates(ctx, []string{"testproject_immich_data"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unexpected du output")
}

func TestListSuffixedVolumesOnlyMatchesSuffixedNames(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	out := "testproject_caddy_data_restored\n" +
		"testproject_postgres_data\n" +
		"testproject_restored_immich_data\n" + // legacy prefix-style name
		"otherproject_x_restored\n" +
		"testproject_db_dumps_restored\n"
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").Return(out, nil)

	names, err := rs.listSuffixedVolumes(ctx, testProjectSlug, VolumeSuffixRestored)
	require.NoError(t, err)
	assert.Equal(t, []string{"testproject_caddy_data_restored", "testproject_db_dumps_restored"}, names)
}

func TestDestroyRefusesPrimarySuffix(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)
	_ = mockCompose

	// Strict gomock: any compose/runner call here fails the test — the
	// refusal must happen before a single docker command.
	_, err := rs.Destroy(ctx, VolumeSuffixPrimary)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "never destroyed")

	_, err = rs.Destroy(ctx, VolumeSuffix("tmp"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid volume suffix")

	_, err = rs.PlanDestroy(ctx, VolumeSuffixPrimary)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "never destroyed")
}

func TestDestroyStopsStackAndRemovesOnlySuffixedVolumes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	// Down WITHOUT volumes: compose's down -v deletes every project-labelled
	// volume (primary ones included) — destroy must never ask for that.
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").Return(
		"testproject_caddy_data_restored\ntestproject_postgres_data\ntestproject_postgres_data_restored\ntestproject_caddy_data\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker",
		"volume", "rm",
		"testproject_caddy_data_restored",
		"testproject_postgres_data_restored").Return("", nil)

	removed, err := rs.Destroy(ctx, VolumeSuffixRestored)
	require.NoError(t, err)
	assert.Equal(t, []string{"testproject_caddy_data_restored", "testproject_postgres_data_restored"}, removed)
}

func TestDestroyWithNoVolumesRemovesNothing(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").Return("testproject_postgres_data\n", nil)
	// No volume rm expectation: strict gomock fails the test if destroy tries
	// to remove unsuffixed volumes.

	removed, err := rs.Destroy(ctx, VolumeSuffixRestored)
	require.NoError(t, err)
	assert.Empty(t, removed)
}

func TestDestroyFailsOnDown(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(errors.New("down failed"))

	_, err := rs.Destroy(ctx, VolumeSuffixRestored)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to stop the restore stack")
}

func TestPlanResolvesSnapshotAndMeasuresVolumes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile})
	snaps := `[{"id":"older123abc","time":"2024-01-10T03:00:00Z","hostname":"dev","tags":[],"paths":[]},` +
		`{"id":"newer456def","time":"2024-01-20T03:00:00Z","hostname":"dev","tags":[],"paths":[]}]`
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snaps, nil)

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").
		Return("testproject_postgres_data_restored\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "run", "--rm", "-v", "testproject_postgres_data_restored:/v:ro", "alpine", "du", "-sb", "/v").
		Return("99\t/v\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "info", "--format", "{{.Name}}").Return("test-daemon\n", nil)

	plan, err := rs.Plan(ctx, baseRestoreConfig())
	require.NoError(t, err)
	assert.Equal(t, env.EnvDev, plan.Source)
	assert.Equal(t, env.EnvDev, plan.Destination)
	assert.Equal(t, testProjectSlug, plan.Project)
	assert.Equal(t, "test-daemon", plan.DockerHost)
	assert.Equal(t, "newer456def", plan.Snapshot.ID)
	assert.Equal(t, VolumeSuffixRestored, plan.VolumeSuffix)
	require.Len(t, plan.DestinationVolumeNames, len(restoreVolumes))
	assert.Equal(t, testProjectSlug+"_immich_data_restored", plan.DestinationVolumeNames[0])
	require.Len(t, plan.Volumes, len(restoreVolumes))
	// Only postgres_data_restored existed; the rest are new.
	var existing []VolumeState
	for _, v := range plan.Volumes {
		if v.Exists {
			existing = append(existing, v)
		}
	}
	assert.Equal(t, []VolumeState{{Name: "testproject_postgres_data_restored", Exists: true, UsedBytes: 99}}, existing)
}

func TestPlanRejectsAmbiguousSnapshotPrefix(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile})
	snaps := `[{"id":"abcd1111","time":"2024-01-10T03:00:00Z","hostname":"dev","tags":[],"paths":[]},` +
		`{"id":"abcd2222","time":"2024-01-20T03:00:00Z","hostname":"dev","tags":[],"paths":[]}]`
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return(snaps, nil)

	cfg := baseRestoreConfig()
	cfg.SnapshotID = "abcd"
	_, err := rs.Plan(ctx, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ambiguous")
}

func TestPlanDestroyListsSuffixedVolumes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t)

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "info", "--format", "{{.Name}}").Return("test-daemon\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "volume", "ls", "-q").
		Return("testproject_caddy_data_restored\ntestproject_caddy_data\n", nil)
	mockRunner.EXPECT().RunWithOutput(ctx, "docker", "run", "--rm", "-v", "testproject_caddy_data_restored:/v:ro", "alpine", "du", "-sb", "/v").
		Return("55\t/v\n", nil)

	target, err := rs.PlanDestroy(ctx, VolumeSuffixRestored)
	require.NoError(t, err)
	assert.Equal(t, "test-daemon", target.DockerHost)
	assert.Equal(t, testProjectSlug, target.Project)
	assert.Equal(t, env.EnvDev, target.Stack)
	assert.Equal(t, VolumeSuffixRestored, target.Suffix)
	assert.Equal(t, []VolumeState{{Name: "testproject_caddy_data_restored", Exists: true, UsedBytes: 55}}, target.Volumes)
}

func TestRestoreServiceDefaults(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	mockCompose := NewMockComposeManager(ctrl)
	rs := NewRestoreService(mockRunner, env.NewLoader(mockRunner, root), mockCompose, file.NewFileManager(), root)

	// Defaults are about tuning and the documented TempRoot contract:
	// empty means "OS temp dir", resolved by MkdirTemp at call time.
	assert.Empty(t, rs.TempRoot, "default TempRoot is empty = OS temp dir")
	assert.Equal(t, 5*time.Second, rs.HealthyWait)
	assert.Equal(t, 30, rs.HealthyMaxRetries)
}

func TestParseSnapshotsJSON(t *testing.T) {
	output := `[{"id":"abc123","time":"2024-01-15T03:00:00Z","hostname":"homelab"},{"id":"def456","time":"2024-01-14T03:00:00Z","hostname":"homelab"}]`

	snaps, err := parseSnapshotsJSON(output)
	require.NoError(t, err)
	require.Len(t, snaps, 2)
	assert.Equal(t, "abc123", snaps[0].ID)
	assert.Equal(t, "2024-01-15T03:00:00Z", snaps[0].Time)
	assert.Equal(t, "homelab", snaps[0].Hostname)
	assert.Equal(t, "def456", snaps[1].ID)
}

func TestParseSnapshotsJSONEmpty(t *testing.T) {
	snaps, err := parseSnapshotsJSON("")
	require.NoError(t, err)
	assert.Nil(t, snaps)
}

func TestParseSnapshotsJSONWhitespace(t *testing.T) {
	output := `  [{"id":"abc123","time":"2024-01-15T03:00:00Z","hostname":"homelab"}]  `
	snaps, err := parseSnapshotsJSON(output)
	require.NoError(t, err)
	require.Len(t, snaps, 1)
	assert.Equal(t, "abc123", snaps[0].ID)
}

func TestParseSnapshotsJSONWithRealResticOutput(t *testing.T) {
	output := `[
		{
			"id": "abc123def456",
			"time": "2024-01-15T03:00:00Z",
			"hostname": "homelab",
			"tags": ["daily", "automated"],
			"paths": ["/data/immich", "/data/postgres"],
			"size": "1.2 GiB"
		}
	]`

	snaps, err := parseSnapshotsJSON(output)
	require.NoError(t, err)
	require.Len(t, snaps, 1)
	assert.Equal(t, "abc123def456", snaps[0].ID)
	assert.Equal(t, []string{"daily", "automated"}, snaps[0].Tags)
	assert.Equal(t, []string{"/data/immich", "/data/postgres"}, snaps[0].Paths)
	assert.Equal(t, "1.2 GiB", snaps[0].Size)
}

func TestParseSnapshotsJSONWithEmptyArrays(t *testing.T) {
	output := `[{"id":"abc123","time":"2024-01-15T03:00:00Z","hostname":"homelab","tags":[],"paths":[]}]`

	snaps, err := parseSnapshotsJSON(output)
	require.NoError(t, err)
	require.Len(t, snaps, 1)
	assert.Equal(t, []string{}, snaps[0].Tags)
	assert.Equal(t, []string{}, snaps[0].Paths)
}

func TestParseSnapshotsJSONInvalidJSON(t *testing.T) {
	_, err := parseSnapshotsJSON("not json")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse snapshots JSON")
}

func TestParseSnapshotsJSONMalformedSnapshot(t *testing.T) {
	output := `[{"id":123}]`

	_, err := parseSnapshotsJSON(output)
	require.Error(t, err)
}

func TestRestoreUsesSourceEnvFileForSnapshotLookup(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withEnvName("homelab"), withDomain("homelab.local"), withEnvironment("homelab"), withRepo("b2:test"), withSecrets(), withSopsKey())

	ctx := context.Background()
	rs, mockCompose := newTestRestoreService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
		"RESTIC_PASSWORD": "testpass"
	}`, nil)

	// Compose files come from the destination (dev); the env file comes from
	// the source (homelab), whose restic repo holds the snapshots.
	restoreFile := restoreFileFor(root)
	mockCompose.EXPECT().BuildComposeFilesWith("dev", restoreFile).Return([]string{restoreFile}).AnyTimes()

	var capturedArgs []string
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).DoAndReturn(func(_ context.Context, _ map[string]string, _ string, args ...string) (string, error) {
		capturedArgs = args
		return snapshotJSON("abc123def", "2024-01-15T03:00:00Z"), nil
	})
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "docker", gomock.Any()).Return("restore ok", nil)

	mockCompose.EXPECT().Down(ctx, "dev", gomock.Any(), false, restoreFile).Return(nil)
	mockCompose.EXPECT().UpServices(ctx, "dev", gomock.Any(), []string{"postgres", "valkey"}, restoreFile).Return(nil)
	mockCompose.EXPECT().Exec(ctx, "dev", "postgres", gomock.Any(), gomock.Any(), restoreFile).Return("", nil)
	mockCompose.EXPECT().Up(ctx, "dev", gomock.Any(), restoreFile).Return(nil)
	expectTempDirCleanup(mockRunner, ctx)

	cfg := baseRestoreConfig()
	cfg.From = env.EnvHomelab
	_, err := rs.Restore(ctx, cfg)
	require.NoError(t, err)

	assert.Contains(t, capturedArgs, filepath.Join(root, "deploy", "env", ".env.homelab"))
}

func TestLatestSnapshotUsesParsedTimestamps(t *testing.T) {
	// Lexicographic comparison picks the +02:00 entry (03:00 > 02:30 as
	// strings); parsed comparison correctly picks the 02:30 UTC snapshot.
	snaps := []Snapshot{
		{ID: "offset1111", Time: "2024-01-20T03:00:00+02:00"},
		{ID: "utc2222222", Time: "2024-01-20T02:30:00Z"},
	}

	latest, err := latestSnapshot(snaps)
	require.NoError(t, err)
	assert.Equal(t, "utc2222222", latest.ID)
}

func TestLatestSnapshotRejectsUnparseableTime(t *testing.T) {
	snaps := []Snapshot{
		{ID: "good1234", Time: "2024-01-20T02:30:00Z"},
		{ID: "bad56789", Time: "yesterday-ish"},
	}

	_, err := latestSnapshot(snaps)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unparseable time")
}

func TestCleanupTempDirEmptiesViaAlpineAndNeverTouchesHost(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	dir := t.TempDir()

	// All deletion happens inside alpine: root-owned files could never be
	// removed from the host, so the host must not even try. The dir is the
	// bind mount — the container cannot delete its own mount point — so an
	// empty shell is expected to remain.
	mockRunner.EXPECT().Run(ctx, "docker", "run", "--rm",
		"-v", dir+":/to-delete", "alpine", "sh", "-c", "find /to-delete -mindepth 1 -delete").Return(nil)

	removeAllCalled := false
	rs.Files = &file.MockFileManager{
		RemoveAllFunc: func(string) error {
			removeAllCalled = true
			return nil
		},
	}

	rs.cleanupTempDir(ctx, dir)

	assert.False(t, removeAllCalled)
	assert.DirExists(t, dir)
}

func TestCleanupTempDirSkipsDeletionWhenAlpineFails(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	rs, _ := newTestRestoreService(t, ctrl, mockRunner, root)
	var logs bytes.Buffer
	rs.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	dir := t.TempDir()

	removed := false
	rs.Files = &file.MockFileManager{
		RemoveAllFunc: func(string) error {
			removed = true
			return nil
		},
	}

	// If the emptier cannot run, the host must NOT try to delete a dir it
	// cannot empty — the leftovers could include root-owned private data.
	mockRunner.EXPECT().Run(ctx, "docker", gomock.Any()).Return(errors.New("no docker"))

	rs.cleanupTempDir(ctx, dir)

	assert.False(t, removed)
	assert.DirExists(t, dir)
	assert.Contains(t, logs.String(), "left behind")
	assert.Contains(t, logs.String(), dir)
}
