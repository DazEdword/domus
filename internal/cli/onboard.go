package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
	"github.com/spf13/cobra"
)

func newOnboardCommand(root *RootCommand) *cobra.Command {
	var stageFlag, fromFlag string
	var yes, skipDeploy bool

	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "Walk the project's remaining onboarding stages, one confirmation each",
		Long: "The guided path from empty directory to running stack. onboard shows\n" +
			"the derived checklist, then offers each open stage — wizard for\n" +
			"project.yaml when it is missing, env generate, deploy setup, the\n" +
			"secrets check→edit→re-audit loop, and deploy up — one confirmation\n" +
			"each. Nothing here is recorded: progress is derived from files and\n" +
			"probes on every pass, so interruption, resume, and 'start over'\n" +
			"are all just walking again. Skips (n), skip-rest (s), and quit (q)\n" +
			"end with the same honest checklist. --yes accepts the walk's offers\n" +
			"but never a risk gate: protected environments still confirm\n" +
			"explicitly, and secrets stay hands-on — the editor opens only when\n" +
			"a human asked for it. --stage runs exactly one stage; --from starts\n" +
			"the walk at one; --skip-deploy stops before deploy up. Without an\n" +
			"interactive terminal onboard degrades to the checklist with\n" +
			"per-row commands — the scripted path is every stage's own verb.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Like init, onboard may run BEFORE a project marker exists:
			// the walk itself creates it.
			paths, err := root.initPaths()
			if err != nil {
				return err
			}

			// Validate selection and flags BEFORE the interactivity gate:
			// a typo is a hard error in both modes, and the scripted
			// checklist path honors -e too.
			res := root.stageResolver(paths, false)
			_ = res.Check(cmd.Context()) // prime the memoized project
			if root.envExplicit() {
				if proj := res.Project(); proj != nil {
					if sel := root.envName(); proj.Environments[sel].Name == "" {
						return fmt.Errorf("invalid environment: %s", sel)
					}
				}
			}
			walkOpts, err := sequenceOptions(stageFlag, fromFlag, yes, root)
			if err != nil {
				return err
			}

			if !root.wizardAvailable(root.wizardOptions()) {
				root.render.Warn("onboard needs an interactive terminal — showing the checklist instead.")
				rep := root.stageResolver(paths, true).Check(cmd.Context())
				if root.envExplicit() {
					rep = rep.ForEnv(root.envName())
				}
				root.render.Blank()
				renderChecklist(root.render, rep)
				root.render.Blank()
				root.render.Note("Each open row lists the command that completes it; domus onboard walks them when you have a TTY.")
				return nil
			}

			deps := onboard.Deps{
				Shell: walkShell{render: root.render},
				// --skip-deploy is registration, not sequencer policy:
				// the walk simply cannot run the deploy-side stages.
				Runner:   stageRunner{root: root, paths: paths}.runner(skipDeploy),
				Resolver: res,
			}
			return onboard.Sequence(cmd.Context(), deps, walkOpts)
		},
	}

	cmd.Flags().StringVar(&stageFlag, "stage", "", "run exactly one stage and exit (one of: "+strings.Join(stageIDs(), "|")+")")
	cmd.Flags().StringVar(&fromFlag, "from", "", "start the walk at this stage, leaving earlier ones alone")
	cmd.Flags().BoolVar(&yes, "yes", false, "accept every stage offer (risk gates and editors stay interactive)")
	cmd.Flags().BoolVar(&skipDeploy, "skip-deploy", false, "stop before the deployment stage")
	return cmd
}

// stageIDs lists the walk's vocabulary from the stage table itself — the
// flag help can never drift from what the sequencer accepts.
func stageIDs() []string {
	out := make([]string, 0, len(onboard.Order()))
	for _, id := range onboard.Order() {
		out = append(out, string(id))
	}
	return out
}

// sequenceOptions validates and translates the flags into the walker's
// vocabulary. Unknown stage names fail at the door, listing the truth.
func sequenceOptions(stageFlag, fromFlag string, yes bool, root *RootCommand) (onboard.SequenceOptions, error) {
	opts := onboard.SequenceOptions{Yes: yes}
	if root.envExplicit() {
		opts.Envs = []string{root.envName()}
	}
	if stageFlag != "" {
		if !onboard.Valid(stageFlag) {
			return opts, fmt.Errorf("unknown stage %q — stages are: %v", stageFlag, onboard.Order())
		}
		opts.Only = onboard.ID(stageFlag)
	}
	if fromFlag != "" {
		if !onboard.Valid(fromFlag) {
			return opts, fmt.Errorf("unknown stage %q — stages are: %v", fromFlag, onboard.Order())
		}
		opts.From = onboard.ID(fromFlag)
	}
	return opts, nil
}

// walkShell adapts the ui.Renderer to the sequencer's presentation
// contract.
type walkShell struct {
	render ui.Renderer
}

func (s walkShell) Show(rep onboard.Report) {
	s.render.Blank()
	renderChecklist(s.render, rep)
}

func (s walkShell) Note(text string) {
	s.render.Note(text)
}

func (s walkShell) Prompt(prompt string, choices ...onboard.Choice) (string, error) {
	uiChoices := make([]ui.Choice, 0, len(choices))
	for _, c := range choices {
		uiChoices = append(uiChoices, ui.Choice{Key: c.Key, Default: c.Default})
	}
	c, err := s.render.Choose(prompt, uiChoices...)
	if err != nil {
		return "", err
	}
	return c.Key, nil
}

// stageRunner executes each stage through the SAME services (and the
// SAME risk gates) the individual commands use — the walk is a
// conductor, never a bypass.
type stageRunner struct {
	root  *RootCommand
	paths project.Paths
}

// runner registers this walk's completing actions. --skip-deploy simply
// leaves the deploy-side stages out: an unregistered stage is never
// offered, only reported.
func (a stageRunner) runner(skipDeploy bool) onboard.Runner {
	r := onboard.Runner{
		onboard.Project:    a.Wizard,
		onboard.Generation: a.Generate,
		onboard.Keys:       a.Scaffold,
		onboard.Secrets:    a.EditSecrets,
	}
	if !skipDeploy {
		r[onboard.Deployment] = a.Deploy
		r[onboard.Bootstrap] = a.Bootstrap
	}
	return r
}

func (a stageRunner) Wizard(ctx context.Context, _ string) error {
	_, err := runInitWizard(ctx, a.root, a.paths)
	if errors.Is(err, forms.ErrAborted) {
		return onboard.ErrDeclined
	}
	return err
}

func (a stageRunner) Generate(_ context.Context, _ string) error {
	svc := render.NewService(a.paths, a.root.progress())
	res, err := svc.GenerateAll(render.ApplyOptions{})
	if err != nil {
		return err
	}
	if len(res.Conflicts) > 0 {
		// Honest partial success: conflicts keep files stale; the walk's
		// final checklist shows the remaining drift instead of nagging.
		a.root.render.Warn(fmt.Sprintf("%d file(s) conflicted — 'domus upgrade' resolves them.", len(res.Conflicts)))
	}
	return nil
}

func (a stageRunner) Scaffold(ctx context.Context, envName string) error {
	// Services are built from the WALK's resolved paths — the same root
	// every row was derived from, never a re-discovery from cwd.
	svc := deploy.NewSetupService(a.paths, a.root.progress(), a.root.streams())
	_, err := svc.Setup(ctx, envName)
	return err
}

func (a stageRunner) EditSecrets(ctx context.Context, envName string) error {
	// The plaintext-exposure gate runs for every editor launch — walk
	// offers, --yes, everything included.
	ok, err := a.root.approve(secretsEditRisk(envName), false)
	if err != nil || !ok {
		return onboard.ErrDeclined
	}
	svc := secrets.NewService(a.paths, a.root.progress(), a.root.streams())
	return svc.Edit(ctx, envName)
}

func (a stageRunner) Deploy(ctx context.Context, envName string) error {
	svc := deploy.NewService(a.paths, a.root.progress(), a.root.streams())
	svc.PreferLocal = a.root.cfg.GetBool("local")
	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return err
	}
	// The orchestrator never bypasses approve(): even under --yes, a
	// protected environment confirms this run explicitly.
	ok, err := a.root.approve(upRisk(envName, cfg, deploy.UsesRemote(cfg, svc.PreferLocal)), false)
	if err != nil {
		return err
	}
	if !ok {
		return onboard.ErrDeclined
	}
	res, err := svc.Up(ctx, envName, true)
	if err != nil {
		return err
	}
	RenderDeployOutcome(a.root.render, res)
	return nil
}

// Bootstrap walks through the first-startup checklist: same table as
// `domus deploy bootstrap`, same gate, same honest Phase 0 answer.
func (a stageRunner) Bootstrap(ctx context.Context, envName string) error {
	automatable, _, err := renderBootstrapTable(ctx, a.root.render, envName, "")
	if err != nil {
		return err
	}
	if declined := bootstrapPhase0(a.root.render, automatable); declined != nil {
		return declined
	}
	return bootstrapGateAndRun(ctx, a.root, envName)
}
