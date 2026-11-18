package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// errEnvRequired is returned when a command needs an explicit --env value.
var errEnvRequired = errors.New("--env is required for this command")

// VersionInfo is injected via ldflags at build time.
type VersionInfo struct {
	Version string
	Commit  string
	Date    string
}

// RootCommand owns the root domus command, its Viper config, the CLI user
// config store, and the active renderer (styled or plain).
type RootCommand struct {
	cfg     *viper.Viper
	config  *config.Manager
	userCfg *config.Store
	render  ui.Renderer
	in      io.Reader
	out     io.Writer
	version VersionInfo
	// pflags is set by Command(); env resolution checks whether --env was
	// explicitly provided, which Viper's bound-flag lookup hides behind
	// the flag's default value.
	pflags *pflag.FlagSet
}

// NewRootCommand returns a RootCommand bound to the given Viper instance.
func NewRootCommand(cfg *viper.Viper, v VersionInfo) *RootCommand {
	return &RootCommand{
		cfg:     cfg,
		config:  &config.Manager{},
		userCfg: config.NewStore(),
		in:      os.Stdin,
		out:     os.Stdout,
		version: v,
	}
}

// WithStreams overrides the default IO streams (used in tests).
func (c *RootCommand) WithStreams(in io.Reader, out io.Writer) *RootCommand {
	c.in, c.out = in, out
	return c
}

// Execute runs the CLI with process defaults, returning the command error.
func Execute(ctx context.Context, version VersionInfo) error {
	v := NewViper()
	root := NewRootCommand(v, version)

	return root.Command().ExecuteContext(ctx)
}

// ExecuteWithArgs runs the CLI with custom args and streams (for testing).
func ExecuteWithArgs(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"}).WithStreams(in, out)
	cmd := root.Command()
	cmd.SetArgs(args)
	cmd.SetOut(out)
	cmd.SetErr(out)
	return cmd.ExecuteContext(ctx)
}

// NewViper creates a Viper instance configured with the DOMUS_ env prefix.
// The replacer covers both separator styles — "-" for today's flat keys,
// "." for any nested key — so AutomaticEnv never looks for a literal dot.
func NewViper() *viper.Viper {
	v := viper.New()
	v.SetEnvPrefix("DOMUS")
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	return v
}

// Command constructs the root cobra command with all subcommand groups.
func (c *RootCommand) Command() *cobra.Command {
	var configFile string

	rootCmd := &cobra.Command{
		Use:           "domus",
		Short:         "Operational CLI for Domus",
		Long:          "Domus operations: deploy, backup, restore, secrets, provisioning.\nStyled output by default; use --plain (or pipe output) for ANSI-free text.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       c.version.Version,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if err := c.initConfig(configFile); err != nil {
				return err
			}
			c.render = ui.New(c.cfg, c.out, c.in)
			// Ctrl+C must abort a blocked prompt too, not just running
			// subprocesses: main's signal.NotifyContext cancels this context
			// and the renderer turns that into ui.ErrInterrupted.
			if i, ok := c.render.(ui.Interruptible); ok {
				i.WithContext(cmd.Context())
			}
			return nil
		},
	}

	pf := rootCmd.PersistentFlags()
	pf.StringVar(&configFile, "config", "", "user config file path (default $XDG_CONFIG_HOME/domus/config.yaml; see 'domus config init')")
	pf.String("dir", "", "domus project root (default: search upward from the current directory)")
	pf.StringP("env", "e", "dev", "target environment")
	pf.Bool("plain", false, "plain ANSI-free output (also: DOMUS_PLAIN=1, NO_COLOR, non-TTY stdout)")
	pf.String("theme", config.DefaultTheme, "color theme for styled output: light|dark|auto")
	pf.Bool("local", false, "force local execution even for environments with a remote host")

	for _, name := range []string{"dir", "env", "plain", "theme", "local"} {
		_ = c.cfg.BindPFlag(name, pf.Lookup(name))
	}
	c.pflags = pf

	// Help runs outside PersistentPreRunE, so the renderer (and config) are
	// (re)built here; cobra propagates this func to all subcommands.
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		c.customHelpWrapper(cmd, configFile)
	})

	rootCmd.AddCommand(
		newConfigCommand(c),
		newEnvCommand(c),
		newDeployCommand(c),
		newInitCommand(c),
		newOnboardCommand(c),
		newUpgradeCommand(c),
		newBackupCommand(c),
		newRestoreCommand(c),
		newSecretsCommand(c),
		newProvisionCommand(c),
		newStatusCommand(c),
		newVersionCommand(c),
	)

	return rootCmd
}

// groupCmd creates a command group that prints help when run bare and fails
// with a clear error on unknown subcommands (cobra skips arg validation for
// non-runnable parents, so a RunE is required).
func groupCmd(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
}

// firstArg returns args[0], or "" when no positional argument was given —
// the shared shape of the optional [service] argument on logs/shell.
func firstArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// customHelpWrapper renders help through the active renderer: plain text in
// plain mode, section headers styled with lipgloss otherwise.
func (c *RootCommand) customHelpWrapper(cmd *cobra.Command, configFile string) {
	// Help is the one surface that must stay useful even when the config is
	// broken: the user needs to find the --config flag to point elsewhere.
	// Commands hard-fail on the same error via PersistentPreRunE.
	_ = c.initConfig(configFile)
	writeHelp(ui.New(c.cfg, c.out, c.in), cmd)
}

var helpSections = map[string]bool{
	"Usage:":                    true,
	"Aliases:":                  true,
	"Examples:":                 true,
	"Available Commands:":       true,
	"Flags:":                    true,
	"Global Flags:":             true,
	"Additional help topics:":   true,
	"Additional help commands:": true,
}

func writeHelp(render ui.Renderer, cmd *cobra.Command) {
	out := render.Out()

	description := cmd.Long
	if description == "" {
		description = cmd.Short
	}

	if render.Plain() {
		_, _ = fmt.Fprintln(out, description)
		_, _ = fmt.Fprintln(out)
		_, _ = fmt.Fprint(out, cmd.UsageString())
		return
	}

	render.Header(description)
	render.Blank()
	for _, line := range strings.Split(strings.TrimRight(cmd.UsageString(), "\n"), "\n") {
		switch {
		case line == "":
			render.Blank()
		case helpSections[line]:
			render.Header(line)
		default:
			_, _ = fmt.Fprintln(out, line)
		}
	}
}

// initConfig loads the optional user config file into Viper. Absence is
// fine — the file is optional, so flags and env drive everything when it is
// not there (including an explicit --config path that does not exist: that
// is how 'env activate' bootstraps a fresh file). Everything else —
// malformed YAML, unreadable file — is a real error: silently running on
// defaults while the user believes their config applies is worse than
// failing early.
func (c *RootCommand) initConfig(configFile string) error {
	if configFile != "" {
		c.cfg.SetConfigFile(configFile)
	} else if dir, err := config.Dir(); err == nil {
		c.cfg.AddConfigPath(dir)
		c.cfg.SetConfigName("config")
		c.cfg.SetConfigType("yaml")
	}
	if err := c.cfg.ReadInConfig(); err != nil && !configIsAbsent(err) {
		return fmt.Errorf("failed to read config file: %w", err)
	}
	return nil
}

// configIsAbsent reports whether err means "no config file found": the
// search-path miss or an explicit path that does not exist. Parse and
// permission errors are not absence.
func configIsAbsent(err error) bool {
	var notFound viper.ConfigFileNotFoundError
	return errors.As(err, &notFound) || errors.Is(err, fs.ErrNotExist)
}

// envName returns the resolved target environment. Precedence: an explicit
// --env flag or DOMUS_ENV, then the workspace file's remembered
// environment for the current project, then the global env key in the user
// config file (legacy form, still honored), then the --env default (dev).
func (c *RootCommand) envName() string {
	if c.envExplicit() {
		return c.cfg.GetString("env")
	}
	if scoped := c.projectScopedEnv(); scoped != "" {
		return scoped
	}
	return c.cfg.GetString("env")
}

// envExplicit reports whether --env or DOMUS_ENV was set for this
// invocation: either one outranks every stored activation.
func (c *RootCommand) envExplicit() bool {
	return (c.pflags != nil && c.pflags.Changed("env")) || os.Getenv("DOMUS_ENV") != ""
}

// projectScopedEnv returns the environment remembered for the current
// project, or "" outside a project and when nothing is activated for it.
// Workspace memory lives in workspaces.yaml beside the loaded config file
// (see config.WorkspacePath).
func (c *RootCommand) projectScopedEnv() string {
	paths, err := c.projectPaths()
	if err != nil {
		return ""
	}
	wsPath, err := config.WorkspacePath(c.cfg.ConfigFileUsed())
	if err != nil {
		return ""
	}
	return c.userCfg.WorkspaceEnv(wsPath, paths.ProjectRoot)
}

// projectPaths resolves the domus project root: --dir flag, DOMUS_DIR,
// then an upward search from the current directory.
func (c *RootCommand) projectPaths() (project.Paths, error) {
	if d := c.cfg.GetString("dir"); d != "" {
		return project.At(d), nil
	}
	return project.Discover("")
}

// deployService builds the deploy service for the resolved project.
func (c *RootCommand) deployService() (*deploy.Service, error) {
	paths, err := c.projectPaths()
	if err != nil {
		return nil, err
	}
	svc := deploy.NewService(paths, c.progress(), c.streams())
	svc.PreferLocal = c.cfg.GetBool("local")
	return svc, nil
}

// requireProject renders a fatal error when the project root is unresolved.
func (c *RootCommand) requireProject() (project.Paths, error) {
	paths, err := c.projectPaths()
	if err != nil {
		return project.Paths{}, err
	}
	return paths, nil
}

// wizardAvailable gates the interactive commands: styled forms need a
// full TTY, accessible forms at least a terminal stdin. Otherwise they
// point at their scripted paths instead of half-running the UI.
func (c *RootCommand) wizardAvailable(opts forms.Options) bool {
	if ui.IsInteractive(c.in, c.out) {
		return true
	}
	return opts.Accessible && ui.IsTerminalReader(c.in)
}

// wizardOptions maps CLI presentation onto form options: the plain
// renderer opts into accessible line prompts; an explicit theme becomes the
// palette; auto leaves it empty so forms paint from the live terminal
// detection huh does.
func (c *RootCommand) wizardOptions() forms.Options {
	if c.render == nil || c.render.Plain() {
		return forms.Options{Accessible: true}
	}
	theme := c.cfg.GetString("theme")
	if !ui.ExplicitTheme(theme) {
		return forms.Options{}
	}
	// Only explicit themes get here; StylesFor ignores the bool for them.
	return forms.Options{Palette: ui.StylesFor(theme, false).Colors()}
}
