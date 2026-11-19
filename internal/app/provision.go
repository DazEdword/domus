package app

import (
	"context"
)

// ProvisionOptions: Bootstrap runs the root-SSH bootstrap extra-vars;
// Force skips the plan confirmation.
type ProvisionOptions struct {
	Bootstrap bool
	Force     bool
}

// ProvisionRun shows the plan (root-SSH prerequisite included, so "yes"
// is an informed yes), gates it, and runs Ansible.
func ProvisionRun(ctx context.Context, s *Session, target string, opts ProvisionOptions) error {
	svc := s.ProvisionService()

	plan, err := svc.Plan(target, opts.Bootstrap)
	if err != nil {
		return err
	}

	s.UI.ShowProvisionPlan(plan)

	if !opts.Force {
		ok, err := s.UI.ConfirmYesNo("Proceed? [y/N] ")
		if err != nil {
			return err
		}
		if !ok {
			s.UI.Warn("Aborted.")
			return nil
		}
	}

	return svc.Run(ctx, target, opts.Bootstrap)
}
