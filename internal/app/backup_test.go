package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRestoreService records the plan→confirm→execute choreography.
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

// stubCtor injects the stub through the flows' constructor parameter.
func stubCtor(stub *stubRestoreService) func(project.Paths) (RestoreService, error) {
	return func(project.Paths) (RestoreService, error) { return stub, nil }
}

func restorePlanFixture(suffix backup.VolumeSuffix, source, destination env.EnvName) *backup.RestorePlan {
	return &backup.RestorePlan{
		Source:       source,
		Destination:  destination,
		Snapshot:     backup.Snapshot{ID: "deadbeefcafe1234", Time: "2026-10-01T05:00:00Z", Size: "1.2 GiB"},
		VolumeSuffix: suffix,
		Project:      "domus",
		DockerHost:   "ssh://testuser@2001:db8::1",
		Volumes: []backup.VolumeState{
			{Name: "domus_postgres_data", Exists: true, UsedBytes: 2048},
			{Name: "domus_immich_data", Exists: false},
		},
	}
}

func destroyTargetFixture(volumes int) *backup.DestroyTarget {
	target := &backup.DestroyTarget{
		Suffix:     backup.VolumeSuffixRestored,
		Project:    "domus",
		Stack:      env.EnvDev,
		DockerHost: "unix:///var/run/docker.sock",
	}
	for i := range volumes {
		target.Volumes = append(target.Volumes, backup.VolumeState{
			Name: fmt.Sprintf("domus_vol_%d_restored", i), Exists: true, UsedBytes: 1024,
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
		replies      []string
		wantAborted  bool
		wantRestored int
	}{
		{"declining gate 1 aborts before any restore", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"n"}, true, 0},
		{"wrong typed source aborts", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y", "prod"}, true, 0},
		{"primary volumes require the overwrite gate", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y", "dev"}, true, 0},
		{"primary volumes restore after full confirmation workflow", backup.VolumeSuffixPrimary, env.EnvDev, env.EnvDev, []string{"y", "dev", "overwrite dev"}, false, 1},
		{"suffixed restore skips the overwrite gate", backup.VolumeSuffixRestored, env.EnvHomelab, env.EnvDev, []string{"y", "homelab"}, false, 1},
		{"stale dev keyword does not unlock a prod overwrite", backup.VolumeSuffixPrimary, env.EnvProd, env.EnvProd, []string{"y", "prod", "overwrite dev"}, true, 0},
		{"prod restores its own backup after naming prod", backup.VolumeSuffixPrimary, env.EnvProd, env.EnvProd, []string{"y", "prod", "overwrite prod"}, false, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubRestoreService{
				plan: restorePlanFixture(tc.suffix, tc.source, tc.destination),
				dest: &config.Deployment{Name: tc.destination.String()},
			}
			ui := &recordingUI{replies: tc.replies}
			sess := &Session{EnvName: tc.source.String(), UI: ui}

			cfg := backup.RestoreConfig{
				Source:       env.SourceBackblaze,
				From:         tc.source,
				Destination:  tc.destination,
				VolumeSuffix: tc.suffix,
			}

			err := RunRestore(context.Background(), sess, cfg, stubCtor(stub))

			if tc.wantAborted {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, stub.restored, tc.wantRestored)
			if tc.wantRestored > 0 {
				// Contract: Restore sees the plan's resolved ID, not the
				// flag-time placeholder.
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
	sess := &Session{UI: &recordingUI{}}

	cfg, err := RestoreConfig("homelab", nil)
	require.NoError(t, err)
	err = RunRestore(context.Background(), sess, cfg, stubCtor(stub))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "restic is offline")
	ui := sess.UI.(*recordingUI)
	// feedback before the slow fetch...
	assert.Contains(t, ui.output(), "Starting backup restore process")
	// but no plan renders for a failed resolution.
	assert.NotContains(t, ui.output(), "Restore plan:") // nothing rendered, nothing to confirm
	assert.Empty(t, stub.restored)
}

// TestRestoreConfigIsEnvScoped pins the -e contract: env names both sides.
func TestRestoreConfigIsEnvScoped(t *testing.T) {
	cfg, err := RestoreConfig("homelab", []string{"4f3a2b91"})
	require.NoError(t, err)
	assert.Equal(t, env.EnvHomelab, cfg.From)
	assert.Equal(t, env.EnvHomelab, cfg.Destination)
	assert.Equal(t, backup.VolumeSuffixPrimary, cfg.VolumeSuffix)
	assert.Equal(t, "4f3a2b91", cfg.SnapshotID)
}

func TestRestoreVerifyConfigTargetsDevRestored(t *testing.T) {
	cfg, err := VerifyConfig("homelab", []string{"4f3a2b91"})
	require.NoError(t, err)
	assert.Equal(t, backup.VolumeSuffixRestored, cfg.VolumeSuffix)
	assert.Equal(t, env.EnvDev, cfg.Destination)
	assert.Equal(t, "4f3a2b91", cfg.SnapshotID)
}

func TestRestoreDestroyConfirmation(t *testing.T) {
	cases := []struct {
		name        string
		volumes     int
		replies     []string
		wantAborted bool
		wantDestroy bool
	}{
		{"no matching volumes ends without prompting", 0, nil, false, false},
		{"declining gate 1 aborts", 2, []string{"n"}, true, false},
		{"wrong typed keyword aborts", 2, []string{"y", "remove"}, true, false},
		{"full confirmation destroys only the suffixed volumes", 2, []string{"y", "destroy"}, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubRestoreService{
				target:  destroyTargetFixture(tc.volumes),
				removed: []string{"domus_vol_0_restored", "domus_vol_1_restored"},
			}
			ui := &recordingUI{replies: tc.replies}
			sess := &Session{UI: ui}

			err := RunRestoreDestroy(context.Background(), sess, stubCtor(stub))

			if tc.wantAborted {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			if tc.wantDestroy {
				assert.Equal(t, []backup.VolumeSuffix{backup.VolumeSuffixRestored}, stub.destroyed)
				assert.Contains(t, ui.output(), "Destroyed 2 restore volume(s)")
			} else {
				assert.Empty(t, stub.destroyed)
			}
			if tc.volumes == 0 {
				assert.Contains(t, ui.output(), "nothing to destroy")
			}
		})
	}
}
