package cli

import (
	"github.com/dazedword/akalule-cloud/internal/secrets"
	"github.com/spf13/cobra"
)

func newSecretsCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("secrets", "Manage environment secrets (SOPS + age)")

	newService := func() (*secrets.Service, error) {
		paths, err := root.requireProject()
		if err != nil {
			return nil, err
		}
		return secrets.NewService(paths, root.progress(), root.streams()), nil
	}

	var editForce bool
	edit := &cobra.Command{
		Use:   "edit",
		Short: "Edit encrypted secrets in place via SOPS ($EDITOR)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			envName := root.envName()
			// gh-style ordering: the gate runs first; precondition failures
			// (missing encrypted file or age key) surface as typed errors
			// from the service.
			ok, err := root.approve(secretsEditRisk(envName), editForce)
			if err != nil || !ok {
				return err
			}
			return svc.Edit(cmd.Context(), envName)
		},
	}
	addForceFlag(edit, &editForce, "skip the protected-environment confirmation")

	encrypt := &cobra.Command{
		Use:   "encrypt",
		Short: "Bootstrap a new environment's encrypted secrets file (create-only)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			return svc.Encrypt(cmd.Context(), root.envName())
		},
	}

	var decryptForce bool
	decrypt := &cobra.Command{
		Use:   "decrypt",
		Short: "Decrypt and display secrets using SOPS",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			envName := root.envName()
			ok, err := root.approve(secretsDecryptRisk(envName), decryptForce)
			if err != nil || !ok {
				return err
			}
			return svc.Decrypt(cmd.Context(), envName)
		},
	}
	addForceFlag(decrypt, &decryptForce, "skip the protected-environment confirmation")

	cmd.AddCommand(edit, encrypt, decrypt)
	return cmd
}
