package cli

import (
	"os"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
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

	var backupAll, backupForce bool
	var backupOut string
	backup := &cobra.Command{
		Use:   "backup",
		Short: "Bundle the out-of-band secrets (age keys, vault copies, backup credentials) for safekeeping",
		Long: "Assembles everything that must survive the machine: every in-scope\n" +
			"environment's age identity (.sops/<env>/keys.txt), an offline copy of its\n" +
			"encrypted vault, the .sops.yaml recipient map, and the backup credentials\n" +
			"(RESTIC_PASSWORD, B2_ACCOUNT_ID, B2_ACCOUNT_KEY) that exist nowhere else.\n" +
			"The tarball lands in $XDG_DATA_HOME/domus/backups by default — never\n" +
			"inside the repository — and stays PLAINTEXT on purpose: the command prints\n" +
			"the encrypt-to-your-personal-key, store-in-two-places, verify and destroy\n" +
			"routine rather than pretending to own it. Pipe it straight into age with\n" +
			"-o - so nothing touches disk. Missing artifacts warn and are skipped\n" +
			"(the 'secrets check' audit judges requiredness), so a half-bootstrapped\n" +
			"environment still gets whatever rescue exists.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			if backupOut == "-" {
				// The tarball owns stdout: reroute the human surface to
				// stderr so the pipe receives nothing but bundle bytes.
				render := ui.New(root.uiSettings(), os.Stderr, root.in)
				if i, ok := render.(ui.Interruptible); ok {
					i.WithContext(cmd.Context())
				}
				sess.UI = terminalUI{render: render}
			}
			return app.Backup(cmd.Context(), sess, root.envName(), secrets.BackupOptions{
				All: backupAll, Out: backupOut, Force: backupForce,
			})
		},
	}
	backup.Flags().BoolVar(&backupAll, "all", false, "bundle every environment defined in project.yaml")
	backup.Flags().StringVarP(&backupOut, "out", "o", "",
		"destination directory (default $XDG_DATA_HOME/domus/backups); '-' streams the tarball to stdout")
	addForceFlag(backup, &backupForce, "skip the protected-environment confirmation and the inside-repo refusal")

	cmd.AddCommand(edit, encrypt, decrypt, check, backup)
	return cmd
}
