package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/ui"
)

// renderBootstrapTable prints the step registry — STATE, STEP,
// GUIDANCE. `domus deploy bootstrap` and the onboarding walk share this
// one renderer: the table layout exists in exactly one place.
// stepID narrows to a single step ("" = all). Returns the registry's
// automatable count and how many rows matched the filter.
func renderBootstrapTable(ctx context.Context, r ui.Renderer, envName, stepID string) (automatable, matched int, err error) {
	registered := deploy.Steps()
	for _, s := range registered {
		if s.Auto {
			automatable++
		}
	}

	var shown []deploy.Step
	for _, s := range registered {
		if stepID != "" && s.ID != stepID {
			continue
		}
		shown = append(shown, s)
	}
	if stepID != "" && len(shown) == 0 {
		return automatable, 0, fmt.Errorf("unknown bootstrap step %q — see 'domus deploy bootstrap --check -e %s'", stepID, envName)
	}

	r.Blank()
	r.Header(fmt.Sprintf("Bootstrap: %s — %d first-startup steps (%d automatable in this build)",
		envName, len(registered), automatable))

	rows := make([][]string, 0, len(shown))
	for _, s := range shown {
		// Phase 0: no probe exists, so classification cannot fail;
		// StepDeps will carry access URLs and the vault once probes land.
		status, err := s.Status(ctx, deploy.StepDeps{EnvName: envName})
		if err != nil {
			r.Warn(fmt.Sprintf("%s: probe failed — %v", s.ID, err))
			continue
		}
		rows = append(rows, []string{status.String(), s.Service + "/" + s.ID + " — " + s.Title, s.Guidance})
	}
	r.Table(ui.Table{
		Headers:   []string{"STATE", "STEP", "GUIDANCE"},
		Rows:      rows,
		StatusCol: 0,
	})
	return automatable, len(shown), nil
}

// bootstrapRisk: app-state automation mutates the live stack, so
// protected environments confirm it exactly like deploy verbs do.
func bootstrapRisk(envName string) risk {
	return protectedRisk(envName, &config.Deployment{Name: envName},
		"deploy bootstrap", "first-startup automation steps run against the live stack")
}

// bootstrapGateAndRun is the shared tail of command and walk: risk gate,
// then execution. runBootstrap is the deliberate not-yet-wired seam —
// reaching it means a step flipped Auto before its runner existed,
// and domus will not pretend otherwise.
func bootstrapGateAndRun(ctx context.Context, root *RootCommand, envName string) error {
	ok, err := root.approve(bootstrapRisk(envName), false)
	if err != nil {
		return err
	}
	if !ok {
		return onboard.ErrDeclined
	}
	return runBootstrap(ctx, root, envName)
}

func runBootstrap(_ context.Context, _ *RootCommand, _ string) error {
	return errors.New("no bootstrap step runners are wired yet — flip Auto only alongside its Done/Run implementation")
}

// bootstrapPhase0 lets stageRunner report the honest Phase 0 outcome:
// table shown, nothing runnable, walk row stays unverified by design.
func bootstrapPhase0(r ui.Renderer, automatable int) error {
	if automatable > 0 {
		return nil
	}
	r.Note("No steps are automatable yet — the table above is the checklist.")
	return onboard.ErrDeclined
}
