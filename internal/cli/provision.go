package cli

import (
	"fmt"

	"github.com/dazedword/akalule-cloud/internal/provision"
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
				svc := provision.NewService(paths, root.streams())

				plan, err := svc.Plan(target, bootstrap)
				if err != nil {
					return err
				}

				if plan.Bootstrap {
					root.render.Header("▸ Bootstrap fresh " + plan.DisplayName)
					root.render.Note("  " + plan.Hint)
				} else {
					root.render.Header("▸ Run Akalule Cloud playbook for " + plan.DisplayName)
				}

				if !force {
					ok, err := root.render.ConfirmYesNo("Proceed? [y/N] ")
					if err != nil {
						return err
					}
					if !ok {
						root.render.Warn("Aborted.")
						return nil
					}
				}

				return svc.Run(cmd.Context(), target, bootstrap)
			},
		}
		sub.Flags().BoolVar(&bootstrap, "bootstrap", false, "bootstrap with root SSH extra-vars")
		addForceFlag(sub, &force, "skip the confirmation prompt")

		cmd.AddCommand(sub)
	}

	return cmd
}
