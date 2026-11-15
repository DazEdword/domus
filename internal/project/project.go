// Package project is the concept of a domus project: where one lives
// (marker, discovery, the path vocabulary) and what one looks like when
// nobody has answered yet (the default base, the hosting profiles, the
// explicit project.yaml spec and its write-and-reload guarantee). The
// interactive interviews that collect a family's answers are presentation
// and live at the CLI edge; this package is the domain they author.
package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrNotFound reports that no project marker exists in the start directory
// or any parent. Callers that can legitimately operate OUTSIDE a project
// (only `domus init`, seeding a fresh directory) branch on this sentinel;
// every other failure must surface.
var ErrNotFound = errors.New("no domus project found")

// MarkerRelPath identifies a Domus project checkout. It is also the
// source-of-truth config that `domus env generate` renders deploy/ from.
var MarkerRelPath = "project.yaml"

// Well-known names within the project layout. They live here because the
// layout is one contract shared by the CLI, the compose wrapper, secrets,
// backup/restore, and the mage targets: a rename lands in one place.
//
// The relative paths are valid BOTH under Paths.ProjectRoot (local) and
// joined onto a remote environment's cfg.RemoteDir — rsync mirrors this
// tree verbatim. Remote callers join the Rel builders onto their root
// instead of re-spelling the layout.
const (
	composeBaseName    = "docker-compose.yml"
	composeNameFormat  = "docker-compose.%s.yml"
	composeOtelName    = "docker-compose.otel.yml"
	composeRestoreName = "docker-compose.dev.restore.yml"
	envFileNameFormat  = ".env.%s"
	secretsNameFormat  = "secrets.%s.enc.yaml"
	ageKeysName        = "keys.txt"
	// metaDirName is the CLI bookkeeping directory in every project;
	// stateFileName records the scaffold baseline inside it (see
	// internal/state).
	metaDirName   = ".domus"
	stateFileName = "state.json"
)

// Relative path builders, rooted at the project root (or a remote deploy
// directory, which mirrors it).

// DeployDirRel is the deploy/ directory.
func DeployDirRel() string { return "deploy" }

// DockerDirRel is the compose-file directory, deploy/docker.
func DockerDirRel() string { return filepath.Join("deploy", "docker") }

// EnvDirRel is the environment-file directory, deploy/env.
func EnvDirRel() string { return filepath.Join("deploy", "env") }

// ComposeBaseRel is the shared docker-compose.yml.
func ComposeBaseRel() string { return filepath.Join(DockerDirRel(), composeBaseName) }

// ComposeFileRel is the per-environment compose overlay.
func ComposeFileRel(envName string) string {
	return filepath.Join(DockerDirRel(), fmt.Sprintf(composeNameFormat, envName))
}

// ComposeOtelRel is the observability-stack compose overlay.
func ComposeOtelRel() string { return filepath.Join(DockerDirRel(), composeOtelName) }

// ComposeRestoreRel is the dev-only restore-sandbox compose overlay.
func ComposeRestoreRel() string { return filepath.Join(DockerDirRel(), composeRestoreName) }

// EnvFileRel is the per-environment env file consumed by compose.
func EnvFileRel(envName string) string {
	return filepath.Join(EnvDirRel(), fmt.Sprintf(envFileNameFormat, envName))
}

// SecretsFileRel is the per-environment SOPS-encrypted secrets file.
func SecretsFileRel(envName string) string {
	return filepath.Join(EnvDirRel(), fmt.Sprintf(secretsNameFormat, envName))
}

// SopsConfigRel is the repo-root .sops.yaml.
func SopsConfigRel() string { return ".sops.yaml" }

// SopsKeysFileRel is the per-environment age identity key under .sops/.
func SopsKeysFileRel(envName string) string {
	return filepath.Join(".sops", envName, ageKeysName)
}

// Paths holds the well-known directories of a Domus checkout.
type Paths struct {
	ProjectRoot string
	ProjectFile string
	ScriptsDir  string
	DeployDir   string
	DockerDir   string
	EnvDir      string
	ConfigDir   string
	// MetaDir is the CLI's bookkeeping directory (.domus/); StateFile is
	// the scaffold baseline record it holds. The templates and static files
	// a project renders from ship embedded in the binary (internal/assets),
	// so a checkout carries no templates/ tree of its own.
	MetaDir   string
	StateFile string
}

// At builds Paths for an explicit project root.
func At(root string) Paths {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	return Paths{
		ProjectRoot: abs,
		ProjectFile: filepath.Join(abs, MarkerRelPath),
		ScriptsDir:  filepath.Join(abs, "scripts"),
		DeployDir:   filepath.Join(abs, DeployDirRel()),
		DockerDir:   filepath.Join(abs, DockerDirRel()),
		EnvDir:      filepath.Join(abs, EnvDirRel()),
		ConfigDir:   filepath.Join(abs, "deploy", "configs"),
		MetaDir:     filepath.Join(abs, metaDirName),
		StateFile:   filepath.Join(abs, metaDirName, stateFileName),
	}
}

// Absolute accessors, rooted at ProjectRoot. Callers that carry Paths use
// these instead of re-spelling layout components.

// ComposeFiles returns the compose files in load order: base first, then the
// environment overlay.
func (p Paths) ComposeFiles(envName string) []string {
	return []string{p.ComposeBase(), p.ComposeFile(envName)}
}

// ComposeBase returns the shared docker-compose.yml.
func (p Paths) ComposeBase() string { return filepath.Join(p.ProjectRoot, ComposeBaseRel()) }

// ComposeFile returns the per-environment compose overlay.
func (p Paths) ComposeFile(envName string) string {
	return filepath.Join(p.ProjectRoot, ComposeFileRel(envName))
}

// ComposeOtel returns the observability-stack compose overlay.
func (p Paths) ComposeOtel() string { return filepath.Join(p.ProjectRoot, ComposeOtelRel()) }

// ComposeRestore returns the dev-only restore-sandbox compose overlay.
func (p Paths) ComposeRestore() string {
	return filepath.Join(p.ProjectRoot, ComposeRestoreRel())
}

// EnvFile returns the per-environment env file consumed by compose.
func (p Paths) EnvFile(envName string) string {
	return filepath.Join(p.ProjectRoot, EnvFileRel(envName))
}

// SecretsFile returns the per-environment SOPS-encrypted secrets file.
func (p Paths) SecretsFile(envName string) string {
	return filepath.Join(p.ProjectRoot, SecretsFileRel(envName))
}

// SopsConfigFile returns the repo-root .sops.yaml.
func (p Paths) SopsConfigFile() string { return filepath.Join(p.ProjectRoot, SopsConfigRel()) }

// SopsKeysFile returns the per-environment age identity key.
func (p Paths) SopsKeysFile(envName string) string {
	return filepath.Join(p.ProjectRoot, SopsKeysFileRel(envName))
}

// CurrentDir resolves the process working directory. ENOENT almost always
// means the shell is parked in a directory that was deleted or recreated
// underneath it (rm -rf && mkdir, a re-checked-out worktree): the path name
// still resolves, but the cwd inode is gone. Say so — the raw getwd error
// reads like a CLI failure otherwise.
func CurrentDir() (string, error) {
	cwd, err := os.Getwd()
	if errors.Is(err, syscall.ENOENT) {
		return "", errors.New(
			"failed to determine current directory: your shell's working directory no longer exists " +
				"(it was deleted or recreated); cd out and back in, or pass --dir")
	}
	if err != nil {
		return "", fmt.Errorf("failed to determine current directory: %w", err)
	}
	return cwd, nil
}

// Discover walks upward from start (default: current directory) looking for
// the deploy config marker file.
func Discover(start string) (Paths, error) {
	if start == "" {
		cwd, err := CurrentDir()
		if err != nil {
			return Paths{}, err
		}
		start = cwd
	}

	dir, err := filepath.Abs(start)
	if err != nil {
		return Paths{}, fmt.Errorf("invalid path %q: %w", start, err)
	}

	for {
		marker := filepath.Join(dir, MarkerRelPath)
		if _, err := os.Stat(marker); err == nil {
			return At(dir), nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return Paths{}, fmt.Errorf(
				"%w: %s not found in %s or any parent directory (use --dir or DOMUS_DIR)",
				ErrNotFound, MarkerRelPath, start)
		}
		dir = parent
	}
}
