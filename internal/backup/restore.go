package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
)

type Snapshot struct {
	ID       string   `json:"id"`
	Time     string   `json:"time"`
	Hostname string   `json:"hostname"`
	Tags     []string `json:"tags"`
	Paths    []string `json:"paths"`
	Size     string   `json:"size"`
}

func (s Snapshot) ShortID() string {
	if len(s.ID) > 8 {
		return s.ID[:8]
	}
	return s.ID
}

// Timestamp parses the snapshot time.
func (s Snapshot) Timestamp() (time.Time, error) {
	return time.Parse(time.RFC3339Nano, s.Time)
}

type RestoreConfig struct {
	Source       env.RestoreSource
	From         env.EnvName
	Destination  env.EnvName
	SnapshotID   string
	VolumeSuffix VolumeSuffix
}

func (cfg RestoreConfig) Validate() error {
	if err := cfg.Source.Validate(); err != nil {
		return err
	}

	if err := cfg.From.Validate(); err != nil {
		return err
	}

	if err := cfg.VolumeSuffix.Validate(); err != nil {
		return err
	}

	if err := cfg.Destination.Validate(); err != nil {
		return err
	}

	if cfg.Destination != env.EnvDev && !cfg.VolumeSuffix.IsPrimary() {
		return fmt.Errorf("restore destination %q does not support volume %q suffixes: it is valid only for %s", cfg.Destination, cfg.VolumeSuffix, env.EnvDev)
	}

	if cfg.VolumeSuffix.IsPrimary() && cfg.From != cfg.Destination {
		return fmt.Errorf("primary restores are restricted to each environment: %s's backup restores only into %s's primary volumes, not %s's; use 'restore verify --from %s' to exercise it in dev's disposable _restored volumes", cfg.From, cfg.From, cfg.Destination, cfg.From)
	}

	return nil
}

type restoreVolume struct {
	src     string
	base    string
	service string
}

// restoreVolumes maps snapshot paths to destination volumes; "" is always restored.
var restoreVolumes = []restoreVolume{
	{"data/immich", "immich_data", config.ServicePhotos},
	{"data/seafile", "seafile_data", config.ServiceDrive},
	{"data/seafile_db", "seafile_db_data", config.ServiceDrive},
	{"data/radicale", "radicale_data", config.ServiceCalendar},
	{"data/affine", "affine_storage", config.ServiceWiki},
	{"data/affine_config", "affine_config", config.ServiceWiki},
	{"data/postgres", "postgres_data", ""},
	{"data/firefly_upload", "firefly_upload", config.ServiceAccounting},
	{"data/kitchenowl", "kitchenowl_data", config.ServiceShopping},
	{"data/vaultwarden", "vaultwarden_data", config.ServicePasswords},
	{"data/db_dumps", "db_dumps", ""},
}

func restoreVolumesFor(cfg *config.Deployment) []restoreVolume {
	out := make([]restoreVolume, 0, len(restoreVolumes))
	for _, vol := range restoreVolumes {
		if vol.service != "" && cfg != nil && !cfg.Enabled(vol.service) {
			continue
		}
		out = append(out, vol)
	}
	return out
}

// VolumeState reports what a restore or destroy would hit.
type VolumeState struct {
	Name      string
	Exists    bool
	UsedBytes int64
}

// RestorePlan previews a restore before it touches the daemon.
type RestorePlan struct {
	Source                 env.EnvName
	Destination            env.EnvName
	Snapshot               Snapshot
	VolumeSuffix           VolumeSuffix
	Project                string
	DockerHost             string
	DestinationVolumeNames []string
	Volumes                []VolumeState
}

// DestroyTarget describes what Destroy will remove.
type DestroyTarget struct {
	Suffix     VolumeSuffix
	Project    string
	Stack      env.EnvName
	DockerHost string
	Volumes    []VolumeState
}

type projectContext struct {
	VolumePrefix string
	Deployment   *config.Deployment
}

type RestoreService struct {
	Runner            command.Runner
	Compose           ComposeManager
	Env               EnvLoader
	Files             file.FileManager
	Logger            *slog.Logger
	Config            *config.Manager
	Paths             project.Paths
	TempRoot          string
	HealthyWait       time.Duration
	HealthyMaxRetries int
}

func NewRestoreService(runner command.Runner, envLoader EnvLoader, compose ComposeManager, files file.FileManager, root string) *RestoreService {
	return &RestoreService{
		Runner:            runner,
		Compose:           compose,
		Env:               envLoader,
		Files:             files,
		Logger:            slog.Default(),
		Config:            &config.Manager{},
		Paths:             project.At(root),
		HealthyWait:       5 * time.Second,
		HealthyMaxRetries: 30,
	}
}

type prepared struct {
	pc       *projectContext
	envVars  map[string]string
	files    []string
	snapshot Snapshot
}

func (s *RestoreService) prepare(ctx context.Context, cfg RestoreConfig) (*prepared, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	pc, err := s.loadProjectContext(cfg.Destination)
	if err != nil {
		return nil, err
	}

	envVars, err := s.loadSourceConfig(ctx, cfg.From)
	if err != nil {
		return nil, err
	}

	files := s.restoreFiles(cfg.VolumeSuffix)

	snapshot, err := s.resolveSnapshot(ctx, cfg, envVars, files)
	if err != nil {
		return nil, err
	}

	return &prepared{pc: pc, envVars: envVars, files: files, snapshot: snapshot}, nil
}

// Plan resolves the snapshot and probes destination volumes without writing.
func (s *RestoreService) Plan(ctx context.Context, cfg RestoreConfig) (*RestorePlan, error) {
	prep, err := s.prepare(ctx, cfg)
	if err != nil {
		return nil, err
	}

	names := s.destinationVolumeNames(prep.pc.VolumePrefix, cfg.VolumeSuffix, prep.pc.Deployment)
	states, err := s.volumeStates(ctx, names)
	if err != nil {
		return nil, err
	}

	host, err := s.dockerHostName(ctx)
	if err != nil {
		return nil, err
	}

	return &RestorePlan{
		Source:                 cfg.From,
		Destination:            cfg.Destination,
		Snapshot:               prep.snapshot,
		VolumeSuffix:           cfg.VolumeSuffix,
		Project:                prep.pc.VolumePrefix,
		DockerHost:             host,
		DestinationVolumeNames: names,
		Volumes:                states,
	}, nil
}

// Restore stops the destination stack, restores its volumes, and starts it again.
func (s *RestoreService) Restore(ctx context.Context, cfg RestoreConfig) (*config.Deployment, error) {
	prep, err := s.prepare(ctx, cfg)
	if err != nil {
		return nil, err
	}

	s.Logger.Info("Restoring snapshot from Backblaze",
		"snapshot", prep.snapshot.ShortID(),
		"source", cfg.From,
		"destination", cfg.Destination,
		"volume_suffix", cfg.VolumeSuffix)

	tmpDir, err := s.Files.MkdirTemp(s.TempRoot, "domus-restore-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp restore dir: %w", err)
	}

	defer s.cleanupTempDir(ctx, tmpDir)

	if err := s.stopStack(ctx, cfg.Destination, prep.envVars, prep.files); err != nil {
		return nil, err
	}

	if err := s.restoreFromRepo(ctx, cfg, prep.snapshot.ID, tmpDir, prep.envVars, prep.files); err != nil {
		return nil, err
	}

	if err := s.copyToVolumes(ctx, prep.pc.VolumePrefix, cfg.VolumeSuffix, tmpDir, prep.pc.Deployment); err != nil {
		return nil, err
	}

	s.Logger.Info("Starting services")
	if err := s.startServices(ctx, cfg.Destination, prep.envVars, prep.files, prep.pc.Deployment); err != nil {
		return nil, fmt.Errorf("failed to start services: %w", err)
	}

	s.Logger.Info("Restore complete")

	return prep.pc.Deployment, nil
}

// Destroy removes only volumes carrying the given non-primary suffix.
func (s *RestoreService) Destroy(ctx context.Context, suffix VolumeSuffix) ([]string, error) {
	if err := suffix.Validate(); err != nil {
		return nil, err
	}
	if suffix.IsPrimary() {
		return nil, fmt.Errorf("refusing to destroy: the primary (unsuffixed) volumes are never destroyed")
	}

	pc, err := s.loadProjectContext(env.EnvDev)
	if err != nil {
		return nil, err
	}

	envConfig, err := s.Env.Load(ctx, env.EnvDev)
	if err != nil {
		return nil, fmt.Errorf("failed to load environment config: %w", err)
	}

	files := s.restoreFiles(suffix)

	s.Logger.Info("Stopping the restore stack")
	if err := s.Compose.Down(ctx, string(env.EnvDev), envConfig.ToEnvVars(), false, files...); err != nil {
		return nil, fmt.Errorf("failed to stop the restore stack: %w", err)
	}

	names, err := s.listSuffixedVolumes(ctx, pc.VolumePrefix, suffix)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		s.Logger.Info("No suffixed volumes found, nothing to destroy", "suffix", suffix)
		return nil, nil
	}

	s.Logger.Info("Destroying volumes", "count", len(names), "suffix", suffix)
	if _, err := s.Runner.RunWithOutput(ctx, "docker", append([]string{"volume", "rm"}, names...)...); err != nil {
		return nil, fmt.Errorf("failed to destroy volumes: %w", err)
	}
	return names, nil
}

// PlanDestroy previews which suffixed volumes Destroy would remove.
func (s *RestoreService) PlanDestroy(ctx context.Context, suffix VolumeSuffix) (*DestroyTarget, error) {
	if err := suffix.Validate(); err != nil {
		return nil, err
	}
	if suffix.IsPrimary() {
		return nil, fmt.Errorf("refusing to plan a destroy: the primary (unsuffixed) volumes are never destroyed")
	}

	pc, err := s.loadProjectContext(env.EnvDev)
	if err != nil {
		return nil, err
	}

	host, err := s.dockerHostName(ctx)
	if err != nil {
		return nil, err
	}

	existing, err := s.existingVolumeNames(ctx)
	if err != nil {
		return nil, err
	}
	names := suffixedNames(existing, pc.VolumePrefix, suffix)
	states, err := s.statesFor(ctx, existing, names)
	if err != nil {
		return nil, err
	}
	return &DestroyTarget{
		Suffix:     suffix,
		Project:    pc.VolumePrefix,
		Stack:      env.EnvDev,
		DockerHost: host,
		Volumes:    states,
	}, nil
}

func (s *RestoreService) loadProjectContext(destination env.EnvName) (*projectContext, error) {
	proj, err := s.Config.Load(s.Paths.ProjectFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load destination deployment: %w", err)
	}
	deployment, ok := proj.Environments[string(destination)]
	if !ok {
		return nil, fmt.Errorf("invalid destination environment: %s", destination)
	}
	prefix := proj.Shared.Branding.ProjectSlug
	if prefix == "" {
		return nil, fmt.Errorf("shared.branding.project_slug is not set in project.yaml")
	}
	return &projectContext{VolumePrefix: prefix, Deployment: &deployment}, nil
}

// loadSourceConfig uses source env vars: restored data embeds source credentials.
func (s *RestoreService) loadSourceConfig(ctx context.Context, source env.EnvName) (map[string]string, error) {
	envConfig, err := s.Env.Load(ctx, source)
	if err != nil {
		return nil, fmt.Errorf("failed to load environment config: %w", err)
	}
	if err := envConfig.Restic.Validate(); err != nil {
		return nil, fmt.Errorf("%w for %s", err, source)
	}
	return envConfig.ToEnvVars(), nil
}

func (s *RestoreService) restoreFiles(suffix VolumeSuffix) []string {
	if suffix.IsPrimary() {
		return nil
	}
	return []string{s.Paths.ComposeRestore()}
}

func (s *RestoreService) destinationVolumeNames(prefix string, suffix VolumeSuffix, cfg *config.Deployment) []string {
	vols := restoreVolumesFor(cfg)
	names := make([]string, 0, len(vols))
	for _, vol := range vols {
		names = append(names, volumeName(prefix, vol.base, suffix))
	}
	return names
}

func valkeyActive(cfg *config.Deployment) bool {
	if cfg == nil {
		return true
	}

	return cfg.Enabled(config.ServicePhotos) || cfg.Enabled(config.ServiceDrive) ||
		cfg.Enabled(config.ServiceWiki) || cfg.Enabled(config.ServiceAccounting)
}

func volumeName(prefix, base string, suffix VolumeSuffix) string {
	return fmt.Sprintf("%s_%s", prefix, suffix.apply(base))
}

func (s *RestoreService) stopStack(ctx context.Context, destination env.EnvName, envVars map[string]string, files []string) error {
	s.Logger.Info("Stopping destination stack", "destination", destination)
	if err := s.Compose.Down(ctx, string(destination), envVars, false, files...); err != nil {
		return fmt.Errorf("failed to stop the destination stack: %w", err)
	}
	return nil
}

func (s *RestoreService) startServices(ctx context.Context, destination env.EnvName, envVars map[string]string, files []string, cfg *config.Deployment) error {
	infra := []string{"postgres"}
	if valkeyActive(cfg) {
		infra = append(infra, "valkey")
	}
	s.Logger.Info("Starting infrastructure", "services", infra)
	if err := s.Compose.UpServices(ctx, string(destination), envVars, infra, files...); err != nil {
		return fmt.Errorf("failed to start infrastructure: %w", err)
	}

	s.Logger.Info("Waiting for postgres to accept connections")
	if err := s.waitForPostgresReady(ctx, destination, envVars, files); err != nil {
		return fmt.Errorf("postgres failed to become healthy: %w", err)
	}

	s.Logger.Info("Starting remaining services")
	return s.Compose.Up(ctx, string(destination), envVars, files...)
}

func (s *RestoreService) waitForPostgresReady(ctx context.Context, destination env.EnvName, envVars map[string]string, files []string) error {
	for i := 0; i < s.HealthyMaxRetries; i++ {
		_, err := s.Compose.Exec(ctx, string(destination), "postgres", []string{"pg_isready"}, envVars, files...)
		if err == nil {
			return nil
		}
		s.Logger.Info("Waiting for postgres to accept connections", "attempt", i+1, "max", s.HealthyMaxRetries)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.HealthyWait):
		}
	}
	return fmt.Errorf("postgres did not become ready in time")
}

func (s *RestoreService) restoreFromRepo(ctx context.Context, cfg RestoreConfig, snapshotID string, tmpDir string, envVars map[string]string, files []string) error {
	s.Logger.Info("Restoring from Backblaze B2")
	if err := s.resticRestore(ctx, cfg, snapshotID, tmpDir, envVars, files); err != nil {
		return fmt.Errorf("restic restore failed: %w", err)
	}

	s.Logger.Info("Listing restored contents")
	if entries, err := s.Files.ReadDir(filepath.Join(tmpDir, "data")); err == nil {
		for _, e := range entries {
			s.Logger.Info("Restored data directory", "path", "data/"+e.Name())
		}
	}
	return nil
}

// copyToVolumes wipes each target before copying; /src is mounted rw so
// root-owned restored files can be deleted.
func (s *RestoreService) copyToVolumes(ctx context.Context, prefix string, suffix VolumeSuffix, tmpDir string, cfg *config.Deployment) error {
	for _, vol := range restoreVolumesFor(cfg) {
		srcPath := filepath.Join(tmpDir, vol.src)

		if _, err := s.Files.Stat(srcPath); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				s.Logger.Info("Skipping volume, not found", "volume", vol.src)
				continue
			}
			return fmt.Errorf("failed to stat restore source %s: %w", srcPath, err)
		}

		dstVol := volumeName(prefix, vol.base, suffix)
		s.Logger.Info("Copying volume data", "src", vol.src, "dst", dstVol)
		args := []string{"run", "--rm",
			"-v", fmt.Sprintf("%s:/src", srcPath),
			"-v", fmt.Sprintf("%s:/dst", dstVol),
			"alpine", "sh", "-c", "find /dst -mindepth 1 -delete && cp -a /src/. /dst/ && find /src -mindepth 1 -delete"}

		if _, err := s.Runner.RunWithOutput(ctx, "docker", args...); err != nil {
			return fmt.Errorf("failed to copy %s to volume: %w", vol.src, err)
		}
	}

	return nil
}

// cleanupTempDir deletes restored files inside alpine; the host cannot
// remove root-owned files.
func (s *RestoreService) cleanupTempDir(ctx context.Context, dir string) {
	if dir == "" {
		return
	}

	if err := s.Runner.Run(ctx, "docker", "run", "--rm",
		"-v", dir+":/to-delete", "alpine", "sh", "-c", "find /to-delete -mindepth 1 -delete"); err != nil {
		s.Logger.Error("Restore temp dir left behind — remove it manually", "path", dir, "error", err)
		return
	}
}

func (s *RestoreService) volumeStates(ctx context.Context, names []string) ([]VolumeState, error) {
	existing, err := s.existingVolumeNames(ctx)
	if err != nil {
		return nil, err
	}
	return s.statesFor(ctx, existing, names)
}

func (s *RestoreService) statesFor(ctx context.Context, existing map[string]struct{}, names []string) ([]VolumeState, error) {
	states := make([]VolumeState, 0, len(names))
	var err error
	for _, name := range names {
		state := VolumeState{Name: name}
		if _, ok := existing[name]; ok {
			state.Exists = true
			state.UsedBytes, err = s.volumeUsedBytes(ctx, name)
			if err != nil {
				return nil, err
			}
		}
		states = append(states, state)
	}
	return states, nil
}

func (s *RestoreService) existingVolumeNames(ctx context.Context) (map[string]struct{}, error) {
	out, err := s.Runner.RunWithOutput(ctx, "docker", "volume", "ls", "-q")
	if err != nil {
		return nil, fmt.Errorf("failed to list docker volumes: %w", err)
	}
	existing := make(map[string]struct{})
	for _, line := range strings.Fields(out) {
		existing[line] = struct{}{}
	}
	return existing, nil
}

func (s *RestoreService) dockerHostName(ctx context.Context) (string, error) {
	out, err := s.Runner.RunWithOutput(ctx, "docker", "info", "--format", "{{.Name}}")
	if err != nil {
		return "", fmt.Errorf("failed to identify the docker daemon: %w", err)
	}
	name := strings.TrimSpace(out)
	if name == "" {
		return "", fmt.Errorf("failed to identify the docker daemon: empty name from docker info")
	}
	return name, nil
}

func (s *RestoreService) volumeUsedBytes(ctx context.Context, name string) (int64, error) {
	out, err := s.Runner.RunWithOutput(ctx, "docker", "run", "--rm", "-v", name+":/v:ro", "alpine", "du", "-sb", "/v")
	if err != nil {
		return 0, fmt.Errorf("failed to measure volume %s: %w", name, err)
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return 0, fmt.Errorf("unexpected du output for volume %s: %q", name, out)
	}
	size, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unexpected du output for volume %s: %q", name, out)
	}
	return size, nil
}

func (s *RestoreService) listSuffixedVolumes(ctx context.Context, prefix string, suffix VolumeSuffix) ([]string, error) {
	existing, err := s.existingVolumeNames(ctx)
	if err != nil {
		return nil, err
	}
	return suffixedNames(existing, prefix, suffix), nil
}

func suffixedNames(existing map[string]struct{}, prefix string, suffix VolumeSuffix) []string {
	wantSuffix := "_" + string(suffix)
	wantPrefix := prefix + "_"
	var names []string
	for name := range existing {
		if strings.HasPrefix(name, wantPrefix) && strings.HasSuffix(name, wantSuffix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (s *RestoreService) envFile(name env.EnvName) string {
	return s.Paths.EnvFile(string(name))
}

// resticRunArgs runs restic through destination compose files with the source env file.
func (s *RestoreService) resticRunArgs(destination, source env.EnvName, runOptions, resticArgs []string, files []string) []string {
	args := []string{"compose"}
	for _, f := range s.Compose.BuildComposeFilesWith(string(destination), files...) {
		args = append(args, "-f", f)
	}
	args = append(args, "--env-file", s.envFile(source), "run", "--rm", "--entrypoint", "restic")
	args = append(args, runOptions...)
	args = append(args, "restic-scheduler")
	return append(args, resticArgs...)
}

func (s *RestoreService) resticRestore(ctx context.Context, cfg RestoreConfig, snapshotID string, target string, envVars map[string]string, files []string) error {
	args := s.resticRunArgs(cfg.Destination, cfg.From,
		[]string{"-v", fmt.Sprintf("%s:/restore", target)},
		[]string{"restore", snapshotID, "--target", "/restore"},
		files)
	_, err := s.Runner.RunWithEnvAndOutput(ctx, envVars, "docker", args...)
	if err != nil {
		return fmt.Errorf("restic restore failed: %w", err)
	}
	return nil
}

func (s *RestoreService) getSnapshots(ctx context.Context, cfg RestoreConfig, envVars map[string]string, files []string) ([]Snapshot, error) {
	args := s.resticRunArgs(cfg.Destination, cfg.From, nil, []string{"snapshots", "--json"}, files)
	output, err := s.Runner.RunWithEnvAndOutput(ctx, envVars, "docker", args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get snapshots: %w", err)
	}
	return parseSnapshotsJSON(output)
}

// resolveSnapshot picks an exact/prefix snapshot ID or the newest snapshot.
func (s *RestoreService) resolveSnapshot(ctx context.Context, cfg RestoreConfig, envVars map[string]string, files []string) (Snapshot, error) {
	snaps, err := s.getSnapshots(ctx, cfg, envVars, files)
	if err != nil {
		return Snapshot{}, err
	}
	if len(snaps) == 0 {
		return Snapshot{}, fmt.Errorf("no snapshots found")
	}

	if cfg.SnapshotID != "" {
		var matches []Snapshot
		for _, snap := range snaps {
			if snap.ID == cfg.SnapshotID || strings.HasPrefix(snap.ID, cfg.SnapshotID) {
				matches = append(matches, snap)
			}
		}
		switch len(matches) {
		case 0:
			return Snapshot{}, fmt.Errorf("snapshot %s not found for %s", cfg.SnapshotID, cfg.From)
		case 1:
			return matches[0], nil
		default:
			return Snapshot{}, fmt.Errorf("snapshot id %s is ambiguous (%d matches), use a longer prefix", cfg.SnapshotID, len(matches))
		}
	}

	latest, err := latestSnapshot(snaps)
	if err != nil {
		return Snapshot{}, err
	}
	s.Logger.Info("Found snapshots, using latest", "count", len(snaps), "snapshot", latest.ShortID(), "time", latest.Time)
	return latest, nil
}

// latestSnapshot compares parsed timestamps so mixed UTC offsets order correctly.
func latestSnapshot(snaps []Snapshot) (Snapshot, error) {
	latest := snaps[0]
	latestTime, err := latest.Timestamp()
	if err != nil {
		return Snapshot{}, snapshotTimeError(latest, err)
	}
	for _, snap := range snaps[1:] {
		ts, err := snap.Timestamp()
		if err != nil {
			return Snapshot{}, snapshotTimeError(snap, err)
		}
		if ts.After(latestTime) {
			latest, latestTime = snap, ts
		}
	}
	return latest, nil
}

func snapshotTimeError(snap Snapshot, err error) error {
	return fmt.Errorf("snapshot %s has unparseable time %q: %w", snap.ShortID(), snap.Time, err)
}

func parseSnapshotsJSON(output string) ([]Snapshot, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil, nil
	}

	var snapshots []Snapshot
	if err := json.Unmarshal([]byte(output), &snapshots); err != nil {
		return nil, fmt.Errorf("failed to parse snapshots JSON: %w", err)
	}
	return snapshots, nil
}
