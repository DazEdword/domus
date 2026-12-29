package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/secrets"
)

// SecretsEdit gates and opens the SOPS editor — `secrets edit`'s body and
// the walk's editor action, so the plaintext-exposure gate exists in
// exactly one place. completed=false is a declined gate, not an error.
func SecretsEdit(ctx context.Context, s *Session, envName string, force bool) (completed bool, err error) {
	// Gate first; precondition failures surface as typed service errors.
	ok, err := s.Approve(SecretsEditRisk(envName), force)
	if err != nil || !ok {
		return false, err
	}
	return true, s.SecretsService().Edit(ctx, envName)
}

// SecretsDecrypt prints the vault behind the plaintext-exposure gate.
func SecretsDecrypt(ctx context.Context, s *Session, envName string, force bool) error {
	ok, err := s.Approve(SecretsDecryptRisk(envName), force)
	if err != nil || !ok {
		return err
	}
	return s.SecretsService().Decrypt(ctx, envName)
}

// SecretsCheck presents the vault audit — never a value. The audit lives
// in internal/env, so this command, the checklist row and the walk's edit
// loop can never drift from each other.
func SecretsCheck(ctx context.Context, s *Session, envName string, strict bool) error {
	proj, err := s.ConfigService().Load(s.Paths.ProjectFile)
	if err != nil {
		return err
	}
	depl, ok := proj.Environments[envName]
	if !ok {
		return config.ErrEnvNotInProject(envName)
	}

	rep, err := env.NewAuditor(s.Paths).Audit(ctx, &depl, envName)
	if err != nil {
		return err
	}

	s.UI.ShowSecretsAudit(envName, rep)

	if strict && !rep.Complete() {
		return fmt.Errorf("%d required secret(s) unset for %s", len(rep.Open), envName)
	}
	return nil
}

// SecretsFill completes one env's vault in place: it names the missing
// required secrets, mints the ones the schema owns, and seals them with
// sops --set — never touching a value that is already there. No plaintext
// gate: nothing is ever displayed.
func SecretsFill(ctx context.Context, s *Session, envName string) error {
	svc := s.SecretsService()
	plan, err := svc.PlanFill(ctx, envName)
	if err != nil {
		return err
	}
	if err := svc.ApplyFill(ctx, plan); err != nil {
		return err
	}
	reportFill(s, plan)
	return nil
}

// reportFill presents what a fill sealed and what it left to the operator;
// shared with upgrade's offer so the two can never disagree.
func reportFill(s *Session, plan *secrets.FillPlan) {
	if len(plan.Sealed) == 0 {
		s.UI.Success("secrets fill " + plan.Env + ": nothing missing — every mintable secret is already set")
	} else {
		s.UI.Success(fmt.Sprintf("Sealed %d missing secret(s) for %s: %s",
			len(plan.Sealed), plan.Env, strings.Join(plan.Sealed, ", ")))
	}
	if len(plan.AwaitingInput) > 0 {
		s.UI.Note(fmt.Sprintf("%d operator secret(s) still unset for %s (%s) — domus secrets edit -e %s",
			len(plan.AwaitingInput), plan.Env, strings.Join(plan.AwaitingInput, ", "), plan.Env))
	}
}

type BackupOptions struct {
	All   bool
	Out   string
	Force bool
}

// Backup is the `secrets backup` performer: plan the bundle, pass the
// plaintext gate, execute, present. Everything that touches the vault,
// the audit or the filesystem lives on secrets.Service behind its seams.
func Backup(ctx context.Context, s *Session, envName string, opts secrets.BackupOptions) error {
	svc := s.SecretsService()

	plan, err := svc.PlanBackup(envName, opts)
	if err != nil {
		return err
	}

	ok, err := s.Approve(BackupRisk(plan.Envs, plan.Path, plan.Streamed), opts.Force)
	if err != nil || !ok {
		return err
	}

	res, err := svc.Backup(ctx, plan)
	if err != nil {
		return err
	}
	s.UI.ShowSecretsBackup(res)
	return nil
}
