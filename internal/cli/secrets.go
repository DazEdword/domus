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
		Short: "Edit encrypted secrets in place via SOPS",
		Long: `Opens the decrypted vault in $VISUAL (then $EDITOR, falling back to
vi) via SOPS and re-encrypts on save. GUI editors that return immediately
(VS Code, Sublime, gedit, ...) must carry their wait flag e.g. set
EDITOR="code --wait" otherwise sops sees an untouched temp file and the
edits are lost. Quitting the editor without changes exits cleanly.`,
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
		Long: `Decrypts the vault in memory and judges every secret the resolved
project.yaml requires for this environment. Requiredness is derived, not
hardcoded: DESEC_TOKEN only with caddy_desec on, SMTP_PASSWORD only for a
real SMTP relay (Mailpit environments need none), B2 credentials only for
a b2:// restic repository — everything else is always required. Unset
rows carry the guidance for where to mint the credential. Nothing is
written and no value is ever displayed: SOPS stays the only writer
('domus secrets edit'). --strict exits non-zero when any required secret
is unset. This is the same computation the onboarding checklist's
secrets row derives from.`,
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

	fill := &cobra.Command{
		Use:   "fill",
		Short: "Mint and seal the required secrets missing in this vault (never touches existing values)",
		Long: `Completes an existing vault the way 'deploy setup' seeds a new one:
decrypts in memory, diffs against the requirements table, and seals every
missing mintable secret with a fresh generated value — via sops --set, so
the vault keeps its full recipient set and every already-set value stays
byte-identical. Operator credentials (SMTP passwords, deSEC tokens, B2
keys) are never invented: they are named for 'domus secrets edit'.
Idempotent. Use it after 'domus upgrade' bundles a new service, which extends both the requirements table
and the vault.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return app.SecretsFill(cmd.Context(), sess, root.envName())
		},
	}

	var backupAll, backupForce bool
	var backupOut string
	backup := &cobra.Command{
		Use:   "backup",
		Short: "Bundle the deployment secrets (age keys, vault copies, backup credentials) for safekeeping",
		Long: `Assembles a backup archive containing the deployment secrets (per env or all envs).
The tarball destination is ~/.config/domus/backups by default (macOS:
~/Library/Application Support/domus/backups), and taken as plaintext.
`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			if backupOut == "-" {
				// The tarball owns stdout: reroute the human surface to
				// stderr so the pipe receives nothing but bundle bytes.
				render := ui.New(root.uiSettings(), os.Stderr, root.in, root.colorEnv)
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
		"destination directory (default ~/.config/domus/backups); '-' streams the tarball to stdout")
	addForceFlag(backup, &backupForce, "skip the protected-environment confirmation and the inside-repo refusal")

	cmd.AddCommand(edit, encrypt, decrypt, check, fill, backup)
	return cmd
}
