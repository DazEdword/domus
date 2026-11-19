package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newSecretsCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("secrets", "Manage environment secrets (SOPS + age)")

	session := func() (*app.Session, error) {
		paths, err := root.requireProject()
		if err != nil {
			return nil, err
		}
		return root.session(paths), nil
	}

	var editForce bool
	edit := &cobra.Command{
		Use:   "edit",
		Short: "Edit encrypted secrets in place via SOPS ($EDITOR)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			_, err = app.SecretsEdit(cmd.Context(), sess, root.envName(), editForce)
			return err
		},
	}
	addForceFlag(edit, &editForce, "skip the protected-environment confirmation")

	encrypt := &cobra.Command{
		Use:   "encrypt",
		Short: "Bootstrap a new environment's encrypted secrets file (create-only)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return sess.SecretsService().Encrypt(cmd.Context(), root.envName())
		},
	}

	var decryptForce bool
	decrypt := &cobra.Command{
		Use:   "decrypt",
		Short: "Decrypt and display secrets using SOPS",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return app.SecretsDecrypt(cmd.Context(), sess, root.envName(), decryptForce)
		},
	}
	addForceFlag(decrypt, &decryptForce, "skip the protected-environment confirmation")

	var checkStrict bool
	check := &cobra.Command{
		Use:   "check",
		Short: "Audit which required secrets are set (read-only; never prints values)",
		Long: "Decrypts the vault in memory and judges every secret the resolved\n" +
			"project.yaml requires for this environment. Requiredness is derived, not\n" +
			"hardcoded: DESEC_TOKEN only with caddy_desec on, SMTP_PASSWORD only for a\n" +
			"real SMTP relay (Mailpit environments need none), B2 credentials only for\n" +
			"a b2:// restic repository — everything else is always required. Unset\n" +
			"rows carry the guidance for where to mint the credential. Nothing is\n" +
			"written and no value is ever displayed: SOPS stays the only writer\n" +
			"('domus secrets edit'). --strict exits non-zero when any required secret\n" +
			"is unset. This is the same computation the onboarding checklist's\n" +
			"secrets row derives from.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			// Read-only: no gate applies because no value is displayed.
			return app.SecretsCheck(cmd.Context(), sess, root.envName(), checkStrict)
		},
	}
	check.Flags().BoolVar(&checkStrict, "strict", false, "exit non-zero when any required secret is unset")

	cmd.AddCommand(edit, encrypt, decrypt, check)
	return cmd
}
