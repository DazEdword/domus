package cli

import (
	"fmt"

	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newProvisionCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("provision", "Provision servers with Ansible")

	for _, name := range []string{"vps", "homelab"} {
		target := name

		var bootstrap bool
		var force bool

		sub := &cobra.Command{
			Use:   target,
			Short: fmt.Sprintf("Run the %s provisioning playbook", target),
			RunE: func(cmd *cobra.Command, _ []string) error {
				paths, err := root.requireProject()
				if err != nil {
					return err
				}
				return app.ProvisionRun(cmd.Context(), root.session(paths), target, app.ProvisionOptions{
					Bootstrap: bootstrap, Force: force,
				})
			},
		}
		sub.Flags().BoolVar(&bootstrap, "bootstrap", false, "bootstrap with root SSH extra-vars")
		addForceFlag(sub, &force, "skip the confirmation prompt")

		cmd.AddCommand(sub)
	}

	return cmd
}
