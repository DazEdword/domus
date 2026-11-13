package cli

import (
	"fmt"
	"slices"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/render"
	"github.com/dazedword/akalule-cloud/internal/ui"
	"github.com/spf13/cobra"
)

func newEnvCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("env", "Manage akalule target environments")

	allConfigs := func() (*config.Project, error) {
		paths, err := root.requireProject()
		if err != nil {
			return nil, err
		}
		return root.config.All(paths.ProjectFile)
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List available environments (from project.yaml)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgs, err := allConfigs()
			if err != nil {
				return err
			}

			active := root.envName()
			rows := make([][]string, 0, len(cfgs.Environments))
			for _, name := range cfgs.SortedEnvironmentNames() {
				cfg := cfgs.Environments[name]
				marker := ""
				if name == active {
					marker = "*"
				}
				remote := "-"
				if cfg.RemoteHost != "" {
					remote = fmt.Sprintf("%s@%s", cfg.RemoteUser, cfg.RemoteHost)
				}
				display := cfg.DisplayName
				if display == "" {
					display = name
				}
				rows = append(rows, []string{marker, name, display, remote})
			}

			root.render.Table(ui.Table{
				Headers:   []string{"ACTIVE", "NAME", "DISPLAY", "REMOTE"},
				Rows:      rows,
				StatusCol: ui.NoStatusCol,
			})
			return nil
		},
	}

	get := &cobra.Command{
		Use:   "get <env>",
		Short: "Show all configuration details for an environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			cfgs, err := allConfigs()
			if err != nil {
				return err
			}
			cfg, ok := cfgs.Environments[name]
			if !ok {
				return fmt.Errorf("invalid environment: %s (run 'akalule env list' to see options)", name)
			}

			display := cfg.DisplayName
			if display == "" {
				display = "-"
			}
			protected := "no"
			if env.EnvName(name).IsProtected() {
				protected = "yes"
			}
			remoteHost, remoteUser, remotePort, remoteDir := "-", "-", "-", "-"
			if cfg.RemoteHost != "" {
				remoteHost, remoteUser, remotePort, remoteDir = cfg.RemoteHost, cfg.RemoteUser, cfg.RemotePort, cfg.RemoteDir
			}
			if cfg.Name == root.envName() {
				root.render.Header("Environment: " + name + " (active)")
			} else {
				root.render.Header("Environment: " + name)
			}
			root.render.Note("  Display name:  " + display)
			root.render.Note("  Protected:     " + protected)
			root.render.Note("  Remote host:   " + remoteHost)
			root.render.Note("  Remote user:   " + remoteUser)
			root.render.Note("  Remote port:   " + remotePort)
			root.render.Note("  Remote dir:    " + remoteDir)

			if len(cfg.AccessURLs) > 0 {
				root.render.Note("  Access URLs:")
				labels := make([]string, 0, len(cfg.AccessURLs))
				for label := range cfg.AccessURLs {
					labels = append(labels, label)
				}
				slices.Sort(labels)
				rows := make([][]string, 0, len(labels))
				for _, label := range labels {
					rows = append(rows, []string{"    " + label, cfg.AccessURLs[label]})
				}
				root.render.Table(ui.Table{
					Headers:   []string{"SERVICE", "URL"},
					Rows:      rows,
					StatusCol: ui.NoStatusCol,
				})
			}
			if cfg.AccessNote != "" {
				root.render.Note("  Access note:   " + cfg.AccessNote)
			}
			return nil
		},
	}

	activate := &cobra.Command{
		Use:   "activate <env>",
		Short: "Set the default environment for this project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			cfgs, err := root.config.All(paths.ProjectFile)
			if err != nil {
				return err
			}
			if _, ok := cfgs.Environments[name]; !ok {
				return fmt.Errorf("invalid environment: %s (run 'akalule env list' to see options)", name)
			}

			target, err := root.setActiveEnv(paths.ProjectRoot, name)
			if err != nil {
				return err
			}

			root.render.Success("Active environment set to: " + name)
			root.render.Note("  Stored in: " + target)
			root.render.Note("  For project: " + paths.ProjectRoot)
			root.render.Note("  Override per-command with -e/--env or AKALULE_ENV")
			return nil
		},
	}

	var generateAll, generateCheck, generateForce, generateAdopt bool
	generate := &cobra.Command{
		Use:   "generate",
		Short: "Render deploy/ files from project.yaml and the embedded payload (never edit generated files by hand)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			if generateForce && generateAdopt {
				return fmt.Errorf("--force and --adopt are mutually exclusive: overwrite the edits or keep them, not both")
			}
			svc := render.NewService(paths, root.progress())
			svc.Version = root.version.Version

			if generateCheck {
				envs := []string{root.envName()}
				if generateAll {
					envs = nil
				}
				drift, err := svc.Check(envs)
				for _, d := range drift {
					root.render.Warn(d.Message())
				}
				if err != nil {
					return err
				}
				root.render.Success("All generated files are up to date")
				return nil
			}
			opts := render.ApplyOptions{Force: generateForce, Adopt: generateAdopt}
			if generateAll {
				res, err := svc.GenerateAll(opts)
				if err != nil {
					return err
				}
				reportConflicts(root, res.Conflicts)
				return nil
			}
			res, err := svc.Generate(root.envName(), opts)
			if err != nil {
				return err
			}
			reportConflicts(root, res.Conflicts)
			return nil
		},
	}
	generate.Flags().BoolVar(&generateAll, "all", false, "generate every environment defined in project.yaml")
	generate.Flags().BoolVar(&generateCheck, "check", false, "report drift against project.yaml/payload without writing")
	generate.Flags().BoolVar(&generateForce, "force", false, "overwrite local edits to managed files instead of keeping them")
	generate.Flags().BoolVar(&generateAdopt, "adopt", false, "keep local edits and record them as the new baseline")

	cmd.AddCommand(list, get, activate, generate)
	return cmd
}

// setActiveEnv persists the default environment for one project into the
// workspaces file beside the loaded config file. Config settings and their
// comments are never touched: workspace memory is a file of its own, keyed
// by absolute project root, so sibling projects sharing one user account
// never inherit each other's active environment (see internal/config).
// The resolved file path is returned for display.
func (c *RootCommand) setActiveEnv(projectRoot, envName string) (string, error) {
	path, err := config.WorkspacePath(c.cfg.ConfigFileUsed())
	if err != nil {
		return "", err
	}
	return path, c.userCfg.SetWorkspaceEnv(path, projectRoot, envName)
}

// userConfigPath resolves the file the config commands operate on: the one
// Viper actually loaded (explicit --config, or the default location when it
// exists), else the default location itself — which may not exist yet and is
// then the create target.
func (c *RootCommand) userConfigPath() (string, error) {
	if p := c.cfg.ConfigFileUsed(); p != "" {
		return p, nil
	}
	return config.Path()
}
