// The user config file: schema, location, and the store that reads and
// writes it. Reflection-driven rendering and the schema table live in
// schema.go; the per-checkout memory file beside it lives in workspaces.go;
// the init/edit use-case policies live in service.go; the interactive
// editing flow drives this store from the CLI edge
// (internal/cli/config_wizard.go). See the package doc for the contracts
// these files implement.

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/dazedword/domus/internal/file"
	"github.com/spf13/viper"
)

const (
	appDir         = "domus"
	fileName       = "config.yaml"
	workspacesName = "workspaces.yaml"
	backupsDirName = "backups"
	configTypeY    = "yaml"
)

// DefaultEnv mirrors the CLI's built-in target-environment default so the
// generated file states the truth: a fresh config with `env: dev` behaves
// exactly like having no config at all.
const DefaultEnv = "dev"

// DefaultTheme mirrors the CLI's built-in styling behaviour: the generated
// file spells the detection out instead of hiding it behind an empty value.
const DefaultTheme = "auto"

// Themes lists the accepted values of the theme key in prompt order: the
// strings ui.resolvePalette switches on, with "auto" (detect the terminal
// background) as the default.
var Themes = []string{"light", "dark", DefaultTheme}

// Config is the full schema of the user config file. Every field is optional;
// precedence is flag > DOMUS_* environment variable > file > built-in
// default, so an empty or missing key never hides a bound flag's value.
//
// The `desc` tags are documentation: they become the comments in the
// generated file and the rows of `domus config --help`. Keep them
// accurate; the command output regenerates from them on every build.
type Config struct {
	Env   string `yaml:"env" mapstructure:"env" desc:"Fallback environment for checkouts with no remembered workspace environment in workspaces.yaml (see 'domus env activate'). The -e/--env flag and DOMUS_ENV always win."`
	Theme string `yaml:"theme" mapstructure:"theme" desc:"Color theme for styled output: light, dark, or auto. Auto detects the terminal background."`
	Plain bool   `yaml:"plain" mapstructure:"plain" desc:"ANSI-free output for pipes and screen readers. --plain, DOMUS_PLAIN and NO_COLOR also turn it on."`
}

// Dir returns the directory holding the user config file
// ($XDG_CONFIG_HOME/domus, or the OS equivalent).
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("failed to determine config directory: %w", err)
	}
	return filepath.Join(base, appDir), nil
}

// Path returns the default location of the user config file. It says
// nothing about existence — use Store.Exists for that.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fileName), nil
}

// WorkspacePath returns the workspaces file paired with the user config
// file: in the directory of the config file the CLI actually loaded
// (Viper's ConfigFileUsed, so an explicit --config gets its own project
// memory and never touches the real one), else the default config
// directory. Nothing is said about existence — the loaders treat absent
// as empty state.
func WorkspacePath(configFileUsed string) (string, error) {
	if configFileUsed == "" {
		dir, err := Dir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, workspacesName), nil
	}
	return filepath.Join(filepath.Dir(configFileUsed), workspacesName), nil
}

// BackupDir returns the tool-owned directory for out-of-band artifacts —
// `domus secrets backup` writes its plaintext bundles here by default
// ($XDG_DATA_HOME/domus/backups, or the OS equivalent). It lives in the
// data home, not the config home, because a bundle is a generated
// artifact, not a setting; and it lives outside every project root by
// construction, because the point of these bundles is that they are not
// in the repo.
func BackupDir() (string, error) {
	base, err := dataHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, appDir, backupsDirName), nil
}

// dataHome is the XDG data directory: Go ships no UserDataDir, so the
// spec's lookup is spelled out — absolute $XDG_DATA_HOME, else
// ~/.local/share; off Unix, the same base UserConfigDir resolves.
func dataHome() (string, error) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		if d := os.Getenv("XDG_DATA_HOME"); d != "" {
			if !filepath.IsAbs(d) {
				return "", fmt.Errorf("XDG_DATA_HOME is not an absolute path: %s", d)
			}
			return d, nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to determine data directory: %w", err)
		}
		return filepath.Join(home, ".local", "share"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("failed to determine data directory: %w", err)
	}
	return base, nil
}

// Defaults is the values-only form of "no config file": env falls back to
// the CLI default and theme to auto-detection, so a written file behaves
// exactly like an absent one.
func Defaults() Config {
	return Config{Env: DefaultEnv, Theme: DefaultTheme}
}

// Store reads and writes the user config file through an injectable
// FileManager (internal/file). The zero value is not usable — construct
// with NewStore, or hand a &Store{FS: &file.MockFileManager{...}} to tests
// that need failure injection.
type Store struct {
	FS file.FileManager
}

// NewStore wires the store with production dependencies.
func NewStore() *Store {
	return &Store{FS: file.NewFileManager()}
}

// Exists reports whether a config file is present at path.
func (s *Store) Exists(path string) bool {
	_, err := s.FS.Stat(path)
	return err == nil
}

// Read returns the stored configuration as a values-only Config, with the
// documented defaults filled in for keys the file leaves unset — and the
// full defaults when the file itself is absent, since every key is
// optional. That is "what the CLI would actually do": callers (the
// interactive wizard, `domus config set`) prefill and merge from here.
// A malformed file or unknown key is a hard error, never a silent fallback
// (same contract as Validate).
func (s *Store) Read(path string) (Config, error) {
	data, err := s.FS.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("failed to read config file: %w", err)
	}
	cfg, err := decode(data)
	if err != nil {
		return Config{}, err
	}
	if cfg.Env == "" {
		cfg.Env = DefaultEnv
	}
	if cfg.Theme == "" {
		cfg.Theme = DefaultTheme
	}
	return cfg, nil
}

// Write renders cfg as documented YAML and creates the file (0600 in a 0700
// directory). It never merges with an existing file — per-project state is
// nobody's business here (see SetWorkspaceEnv), and config init --force
// deletes before writing.
func (s *Store) Write(path string, cfg Config) error {
	data, err := render(cfg)
	if err != nil {
		return err
	}
	if err := s.FS.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	if err := s.FS.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	return nil
}

// EnsureAt creates the config file at path with documented defaults only
// when it is absent, reporting whether this call created it. That is the
// very first thing `domus init` does.
func (s *Store) EnsureAt(path string) (bool, error) {
	if s.Exists(path) {
		return false, nil
	}
	if err := s.Write(path, Defaults()); err != nil {
		return false, err
	}
	return true, nil
}

// Remove deletes the config file ('domus config remove').
func (s *Store) Remove(path string) error {
	if err := s.FS.RemoveAll(path); err != nil {
		return fmt.Errorf("failed to remove config file: %w", err)
	}
	return nil
}

// Validate parses the file strictly against Config: broken YAML or any key
// the CLI does not read is an error. It backs `domus config edit` so a
// typo left in the editor surfaces then, not silently at the next deploy.
// The bytes are read through the seam, then handed to Viper — the same
// decoder the CLI loads config with at startup.
func (s *Store) Validate(path string) error {
	data, err := s.FS.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}
	_, err = decode(data)
	return err
}

// decode is the single strict read of the schema: the same Viper
// configuration the CLI loads at startup, with UnmarshalExact so nothing
// the CLI does not read survives the round trip.
func decode(data []byte) (Config, error) {
	v := viper.New()
	v.SetConfigType(configTypeY)
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return Config{}, fmt.Errorf("failed to read config file: %w", err)
	}
	var cfg Config
	if err := v.UnmarshalExact(&cfg); err != nil {
		return Config{}, fmt.Errorf("unrecognised or malformed setting: %w", err)
	}
	return cfg, nil
}
