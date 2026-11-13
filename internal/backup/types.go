package backup

import (
	"context"
	"fmt"
	"slices"

	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/env"
)

//go:generate mockgen -source=types.go -destination=mock_types.go -package=backup ComposeManager,EnvLoader

// EnvLoader abstracts env.Loader for dependency injection.
type EnvLoader interface {
	Load(ctx context.Context, envName env.EnvName) (*env.EnvConfig, error)
}

// ComposeManager abstracts compose.Manager for dependency injection.
type ComposeManager interface {
	Exec(ctx context.Context, envName string, service string, cmd []string, envVars map[string]string, extraFiles ...string) (string, error)
	Up(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	UpServices(ctx context.Context, envName string, envVars map[string]string, services []string, extraFiles ...string) error
	Restart(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Down(ctx context.Context, envName string, envVars map[string]string, withVolumes bool, extraFiles ...string) error
	Pull(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Ps(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) ([]compose.ContainerSummary, error)
	BuildComposeFilesWith(envName string, extraFiles ...string) []string
}

// VolumeSuffix selects which set of docker volumes a restore writes to.
// The empty suffix targets the stack's primary (default) volumes; named
// suffixes target "<volume>_<suffix>" copies created by the matching compose
// overlay. Suffixes are chosen by the CLI command path, never by the user,
// so an unexpected value can never widen the blast radius of a restore — or,
// for destroy, of a deletion.
type VolumeSuffix string

var validVolumeSuffixes = []VolumeSuffix{VolumeSuffixPrimary, VolumeSuffixRestored}

const (
	// VolumeSuffixPrimary targets the default (unsuffixed) volume names.
	VolumeSuffixPrimary VolumeSuffix = ""
	// VolumeSuffixRestored targets the *_restored overlay volumes (dev-only
	// backup verification sandbox).
	VolumeSuffixRestored VolumeSuffix = "restored"
)

func (v VolumeSuffix) Validate() error {
	if slices.Contains(validVolumeSuffixes, v) {
		return nil
	}
	return fmt.Errorf("invalid volume suffix %q, must be one of: %q, %q", v, VolumeSuffixPrimary, VolumeSuffixRestored)
}

// IsPrimary reports whether the suffix targets the default volume names.
func (v VolumeSuffix) IsPrimary() bool { return v == VolumeSuffixPrimary }

// apply decorates a primary volume name with the suffix.
func (v VolumeSuffix) apply(base string) string {
	if v.IsPrimary() {
		return base
	}
	return base + "_" + string(v)
}
