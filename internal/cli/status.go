package cli

import (
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/spf13/cobra"
)

func newStatusCommand(root *RootCommand) *cobra.Command {
	var strict, fast bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report onboarding progress, derived from the artifacts themselves",
		Long: "Where was I? One checklist row per onboarding stage — config, project,\n" +
			"generation (the deploy/ tree), and per environment keys, secrets,\n" +
			"deployment and first-startup bootstrap — computed\n" +
			"fresh on every run from files and probes. Nothing about progress is\n" +
			"recorded anywhere, so the answer is true in any clone, at any\n" +
			"interruption point, under any binary, and 'starting over' is just\n" +
			"re-running the idempotent command a row hints at. Rows read:\n" +
			"  done        the condition holds\n" +
			"  missing     it does not — run the hint\n" +
			"  blocked     an upstream stage is missing, so this check was skipped\n" +
			"  unverified  no verdict available (the probe failed or this build\n" +
			"              does not check it) — never an error, never a lie\n" +
			"--strict exits non-zero when a required stage is missing or blocked,\n" +
			"for scripts and CI; the informational user-config row never fails.\n" +
			"-e narrows the environment-scoped rows to one environment. --fast\n" +
			"skips remote deployment probes — each one dials the remote Docker\n" +
			"daemon over SSH; local listings are cheap and always run.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.projectPaths()
			if err != nil {
				return err
			}

			res := root.stageResolver(paths, fast)
			// Validate selection BEFORE any probe: a typo'd -e is a hard
			// error in every surface, and onboard.go's contract holds here
			// too — LoadProject reads project.yaml only, the probes belong
			// to the report the typo will never reach.
			_, _ = res.LoadProject()
			if err := root.validateEnvSelection(res); err != nil {
				return err
			}
			rep := res.Check(cmd.Context())
			if root.envExplicit() {
				rep = rep.ForEnv(root.envName())
			}

			root.render.Blank()
			if proj := res.Project(); proj != nil {
				if line := statusHeader(proj, root.envName()); line != "" {
					root.render.Header(line)
				}
			}
			renderChecklist(root.render, rep)

			if strict {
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
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "exit non-zero when a required stage is missing or blocked")
	cmd.Flags().BoolVar(&fast, "fast", false, "skip deployment probes for remote environments (local listings always run)")
	return cmd
}

// statusHeader summarizes the resolved project on one line: identity when
// project.yaml declares it, and the environment list with the environment
// the CLI would target for the next command (flag > activation > config >
// default) marked as active.
func statusHeader(proj *config.Project, active string) string {
	var parts []string
	b := proj.Shared.Branding
	switch {
	case b.ProjectName != "" && b.ProjectSlug != "":
		parts = append(parts, fmt.Sprintf("Project: %s (%s)", b.ProjectName, b.ProjectSlug))
	case b.ProjectName != "":
		parts = append(parts, "Project: "+b.ProjectName)
	}
	names := proj.SortedEnvironmentNames()
	if len(names) > 0 {
		line := "envs: " + strings.Join(names, ", ")
		for _, n := range names {
			if n == active {
				line += " — active: " + active
				break
			}
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " — ")
}
