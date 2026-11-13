package backup

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestBackupServiceRunInvalidEnv(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.Run(ctx, env.EnvName("invalid"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment")
	assert.Empty(t, output)
}

func TestBackupServiceRunEnvLoadFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.Run(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load environment config")
	assert.Empty(t, output)
}

func TestBackupServiceRunMissingRepository(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t)

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.Run(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_REPOSITORY not set")
	assert.Empty(t, output)
}

func TestBackupServiceRunMissingPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{}`, nil)

	output, err := bs.Run(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_PASSWORD not set")
	assert.Empty(t, output)
}

func TestBackupServiceRunDevSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, mockCompose := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockCompose.EXPECT().Exec(ctx, "dev", "restic-scheduler", []string{"/usr/local/bin/run-backup.sh"}, gomock.Any()).Return("backup completed", nil)

	// The service RETURNS the output for the CLI to render — it never
	// prints it itself.
	output, err := bs.Run(ctx, env.EnvDev)
	require.NoError(t, err)
	assert.Equal(t, "backup completed", output)
}

func TestBackupServiceRunExecutorFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, mockCompose := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockCompose.EXPECT().Exec(ctx, "dev", "restic-scheduler", []string{"/usr/local/bin/run-backup.sh"}, gomock.Any()).Return("", fmt.Errorf("backup command failed"))

	output, err := bs.Run(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backup failed")
	assert.Empty(t, output)
}

func TestBackupServiceListInvalidEnv(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.List(ctx, env.EnvName("invalid"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment")
	assert.Empty(t, output)
}

func TestBackupServiceListMissingRepository(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t)

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.List(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_REPOSITORY not set")
	assert.Empty(t, output)
}

func TestBackupServiceListMissingPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{}`, nil)

	output, err := bs.List(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_PASSWORD not set")
	assert.Empty(t, output)
}

func TestBackupServiceListSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "snapshots").Return("snapshot list output", nil)

	output, err := bs.List(ctx, env.EnvDev)
	require.NoError(t, err)
	assert.Equal(t, "snapshot list output", output)
}

func TestBackupServiceListFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	expectedErr := errors.New("restic failed")
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "snapshots").Return("", expectedErr)

	output, err := bs.List(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Empty(t, output)
}

func TestBackupServiceVerifyInvalidEnv(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := t.TempDir()

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.Verify(ctx, env.EnvName("invalid"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment")
	assert.Empty(t, output)
}

func TestBackupServiceVerifyMissingRepository(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t)

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_REPOSITORY not set")
	assert.Empty(t, output)
}

func TestBackupServiceVerifyMissingPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{}`, nil)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESTIC_PASSWORD not set")
	assert.Empty(t, output)
}

func TestBackupServiceVerifySuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockRunner.EXPECT().RunWithEnv(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "check").Return(nil)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "snapshots").Return("snapshot data", nil)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.NoError(t, err)
	assert.Equal(t, "snapshot data", output)
}

func TestBackupServiceVerifyCheckFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	expectedErr := errors.New("repository corrupted")
	mockRunner.EXPECT().RunWithEnv(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "check").Return(expectedErr)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "repository check failed")
	assert.Empty(t, output)
}

func TestBackupServiceVerifySnapshotsFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockRunner.EXPECT().RunWithEnv(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "check").Return(nil)

	expectedErr := errors.New("failed to list")
	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "snapshots").Return("", expectedErr)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to list snapshots")
	assert.Empty(t, output)
}

func TestBackupServiceVerifyEmptySnapshots(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRunner := command.NewMockRunner(ctrl)
	root := setupFixture(t, withRepo("b2:test-bucket"), withSecrets(), withSopsKey())

	ctx := context.Background()
	bs, _ := newTestBackupService(t, ctrl, mockRunner, root)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "sops", "-d", "--output-type", "json", gomock.Any()).Return(`{
  "RESTIC_PASSWORD": "testpass"
}`, nil)

	mockRunner.EXPECT().RunWithEnv(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "check").Return(nil)

	mockRunner.EXPECT().RunWithEnvAndOutput(ctx, gomock.Any(), "restic", "-r", "b2:test-bucket", "snapshots").Return("", nil)

	output, err := bs.Verify(ctx, env.EnvDev)
	require.NoError(t, err)
	assert.Empty(t, output)
}
