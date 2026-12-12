package app

import (
	"context"
	"fmt"

	"github.com/dazedword/domus/internal/onboard"
)

// StatusOptions: strict turns open required stages into an error; fast
// skips remote deployment probes.
type StatusOptions struct {
	Strict bool
	Fast   bool
}

// Status derives the checklist fresh from files and probes and presents
// it; nothing is recorded, so the answer is true in any clone.
func Status(ctx context.Context, s *Session, opts StatusOptions) error {
	res := NewResolver(s, opts.Fast)
	// Validate before any probe: a typo'd -e is a hard error in every
	// surface.
	_, _ = res.LoadProject()
	if err := ValidateEnvSelection(s, res); err != nil {
		return err
	}
	rep := derive(ctx, s.UI, res)
	if s.EnvPinned {
		rep = rep.ForEnv(s.EnvName)
	}

	s.UI.Blank()
	if proj := res.Project(); proj != nil {
		s.UI.ShowStatusHeader(proj, s.EnvName)
	}
	s.UI.ShowChecklist(rep)

	if opts.Strict {
		failed := 0
		for _, row := range rep {
			if onboard.Failed(row) {
				failed++
			}
		}
		if failed > 0 {
			return fmt.Errorf("%d onboarding stage(s) incomplete", failed)
		}
	}
	return nil
}
