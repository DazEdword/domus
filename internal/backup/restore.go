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

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/dazedword/akalule-cloud/internal/project"
)

type Snapshot struct {
	ID       string   `json:"id"`
	Time     string   `json:"time"`
	Hostname string   `json:"hostname"`
	Tags     []string `json:"tags"`
	Paths    []string `json:"paths"`
	Size     string   `json:"size"`
}

// ShortID returns the leading 8 characters of the snapshot ID — the shape
// used in logs and human output, where full IDs are noise.
func (s Snapshot) ShortID() string {
	if len(s.ID) > 8 {
		return s.ID[:8]
	}
	return s.ID
}

// Timestamp parses the snapshot time. Restic serializes snapshot times as
// RFC3339Nano; parsing (rather than string comparison) keeps ordering
// correct across different UTC offsets.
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

	// Each environment restores only its own backup into its primary
	// volumes. The single exception is the dev-only _restored sandbox
	// ('restore verify --from <env>'), which never touches live data.
	if cfg.VolumeSuffix.IsPrimary() && cfg.From != cfg.Destination {
		return fmt.Errorf("primary restores are restricted to each environment: %s's backup restores only into %s's primary volumes, not %s's; use 'restore verify --from %s' to exercise it in dev's disposable _restored volumes", cfg.From, cfg.From, cfg.Destination, cfg.From)
	}

	return nil
}

// restoreVolumes maps snapshot paths to the primary (base) volume names they
// restore into. Suffixing is applied at destination time.
var restoreVolumes = []struct {
	src  string
	base string
}{
	{"data/immich", "immich_data"},
	{"data/seafile", "seafile_data"},
	{"data/seafile_db", "seafile_db_data"},
	{"data/radicale", "radicale_data"},
	{"data/affine", "affine_storage"},
	{"data/affine_config", "affine_config"},
	{"data/postgres", "postgres_data"},
	{"data/firefly_upload", "firefly_upload"},
	{"data/kitchenowl", "kitchenowl_data"},
	{"data/db_dumps", "db_dumps"},
}

// VolumeState reports what a restore/destroy would hit on the docker daemon.
type VolumeState struct {
	Name      string
	Exists    bool
	UsedBytes int64
}

// RestorePlan is everything the CLI needs to show and confirm before a
// restore touches the daemon.
type RestorePlan struct {
	Source       env.EnvName
	Destination  env.EnvName
	Snapshot     Snapshot
	VolumeSuffix VolumeSuffix
	// Project is the compose project name — the prefix on every docker
	// volume name below.
	Project string
	// DockerHost names the daemon the whole operation runs against
	// (local socket, ssh remote, desktop VM — whatever docker resolves).
	DockerHost string
	// DestinationVolumeNames are the resolved "<project>_<volume>" names the
	// copy step will write into.
	DestinationVolumeNames []string
	Volumes                []VolumeState
}

// DestroyTarget describes exactly which daemon and volume set a Destroy will
// delete from, so the confirmation dialog can say WHERE it runs.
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
	Runner  command.Runner
	Compose ComposeManager
	Env     EnvLoader
	Files   file.FileManager
	Logger  *slog.Logger
	Config  *config.Manager
	Paths   project.Paths
	// TempRoot is the parent dir for per-run restore temp dirs. Empty
	// (the default) means the OS temp dir — resolution is delegated to
	// MkdirTemp's documented behavior. Overridable for tests.
	TempRoot          string
	HealthyWait       time.Duration
	HealthyMaxRetries int
}

func NewRestoreService(runner command.Runner, envLoader EnvLoader, compose ComposeManager, files file.FileManager, root string) *RestoreService {
	return &RestoreService{
		Runner:  runner,
		Compose: compose,
		Env:     envLoader,
		Files:   files,
		Logger:  slog.Default(),
		Config:  &config.Manager{},
		Paths:   project.At(root),
		// TempRoot left empty: MkdirTemp("") resolves to the OS temp dir
		// at call time. Tests override it to isolate per-run restore dirs.
		HealthyWait:       5 * time.Second,
		HealthyMaxRetries: 30,
	}
}

// prepared is the resolved state shared by Plan and Restore: validating the
// config, loading both environments, and resolving the snapshot is the same
// read-only work whether the caller wants a preview or execution.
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

// Plan validates the config, resolves the snapshot, and probes the size of
// every destination volume. It performs no writes: docker runs are limited
// to listing and read-only measurement.
func (s *RestoreService) Plan(ctx context.Context, cfg RestoreConfig) (*RestorePlan, error) {
	prep, err := s.prepare(ctx, cfg)
	if err != nil {
		return nil, err
	}

	names := s.destinationVolumeNames(prep.pc.VolumePrefix, cfg.VolumeSuffix)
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

// Restore executes a previously planned restore: stops the destination
// stack, restores the snapshot into a temp dir, copies it into the
// (suffixed) destination volumes, and brings the stack back up.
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

	// Per-run temp dir: unique (concurrent or stale restores can't collide)
	// and cleaned on EVERY path — failure included — so restored private
	// data never lingers in a predictable location.
	tmpDir, err := s.Files.MkdirTemp(s.TempRoot, "akalule-restore-*")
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

	if err := s.copyToVolumes(ctx, prep.pc.VolumePrefix, cfg.VolumeSuffix, tmpDir); err != nil {
		return nil, err
	}

	s.Logger.Info("Starting services")
	if err := s.startServices(ctx, cfg.Destination, prep.envVars, prep.files); err != nil {
		return nil, fmt.Errorf("failed to start services: %w", err)
	}

	s.Logger.Info("Restore complete")

	return prep.pc.Deployment, nil
}

// Destroy tears down the restore stack and removes ONLY volumes carrying the
// given suffix. It refuses the primary (empty) suffix outright: under no
// circumstances are the default volumes destroyed through this path.
func (s *RestoreService) Destroy(ctx context.Context, suffix VolumeSuffix) ([]string, error) {
	if err := suffix.Validate(); err != nil {
		return nil, err
	}
	if suffix.IsPrimary() {
		return nil, fmt.Errorf("refusing to destroy: the primary (unsuffixed) volumes are never destroyed")
	}

	// Suffixed restore volumes exist only in the dev stack (enforced by
	// RestoreConfig.Validate), so destroy always targets dev.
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

// PlanDestroy lists the existing suffixed volumes (with sizes) and the
// daemon they live on, so the CLI can show and confirm exactly WHAT gets
// deleted and WHERE, before a Destroy runs.
func (s *RestoreService) PlanDestroy(ctx context.Context, suffix VolumeSuffix) (*DestroyTarget, error) {
	if err := suffix.Validate(); err != nil {
		return nil, err
	}
	if suffix.IsPrimary() {
		return nil, fmt.Errorf("refusing to plan a destroy: the primary (unsuffixed) volumes are never destroyed")
	}

	// Same rationale as Destroy: only the dev stack has suffixed volumes.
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

// loadSourceConfig loads and validates the source environment's restic
// config and returns the env vars used for every restic and compose call.
// The destination stack runs with the SOURCE's vars on purpose: restored
// data embeds source credentials (e.g. postgres roles), so the destination
// must speak with the source's secrets to serve it.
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

func (s *RestoreService) destinationVolumeNames(prefix string, suffix VolumeSuffix) []string {
	names := make([]string, 0, len(restoreVolumes))
	for _, vol := range restoreVolumes {
		names = append(names, volumeName(prefix, vol.base, suffix))
	}
	return names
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

func (s *RestoreService) startServices(ctx context.Context, destination env.EnvName, envVars map[string]string, files []string) error {
	s.Logger.Info("Starting postgres and valkey")
	if err := s.Compose.UpServices(ctx, string(destination), envVars, []string{"postgres", "valkey"}, files...); err != nil {
		return fmt.Errorf("failed to start infrastructure: %w", err)
	}

	s.Logger.Info("Waiting for postgres to accept connections")
	if err := s.waitForPostgresReady(ctx, destination, envVars, files); err != nil {
		return fmt.Errorf("postgres failed to become healthy: %w", err)
	}

	s.Logger.Info("Starting remaining services")
	return s.Compose.Up(ctx, string(destination), envVars, files...)
}

// waitForPostgresReady polls pg_isready inside the postgres service until it
// accepts connections (or the retry budget/context gives up). Postgres-only:
// the probe is pg_isready, so it is not a generic health waiter. pg_isready
// reports whether the SERVER accepts connections — independent of any role —
// so no user is needed.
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

// copyToVolumes wipes each destination volume, copies the restored data
// in, and — on success — empties the source copy in the same container.
// Wiping first matters for primary volumes: without it, cp would MERGE
// the snapshot over dev's existing data instead of replacing it. The src
// mount is deliberately read-WRITE: the root-owned restored files can only
// be deleted by the container that mirrors their ownership. Temp-dir
// removal itself stays the caller's (Restore).
func (s *RestoreService) copyToVolumes(ctx context.Context, prefix string, suffix VolumeSuffix, tmpDir string) error {
	for _, vol := range restoreVolumes {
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

// cleanupTempDir empties the per-run restore dir, deferred by Restore.
// Deletion happens ONLY inside alpine: the restored files are root-owned,
// so the host could never remove them anyway. The dir itself is the bind
// mount — no container can remove its own mount point — so only the (now
// empty, user-owned) shell survives, at most a stray directory in the OS
// temp location.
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

// volumeStates reports existence and size for the given volume names,
// listing the daemon exactly once.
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

// dockerHostName asks the docker CLI which daemon it actually resolves to
// (local socket, ssh context, desktop VM…). Plans show it so the user knows
// WHERE the operation will run before confirming.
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

// volumeUsedBytes measures a volume with du over a read-only mount; the
// measurement never writes to the volume being inspected.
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

// listSuffixedVolumes returns daemon volumes named "<project>_*_<suffix>".
// A primary volume can never match: their names do not end with the suffix.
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

// restic helpers (only used by restore workflow)

func (s *RestoreService) envFile(name env.EnvName) string {
	return s.Paths.EnvFile(string(name))
}

// resticRunArgs builds the docker compose run scaffold for a one-off restic
// invocation against the restic-scheduler service. Compose files always come
// from the destination env (that is where the run happens); the env file
// comes from the SOURCE env, whose repo credentials the restic command uses.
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

// resolveSnapshot picks the snapshot to restore: the requested ID (exact or
// unambiguous prefix) or the newest one. Restoring an unknown ID is refused
// instead of being handed to restic — the user confirms this exact snapshot.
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

// latestSnapshot returns the snapshot with the greatest timestamp. Times are
// parsed (not compared as strings) so mixed UTC offsets order correctly —
// a lexicographic compare would silently restore the wrong snapshot.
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
