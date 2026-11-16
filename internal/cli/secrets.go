package cli

import (
	"context"
	"fmt"

	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
	"github.com/spf13/cobra"
)

// performSecretsEdit gates and opens the SOPS editor — the shared body of
// `secrets edit` and of the walk's editor action, so the plaintext-exposure
// gate exists in exactly one place. completed=false reports a declined
// gate (approve has already said "Cancelled"): the command ends softly,
// the walk reads it as a human "no".
func performSecretsEdit(ctx context.Context, root *RootCommand, paths project.Paths, envName string, force bool) (completed bool, err error) {
	// gh-style ordering: the gate runs first; precondition failures
	// (missing encrypted file or age key) surface as typed errors
	// from the service.
	ok, err := root.approve(secretsEditRisk(envName), force)
	if err != nil || !ok {
		return false, err
	}
	return true, secrets.NewService(paths, root.progress(), root.streams()).Edit(ctx, envName)
}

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
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			_, err = performSecretsEdit(cmd.Context(), root, paths, root.envName(), editForce)
			return err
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
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			envName := root.envName()

			proj, err := root.config.Load(paths.ProjectFile)
			if err != nil {
				return err
			}
			depl, ok := proj.Environments[envName]
			if !ok {
				return fmt.Errorf("invalid environment: %s", envName)
			}

			// The audit lives in internal/env: this command, the onboarding
			// checklist row and the walk's edit loop are views of one
			// computation, so none of them can drift from the others.
			rep, err := env.NewAuditor(paths).Audit(cmd.Context(), &depl, envName)
			if err != nil {
				return err
			}

			rows := make([]ui.CheckRow, 0, len(rep.Findings))
			for _, f := range rep.Findings {
				row := ui.CheckRow{Status: ui.CheckDone, Label: f.Key, Detail: "set"}
				if !f.Set {
					row.Status = ui.CheckMissing
					row.Detail = "unset"
					if f.Purpose != "" {
						row.Detail = f.Purpose
					}
				}
				rows = append(rows, row)
			}
			root.render.Blank()
			root.render.Header(fmt.Sprintf("Secrets: %s — %d/%d required set", envName, rep.Required-len(rep.Open), rep.Required))
			root.render.Checklist(rows)

			if checkStrict && !rep.Complete() {
				return fmt.Errorf("%d required secret(s) unset for %s", len(rep.Open), envName)
			}
			return nil
		},
	}
	// Read-only by design: unlike decrypt, check never displays values,
	// so no protected-environment gate applies.
	check.Flags().BoolVar(&checkStrict, "strict", false, "exit non-zero when any required secret is unset")

	cmd.AddCommand(edit, encrypt, decrypt, check)
	return cmd
}
