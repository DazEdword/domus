package app

import (
	"context"
)

// ProvisionRun shows the plan (root-SSH prerequisite included, so "yes"
// is an informed yes), gates it, and runs Ansible.
func ProvisionRun(ctx context.Context, s *Session, target string, bootstrap, force bool) error {
	svc := s.ProvisionService()

	plan, err := svc.Plan(target, bootstrap)
	if err != nil {
		return err
	}

	s.UI.ShowProvisionPlan(plan)

	if !force {
		ok, err := s.UI.ConfirmYesNo("Proceed? [y/N] ")
		if err != nil {
			return err
		}
		if !ok {
			s.UI.Warn("Aborted.")
			return nil
		}
	}

	return svc.Run(ctx, target, bootstrap)
}
