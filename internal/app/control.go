package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/control"
)

// ControlCheck verifies the control node against the project's mise.toml,
// renders the verdict, and reports the exit-code truth: errors fail,
// warnings pass.
func ControlCheck(ctx context.Context, s *Session) error {
	rep := s.ControlService().Check(ctx)
	s.UI.ShowControlReport(rep)
	if rep.HasErrors() {
		return fmt.Errorf("control node incomplete — %s",
			firstErrorSummary(rep))
	}
	return nil
}

// ControlInstall prepares the control node: it checks first (inside the
// service), installs what the manifest requests, and closes with the
// re-verified report either way. A missing mise stops the run with the
// bootstrap guidance — domus never pipes an installer into a shell.
func ControlInstall(ctx context.Context, s *Session, force bool) error {
	svc := s.ControlService()
	var steps []string
	err := svc.Install(ctx, control.InstallOptions{Force: force}, func(line string) {
		steps = append(steps, line)
		s.UI.Success(line)
	})
	rep := svc.Check(ctx)
	s.UI.ShowControlReport(rep)
	if errors.Is(err, control.ErrMiseMissing) {
		s.UI.Blank()
		s.UI.Warn("domus control install does not bootstrap mise itself — " +
			"install it once per machine, then run this again.")
	}
	if err != nil {
		return err
	}
	s.UI.Blank()
	s.UI.Success("Control node ready for this project.")
	return nil
}

// ControlUninstall removes the mise installations the project pins —
// per-host undo of control install, never system packages, never the
// generated mise.toml. The confirmation runs inside the service, on the
// session's UI.
func ControlUninstall(ctx context.Context, s *Session) error {
	svc := s.ControlService()
	err := svc.Uninstall(ctx, func(line string) { s.UI.Success(line) })
	if err != nil {
		return err
	}
	rep := svc.Check(ctx)
	s.UI.ShowControlReport(rep)
	s.UI.Note("mise.toml stays in the project (generated, tracked): 'domus control install' re-realizes the toolchain.")
	return nil
}

// firstErrorSummary names the error rows briefly, for the command error.
func firstErrorSummary(rep control.Report) string {
	out := ""
	for _, r := range rep.Rows {
		if !r.Status.IsError() {
			continue
		}
		if out != "" {
			out += ";\n"
		}
		out += r.Tool + " " + r.Status.String()
	}
	return out
}
