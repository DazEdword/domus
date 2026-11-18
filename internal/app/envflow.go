package app

import (
	"fmt"

	"github.com/dazedword/domus/internal/render"
)

// EnvGenerateOptions: All/Check select scope and mode; Force overwrites
// local edits, Adopt pins them as the new baseline.
type EnvGenerateOptions struct {
	All   bool
	Check bool
	Force bool
	Adopt bool
}

// EnvGenerate renders deploy/ from project.yaml and the payload — this is
// the only writer. Check reports drift without writing and fails on it.
func EnvGenerate(s *Session, opts EnvGenerateOptions) error {
	if opts.Force && opts.Adopt {
		return fmt.Errorf("--force and --adopt are mutually exclusive: overwrite the edits or keep them, not both")
	}
	svc := s.RenderService()

	if opts.Check {
		envs := []string{s.EnvName}
		if opts.All {
			envs = nil
		}
		drift, err := svc.Check(envs)
		for _, d := range drift {
			s.UI.Warn(d.Message())
		}
		if err != nil {
			return err
		}
		s.UI.Success("All generated files are up to date")
		return nil
	}

	apply := render.ApplyOptions{Force: opts.Force, Adopt: opts.Adopt}
	if opts.All {
		res, err := svc.GenerateAll(apply)
		if err != nil {
			return err
		}
		s.UI.ShowConflicts(res.Conflicts)
		return nil
	}
	res, err := svc.Generate(s.EnvName, apply)
	if err != nil {
		return err
	}
	s.UI.ShowConflicts(res.Conflicts)
	return nil
}

// GenerateTree rebuilds the whole tree for the walk's Generation stage:
// conflicts keep files stale, and the walk's checklist shows the drift
// instead of this nagging about it.
func GenerateTree(s *Session) error {
	res, err := s.RenderService().GenerateAll(render.ApplyOptions{})
	if err != nil {
		return err
	}
	if len(res.Conflicts) > 0 {
		s.UI.Warn(fmt.Sprintf("%d file(s) conflicted — 'domus upgrade' resolves them.", len(res.Conflicts)))
	}
	return nil
}
