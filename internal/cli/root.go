package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/dazedword/domus/internal/ui/views"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// errEnvRequired is returned when a command needs an explicit --env value.
var errEnvRequired = errors.New("--env is required for this command")

// VersionInfo describes the running build. GoReleaser injects it through
// ldflags; cmd/domus falls back to the binary's build info for `go install`
// and source builds so every release stays distinguishable.
type VersionInfo struct {
	Version string
	Commit  string
	Date    string
	// BuiltBy names the pipeline that produced the binary: "goreleaser" for
	// published releases, "source" for anything built by hand.
	BuiltBy string
}

// RootCommand owns the root domus command, its Viper config, the user
// config store, and the active renderer.
type RootCommand struct {
	cfg     *viper.Viper
	config  *config.Manager
	userCfg *config.Store
	render  ui.Renderer
	in      io.Reader
	out     io.Writer
	version VersionInfo
	// pflags lets env resolution see whether --env was explicitly set.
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

// NewViper creates a Viper with the DOMUS_ prefix; the replacer maps both
// "-" and "." separators so AutomaticEnv never seeks a literal dot.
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
			// The control-node contract, applied to this process: every
			// subprocess (sops, age-keygen, ansible-playbook) resolves
			// through the project's mise toolchain whether or not the
			// user's shell activated mise. Best-effort and silent outside
			// a project; `domus control check` reports the real verdict.
			if paths, err := c.projectPaths(); err == nil {
				control.ApplyToolchainPATH(cmd.Context(), paths.ProjectRoot)
			}
			c.render = ui.New(c.uiSettings(), c.out, c.in)
			// Ctrl+C must abort blocked prompts too: the renderer turns
			// the cancelled context into ui.ErrInterrupted.
			if i, ok := c.render.(ui.Interruptible); ok {
				i.WithContext(cmd.Context())
			}
			// CLI self-management: consuming verbs keep their settings home
			// ready, so no individual command (init included) owes the
			// user a config-creation step.
			if !skipsUserConfigSeed(cmd) {
				c.ensureUserConfig()
			}
			return nil
		},
	}

	pf := rootCmd.PersistentFlags()
	pf.StringVar(&configFile, "config", "", "user config file path (default ~/.config/domus/config.yaml, macOS: ~/Library/Application Support/domus/config.yaml; see 'domus config init')")
	pf.String("dir", "", "domus project root (default: search upward from the current directory)")
	pf.StringP("env", "e", "dev", "target environment")
	pf.Bool("plain", false, "plain ANSI-free output (also: DOMUS_PLAIN=1, NO_COLOR, non-TTY stdout)")
	pf.String("theme", config.DefaultTheme, "color theme for styled output: light|dark|auto")
	pf.Bool("local", false, "force local execution even for environments with a remote host")

	for _, name := range []string{"dir", "env", "plain", "theme", "local"} {
		_ = c.cfg.BindPFlag(name, pf.Lookup(name))
	}
	c.pflags = pf

	// Help runs outside PersistentPreRunE: rebuild config+renderer here.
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
		newControlCommand(c),
		newStatusCommand(c),
		newVersionCommand(c),
	)

	return rootCmd
}

// groupCmd creates a command group: help when run bare, error on unknown
// subcommands (cobra skips arg validation for non-runnable parents).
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

// addForceFlag declares the shared --force/-y escape hatch on a gated
// command; desc distinguishes protected-environment gates from always-on
// prompts.
func addForceFlag(cmd *cobra.Command, target *bool, desc string) {
	cmd.Flags().BoolVarP(target, "force", "y", false, desc)
}

// firstArg returns args[0] or "" — the optional [service] argument shape.
func firstArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// customHelpWrapper renders help through the active renderer.
func (c *RootCommand) customHelpWrapper(cmd *cobra.Command, configFile string) {
	// Help stays useful even with a broken config: it is how the user
	// finds --config. Commands hard-fail on the same error.
	_ = c.initConfig(configFile)
	views.RenderHelp(ui.New(c.uiSettings(), c.out, c.in), helpOf(cmd))
}

// helpOf reads cobra's structured APIs into plain data — the same fields
// and predicates its default usage template uses.
func helpOf(cmd *cobra.Command) views.Help {
	h := views.Help{Description: cmp.Or(cmd.Long, cmd.Short)}
	if cmd.Runnable() {
		h.Usage = append(h.Usage, cmd.UseLine())
	}
	if cmd.HasAvailableSubCommands() {
		h.Usage = append(h.Usage, cmd.CommandPath()+" [command]")
		h.Footer = fmt.Sprintf("Use %q for more information about a command.", cmd.CommandPath()+" [command] --help")
		for _, sub := range cmd.Commands() {
			if sub.IsAvailableCommand() || sub.Name() == "help" {
				h.Commands = append(h.Commands, views.HelpItem{Key: "  " + sub.Name(), Value: sub.Short})
			}
		}
	}
	h.Flags = helpFlags(cmd.LocalFlags())
	h.GlobalFlags = helpFlags(cmd.InheritedFlags())
	return h
}

// helpFlags mirrors pflag's usage column (FlagUsagesWrapped's layout)
// from exported fields.
func helpFlags(flags *pflag.FlagSet) []views.HelpItem {
	var items []views.HelpItem
	flags.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		key := fmt.Sprintf("      --%s", f.Name)
		if f.Shorthand != "" && f.ShorthandDeprecated == "" {
			key = fmt.Sprintf("  -%s, --%s", f.Shorthand, f.Name)
		}
		varname, usage := pflag.UnquoteUsage(f)
		if varname != "" {
			key += " " + varname
		}
		if f.NoOptDefVal != "" && !boolNoOpt(f) {
			key += "[=" + f.NoOptDefVal + "]"
		}
		value := usage
		if def := defaultAnnotation(f); def != "" {
			value += " (default " + def + ")"
		}
		items = append(items, views.HelpItem{Key: key, Value: value})
	})
	return items
}

func boolNoOpt(f *pflag.Flag) bool {
	return (f.Value.Type() == "bool" || f.Value.Type() == "boolfunc") && f.NoOptDefVal == "true"
}

// defaultAnnotation reproduces pflag's "(default ...)": quoted strings,
// hidden at the type's zero value.
func defaultAnnotation(f *pflag.Flag) string {
	switch f.Value.Type() {
	case "bool", "boolfunc":
		if f.DefValue == "false" {
			return ""
		}
		return f.DefValue
	case "string":
		if f.DefValue == "" {
			return ""
		}
		return strconv.Quote(f.DefValue)
	default:
		if f.DefValue == "" || f.DefValue == "0" || f.DefValue == "[]" || f.DefValue == "0s" {
			return ""
		}
		return f.DefValue
	}
}

// uiSettings resolves the renderer settings from Viper; NO_COLOR and
// non-TTY forcing are ui's call at construction.
func (c *RootCommand) uiSettings() ui.Settings {
	return ui.Settings{
		Plain: c.cfg.GetBool("plain"),
		Theme: c.cfg.GetString("theme"),
	}
}

// initConfig loads the optional user config into Viper. Absence is fine
// (flags and env drive everything); a malformed or unreadable file is a
// real error — running on silent defaults would be worse.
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

// configIsAbsent reports "no config file found"; parse and permission
// errors are not absence.
func configIsAbsent(err error) bool {
	var notFound viper.ConfigFileNotFoundError
	return errors.As(err, &notFound) || errors.Is(err, fs.ErrNotExist)
}

// skipsUserConfigSeed names the commands that must see the config file's
// true state: the `config` verbs (init/edit/remove are that file's whole
// subject), `version` (prints and leaves), and the checklist surfaces
// `status`/`onboard` — a command that reports on the settings file must
// never answer its own question by creating it. Everything else runs
// under the CLI's self-management: the root command seeds the settings
// home (documented defaults, absent file only) before the verb works.
func skipsUserConfigSeed(cmd *cobra.Command) bool {
	for c := cmd; c != nil && c.HasParent(); c = c.Parent() {
		switch c.Name() {
		case "config", "version", "status", "onboard":
			return true
		}
	}
	return false
}

// ensureUserConfig creates the CLI config file idempotently; failure
// warns but never blocks the command's real work.
func (c *RootCommand) ensureUserConfig() {
	path, err := c.userConfigPath()
	if err != nil {
		c.render.Warn("Could not determine the CLI config path: " + err.Error())
		return
	}
	created, err := c.userCfg.EnsureAt(path)
	if err != nil {
		c.render.Warn("Could not create the CLI config: " + err.Error())
		return
	}
	if created {
		c.render.Note("Created CLI config: " + path)
	}
}

// envName resolves the target environment: explicit flag/env > project
// workspace memory > global config key > the default (dev).
func (c *RootCommand) envName() string {
	if c.envExplicit() {
		return c.cfg.GetString("env")
	}
	if scoped := c.projectScopedEnv(); scoped != "" {
		return scoped
	}
	return c.cfg.GetString("env")
}

// envExplicit: an explicit --env/DOMUS_ENV outranks every activation.
func (c *RootCommand) envExplicit() bool {
	return (c.pflags != nil && c.pflags.Changed("env")) || os.Getenv("DOMUS_ENV") != ""
}

// projectScopedEnv returns the workspace-remembered environment, or "".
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

// projectPaths resolves the project root: --dir, DOMUS_DIR, upward search.
func (c *RootCommand) projectPaths() (project.Paths, error) {
	if d := c.cfg.GetString("dir"); d != "" {
		return project.At(d), nil
	}
	return project.Discover("")
}

// session assembles the app.Session — the CLI's whole contribution beyond
// cobra: resolved paths, env, preferences, streams, and the terminal UI.
func (c *RootCommand) session(paths project.Paths) *app.Session {
	userCfgPath, _ := c.userConfigPath()
	return &app.Session{
		Paths:          paths,
		EnvName:        c.envName(),
		EnvPinned:      c.envExplicit(),
		PreferLocal:    c.cfg.GetBool("local"),
		Version:        c.version.Version,
		UserConfigPath: userCfgPath,
		VCSAdvisory:    c.cfg.GetString("warnings.vcs") != "off",
		UI:             terminalUI{render: c.render},
		Streams:        c.streams(),
	}
}

// deployService builds the deploy service for the passthrough verbs
// (logs, shell, validate, otel): the exact Session wiring the gated
// flows use, never a second construction path that can drift.
func (c *RootCommand) deployService() (*deploy.Service, error) {
	paths, err := c.projectPaths()
	if err != nil {
		return nil, err
	}
	return c.session(paths).DeployService(), nil
}

// streams wires subprocess IO to the CLI's own: shared stdout, inherited stdin.
func (c *RootCommand) streams() console.Streams {
	return console.Streams{Stdin: c.in, Stdout: c.out, Stderr: c.out}
}

// requireProject fails when the project root is unresolved.
func (c *RootCommand) requireProject() (project.Paths, error) {
	paths, err := c.projectPaths()
	if err != nil {
		return project.Paths{}, err
	}
	return paths, nil
}

// wizardAvailable: styled forms need a full TTY, accessible forms a
// terminal stdin; otherwise commands point at their scripted paths.
func (c *RootCommand) wizardAvailable(opts forms.Options) bool {
	if ui.IsInteractive(c.in, c.out) {
		return true
	}
	return opts.Accessible && ui.IsTerminalReader(c.in)
}

// wizardOptions maps presentation onto form options: plain → accessible
// line prompts; an explicit theme → the palette; auto → empty, so forms
// paint from huh's live terminal detection.
func (c *RootCommand) wizardOptions() forms.Options {
	if c.render == nil || c.render.Plain() {
		return forms.Options{Accessible: true}
	}
	theme := c.cfg.GetString("theme")
	if !ui.ExplicitTheme(theme) {
		return forms.Options{}
	}
	// Only explicit themes get here.
	return forms.Options{Palette: ui.StylesFor(theme, false).Colors()}
}
