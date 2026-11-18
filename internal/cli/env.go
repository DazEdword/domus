package cli

import (
	"fmt"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/ui/views"
	"github.com/spf13/cobra"
)

func newEnvCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("env", "Manage domus target environments")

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
			views.RenderEnvList(root.render, cfgs, root.envName())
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
				return fmt.Errorf("invalid environment: %s (run 'domus env list' to see options)", name)
			}
			views.RenderEnvDetails(root.render, name, cfg, name == root.envName())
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
				return fmt.Errorf("invalid environment: %s (run 'domus env list' to see options)", name)
			}

			target, err := root.setActiveEnv(paths.ProjectRoot, name)
			if err != nil {
				return err
			}

			root.render.Success("Active environment set to: " + name)
			root.render.Note("  Stored in: " + target)
			root.render.Note("  For project: " + paths.ProjectRoot)
			root.render.Note("  Override per-command with -e/--env or DOMUS_ENV")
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
			return app.EnvGenerate(root.session(paths), app.EnvGenerateOptions{
				All: generateAll, Check: generateCheck, Force: generateForce, Adopt: generateAdopt,
			})
		},
	}
	generate.Flags().BoolVar(&generateAll, "all", false, "generate every environment defined in project.yaml")
	generate.Flags().BoolVar(&generateCheck, "check", false, "report drift against project.yaml/payload without writing")
	generate.Flags().BoolVar(&generateForce, "force", false, "overwrite local edits to managed files instead of keeping them")
	generate.Flags().BoolVar(&generateAdopt, "adopt", false, "keep local edits and record them as the new baseline")

	cmd.AddCommand(list, get, activate, generate)
	return cmd
}

// setActiveEnv persists the project's default environment into
// workspaces.yaml beside the config file (its own file, keyed by absolute
// project root — see internal/config). Returns the path for display.
func (c *RootCommand) setActiveEnv(projectRoot, envName string) (string, error) {
	path, err := config.WorkspacePath(c.cfg.ConfigFileUsed())
	if err != nil {
		return "", err
	}
	return path, c.userCfg.SetWorkspaceEnv(path, projectRoot, envName)
}

// userConfigPath resolves the config file commands operate on: the loaded
// one, else the default location (the create target when absent).
func (c *RootCommand) userConfigPath() (string, error) {
	if p := c.cfg.ConfigFileUsed(); p != "" {
		return p, nil
	}
	return config.Path()
}
