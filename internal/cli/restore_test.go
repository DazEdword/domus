package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/backup"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lineInput serves exactly one line per Read, mimicking a line-buffered TTY.
// ui.readConfirm builds a fresh bufio.Reader per prompt, so a plain
// strings.Reader would have all but the first gate's input swallowed.
type lineInput struct{ lines []string }

func (l *lineInput) Read(p []byte) (int, error) {
	for len(l.lines) > 0 && l.lines[0] == "" {
		l.lines = l.lines[1:]
	}
	if len(l.lines) == 0 {
		return 0, io.EOF
	}
	n := copy(p, l.lines[0])
	l.lines[0] = l.lines[0][n:]
	return n, nil
}

// stubRestoreService records the plan → confirm → execute choreography the
// CLI drives, standing in for the daemon-backed *backup.RestoreService.
type stubRestoreService struct {
	plan     *backup.RestorePlan
	planErr  error
	dest     *config.Deployment
	restored []backup.RestoreConfig

	target     *backup.DestroyTarget
	destroyErr error
	destroyed  []backup.VolumeSuffix
	removed    []string
}

func (s *stubRestoreService) Plan(context.Context, backup.RestoreConfig) (*backup.RestorePlan, error) {
	return s.plan, s.planErr
}

func (s *stubRestoreService) Restore(_ context.Context, cfg backup.RestoreConfig) (*config.Deployment, error) {
	s.restored = append(s.restored, cfg)
	return s.dest, nil
}

func (s *stubRestoreService) PlanDestroy(context.Context, backup.VolumeSuffix) (*backup.DestroyTarget, error) {
	return s.target, s.destroyErr
}

func (s *stubRestoreService) Destroy(_ context.Context, suffix backup.VolumeSuffix) ([]string, error) {
	s.destroyed = append(s.destroyed, suffix)
	return s.removed, nil
}

// stubCtor binds the stub to the constructor parameter the orchestrators
// take — production RunE passes newRestoreService, tests pass this.
func stubCtor(stub *stubRestoreService) func(project.Paths) (restoreService, error) {
	return func(project.Paths) (restoreService, error) { return stub, nil }
}

// testRoot builds a RootCommand for direct orchestrator calls: a fake
// project dir and a plain renderer over the given gate answers.
func testRoot(t *testing.T, input []string, out io.Writer) *RootCommand {
	t.Helper()

	in := &lineInput{lines: input}
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.cfg.Set("dir", fakeProject(t))
	root.render = ui.NewPlain(out, in)
	return root
}

func restorePlanFixture(suffix backup.VolumeSuffix, source, destination env.EnvName) *backup.RestorePlan {
	return &backup.RestorePlan{
		Source:       source,
		Destination:  destination,
		Snapshot:     backup.Snapshot{ID: "deadbeefcafe1234", Time: "2026-10-01T05:00:00Z", Size: "1.2 GiB"},
		VolumeSuffix: suffix,
		Project:      "akalule",
		DockerHost:   "ssh://testuser@2001:db8::1",
		Volumes: []backup.VolumeState{
			{Name: "akalule_postgres_data", Exists: true, UsedBytes: 2048},
			{Name: "akalule_immich_data", Exists: false},
		},
	}
}

func destroyTargetFixture(volumes int) *backup.DestroyTarget {
	target := &backup.DestroyTarget{
		Suffix:     backup.VolumeSuffixRestored,
		Project:    "akalule",
		Stack:      env.EnvDev,
		DockerHost: "unix:///var/run/docker.sock",
	}
	for i := range volumes {
		target.Volumes = append(target.Volumes, backup.VolumeState{
			Name: fmt.Sprintf("akalule_vol_%d_restored", i), Exists: true, UsedBytes: 1024,
		})
	}
	return target
}

func TestRestoreConfirmation(t *testing.T) {
	cases := []struct {
		name         string
		suffix       backup.VolumeSuffix
		source       env.EnvName
		destination  env.EnvName
		input        []string
		wantAborted  bool
		wantRestored int
	}{
		{"declining gate 1 aborts before any restore", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"n\n"}, true, 0},
		{"wrong typed source aborts", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y\n", "prod\n"}, true, 0},
		{"primary volumes require the overwrite gate", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y\n", "dev\n"}, true, 0},
		{"primary volumes restore after full confirmation workflow", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y\n", "dev\n", "overwrite dev\n"}, false, 1},
		{"suffixed restore skips the overwrite gate", backup.VolumeSuffixRestored, env.EnvHomelab, env.EnvDev, []string{"y\n", "homelab\n"}, false, 1},
		{"stale dev keyword does not unlock a prod overwrite", backup.VolumeSuffixPrimary, env.EnvProd, env.EnvProd, []string{"y\n", "prod\n", "overwrite dev\n"}, true, 0},
		{"prod restores its own backup after naming prod", backup.VolumeSuffixPrimary, env.EnvProd, env.EnvProd, []string{"y\n", "prod\n", "overwrite prod\n"}, false, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubRestoreService{
				plan: restorePlanFixture(tc.suffix, tc.source, tc.destination),
				dest: &config.Deployment{Name: tc.destination.String()},
			}
			var out bytes.Buffer
			root := testRoot(t, tc.input, &out)

			cfg := backup.RestoreConfig{
				Source:       env.SourceBackblaze,
				From:         tc.source,
				Destination:  tc.destination,
				VolumeSuffix: tc.suffix,
			}

			err := runRestore(context.Background(), root, cfg, stubCtor(stub))

			if tc.wantAborted {
				require.ErrorIs(t, err, errRestoreAborted)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, stub.restored, tc.wantRestored)
			if tc.wantRestored > 0 {
				// Pins the "restore exactly the confirmed snapshot" contract:
				// the plan's resolved ID, not the flag-time placeholder, is
				// what reaches Restore.
				assert.Equal(t, stub.plan.Snapshot.ID, stub.restored[0].SnapshotID)
				assert.Equal(t, tc.source, stub.restored[0].From)
				assert.Equal(t, tc.destination, stub.restored[0].Destination)
				assert.Equal(t, tc.suffix, stub.restored[0].VolumeSuffix)
			}
		})
	}
}

func TestRestorePlanErrorPropagates(t *testing.T) {
	stub := &stubRestoreService{planErr: errors.New("restic is offline")}
	var out bytes.Buffer
	root := testRoot(t, nil, &out)

	cfg, err := restoreConfig("homelab", nil)
	require.NoError(t, err)
	err = runRestore(context.Background(), root, cfg, stubCtor(stub))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "restic is offline")
	// The user gets immediate feedback before the slow repo fetch...
	assert.Contains(t, out.String(), "Starting backup restore process")
	// ...but no plan is ever rendered for a failed resolution.
	assert.NotContains(t, out.String(), "Restore plan:") // nothing rendered, nothing to confirm
	assert.Empty(t, stub.restored)
}

// TestRestoreConfigIsEnvScoped pins the -e contract: the resolved environment
// is both source and destination of a primary restore.
func TestRestoreConfigIsEnvScoped(t *testing.T) {
	cfg, err := restoreConfig("homelab", []string{"4f3a2b91"})
	require.NoError(t, err)
	assert.Equal(t, env.EnvHomelab, cfg.From)
	assert.Equal(t, env.EnvHomelab, cfg.Destination)
	assert.Equal(t, backup.VolumeSuffixPrimary, cfg.VolumeSuffix)
	assert.Equal(t, "4f3a2b91", cfg.SnapshotID)
}

func TestRestoreDestroyConfirmation(t *testing.T) {
	cases := []struct {
		name        string
		volumes     int
		input       []string
		wantAborted bool
		wantDestroy bool
	}{
		{"no matching volumes ends without prompting", 0, nil, false, false},
		{"declining gate 1 aborts", 2, []string{"n\n"}, true, false},
		{"wrong typed keyword aborts", 2, []string{"y\n", "remove\n"}, true, false},
		{"full confirmation destroys only the suffixed volumes", 2, []string{"y\n", "destroy\n"}, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubRestoreService{
				target:  destroyTargetFixture(tc.volumes),
				removed: []string{"akalule_vol_0_restored", "akalule_vol_1_restored"},
			}
			var out bytes.Buffer
			root := testRoot(t, tc.input, &out)

			err := runRestoreDestroy(context.Background(), root, backup.VolumeSuffixRestored, stubCtor(stub))

			if tc.wantAborted {
				require.ErrorIs(t, err, errRestoreAborted)
			} else {
				require.NoError(t, err)
			}

			if tc.wantDestroy {
				assert.Equal(t, []backup.VolumeSuffix{backup.VolumeSuffixRestored}, stub.destroyed)
				assert.Contains(t, out.String(), "Destroyed 2 restore volume(s)")
			} else {
				assert.Empty(t, stub.destroyed)
			}
			if tc.volumes == 0 {
				assert.Contains(t, out.String(), "nothing to destroy")
			}
		})
	}
}
