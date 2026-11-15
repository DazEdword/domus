package onboard

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/stages"
)

// The sequencer: `domus onboard` walks the derived stage checklist and
// runs the open stages one confirmation each. It is pure choreography —
// all execution goes through the Runner (the CLI wires it to the real
// services), all human contact through the Shell (the CLI wires it to
// the ui.Renderer). That split is what keeps internal/onboard free of
// the presentation layer (depguard) and free of the deploy/secrets/render
// imports: the walker decides WHEN things run; only the seams decide HOW.
//
// Everything resumable falls out of the model for free: the walk's
// starting state is a fresh stages.Check, so "start over" and "pick up
// where I left off" are the same act, never a mode.

// ErrDeclined reports a human "no" — a risk gate that declined, an
// interrupted wizard, an editor offer skipped. It ends one stage's turn,
// never the walk: the stage is marked tried and the checklist stays
// honest about what remains.
var ErrDeclined = errors.New("declined")

// Choice mirrors ui.Choice without importing the presentation layer:
// a match token plus which answer Enter takes.
type Choice struct {
	Key     string
	Default bool
}

// Shell is the human interface of the walk, as implemented by the CLI.
// Prompt returns ErrNoInput (or an error) when there is no interactive
// input — the walk then ends, softly, exactly as if the user quit.
type Shell interface {
	// Show renders the current checklist.
	Show(rep stages.Report)
	// Prompt asks one question and returns the chosen Key.
	Prompt(prompt string, choices ...Choice) (string, error)
	// Note writes a single line of walk commentary.
	Note(text string)
}

// Runner executes the completing action of each stage. Idempotency of
// the underlying commands is the contract that makes re-walking safe.
type Runner interface {
	// Wizard runs the project.yaml form (stage project).
	Wizard(ctx context.Context) error
	// Generate renders the deploy/ tree (stage generation).
	Generate(ctx context.Context) error
	// Scaffold prepares one environment's keys and vault (stage keys).
	Scaffold(ctx context.Context, envName string) error
	// EditSecrets opens the SOPS editor for one environment.
	EditSecrets(ctx context.Context, envName string) error
	// Deploy brings one environment's stack up. It carries its own
	// protected-environment gate: --yes accepts the walk's OFFERS and
	// never swallows a RISK gate — those are different confirmations.
	Deploy(ctx context.Context, envName string) error
	// Bootstrap runs the automatable open first-startup steps and
	// renders the rest as the guidance table. Phase 0: the table.
	Bootstrap(ctx context.Context, envName string) error
}

type Deps struct {
	Shell    Shell
	Runner   Runner
	Resolver *stages.Resolver
}

// SequenceOptions maps 1:1 onto the CLI flags of `domus onboard`.
type SequenceOptions struct {
	// Only names a single stage to run and exit (--stage).
	Only stages.ID
	// From starts the walk at a stage, skipping anything earlier (--from).
	From stages.ID
	// Envs restricts environment-scoped stages (-e). Empty: all.
	Envs []string
	// Yes accepts every offer. Risk gates stay interactive regardless.
	Yes bool
	// SkipDeploy stops the walk before the deployment stage.
	SkipDeploy bool
}

// Sequence walks the checklist. It returns nil for every human outcome
// (finished, skipped, declined, out of input, interrupted-by-answer);
// errors surface only for real faults. The final checklist renders on
// every exit path — that is the walk's receipt.
func Sequence(ctx context.Context, deps Deps, opts SequenceOptions) error {
	w := &walker{deps: deps, opts: opts, tried: map[string]bool{}}
	if err := w.run(ctx); err != nil {
		w.deps.Shell.Show(w.deps.Resolver.Check(ctx))
		return err
	}
	w.deps.Shell.Show(w.deps.Resolver.Check(ctx))
	return nil
}

type walker struct {
	deps  Deps
	opts  SequenceOptions
	tried map[string]bool // "stage/env" rows already offered or attempted
}

func rowKey(res stages.Result) string { return string(res.Stage) + "/" + res.Env }

var fromIndex = func() map[stages.ID]int {
	m := map[stages.ID]int{}
	for i, id := range stages.Order() {
		m[id] = i
	}
	return m
}()

// runnable are the stages this build's Runner can complete. Bootstrap is
// absent on purpose: its registry lands with the bootstrap increment;
// until then the row is never offered, only reported.
func (w *walker) runnable(id stages.ID) bool {
	switch id {
	case stages.Project, stages.Generation, stages.Keys, stages.Secrets:
		return true
	case stages.Deployment, stages.Bootstrap:
		return !w.opts.SkipDeploy
	}
	return false
}

func (w *walker) visible(res stages.Result) bool {
	if w.opts.Only != "" {
		return res.Stage == w.opts.Only
	}
	// --from hides everything BEFORE the named stage. No exception list:
	// unrunnable stages (config) are never offered anyway, and project
	// honouring --from is the point of the flag.
	if fromIndex[res.Stage] < fromIndex[w.opts.From] {
		return false
	}
	if res.Env != "" && len(w.opts.Envs) > 0 {
		found := false
		for _, e := range w.opts.Envs {
			if e == res.Env {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (w *walker) run(ctx context.Context) error {
	if w.opts.Only == "" {
		// Open by showing where we are; the checklist is the walk's map.
		w.deps.Shell.Show(w.deps.Resolver.Check(ctx))
	}
	if w.opts.Only != "" {
		return w.runOnly(ctx)
	}

	for {
		rep := w.deps.Resolver.Check(ctx)
		next, ok := w.firstOpen(rep)
		if !ok {
			return nil
		}

		decision, err := w.offer(next)
		if err != nil {
			// No input (EOF), Ctrl+C, or a broken shell all end the walk
			// the same way a quit answer would — softly, receipt included.
			return nil
		}
		switch decision {
		case "n":
			w.tried[rowKey(next)] = true
			continue
		case "s":
			w.note("Rest of the walk skipped — the checklist shows what is left.")
			return nil
		case "q":
			return nil
		}

		if err := w.execute(ctx, next); err != nil && !errors.Is(err, ErrDeclined) {
			// Hard faults end the walk; declines and skipped rows just
			// mark it tried and move on.
			return err
		}
		w.tried[rowKey(next)] = true
	}
}

// runOnly executes exactly one stage everywhere it is open (--stage).
// No offers: naming the stage IS the confirmation; risk gates still run.
func (w *walker) runOnly(ctx context.Context) error {
	rep := w.deps.Resolver.Check(ctx)
	var open []stages.Result
	var seen *stages.Result
	for _, res := range rep {
		if res.Stage != w.opts.Only || !w.visible(res) {
			continue
		}
		row := res
		seen = &row
		if res.Status == stages.Missing {
			open = append(open, res)
		}
	}
	if seen == nil {
		w.note(fmt.Sprintf("Nothing to report for stage %s under this selection.", w.opts.Only))
		return nil
	}
	if len(open) == 0 {
		w.note(stageStateNote(*seen))
		return nil
	}
	for _, res := range open {
		if !w.runnable(res.Stage) {
			w.note(fmt.Sprintf("Stage %s has no completing action in this build.", res.Stage))
			return nil
		}
		if err := w.execute(ctx, res); err != nil && !errors.Is(err, ErrDeclined) {
			return err
		}
		w.tried[rowKey(res)] = true
	}
	return nil
}

func stageStateNote(res stages.Result) string {
	switch res.Status {
	case stages.Done:
		return "Stage " + string(res.Stage) + " is already complete."
	case stages.Blocked:
		return "Stage " + string(res.Stage) + " cannot run yet — " + res.Detail + "."
	default:
		return "Stage " + string(res.Stage) + " is not open: " + res.Detail + "."
	}
}

// firstOpen finds the first checklist row the walk should offer. The
// report's own order (env-major after the project rows) is the walk's
// order: finish one environment before starting the next.
func (w *walker) firstOpen(rep stages.Report) (stages.Result, bool) {
	for _, res := range rep {
		if res.Status != stages.Missing || !w.runnable(res.Stage) || !w.visible(res) || w.tried[rowKey(res)] {
			continue
		}
		return res, true
	}
	return stages.Result{}, false
}

// stageChoices: y runs the stage, n skips this row, s stops the walk
// (the receipt still lists what remains), q ends now.
var stageChoices = []Choice{
	{Key: "y", Default: true},
	{Key: "n"},
	{Key: "s"},
	{Key: "q"},
}

func (w *walker) offer(res stages.Result) (string, error) {
	if w.opts.Yes {
		return "y", nil
	}
	where := string(res.Stage)
	if res.Env != "" {
		where += " for " + res.Env
	}
	return w.deps.Shell.Prompt(where+" — "+res.Detail+". Run now?", stageChoices...)
}

// execute runs the stage's completing action, reporting through notes.
// ErrDeclined means a human said no somewhere in the chain (wizard
// abort, risk gate, editor skip): the walk continues, the row is tried.
func (w *walker) execute(ctx context.Context, res stages.Result) error {
	var err error
	switch res.Stage {
	case stages.Project:
		err = w.deps.Runner.Wizard(ctx)
		if err == nil {
			// The wizard rewrote the source of truth: every memoized
			// read — environment lists included — must go.
			w.deps.Resolver.Invalidate()
		}
	case stages.Generation:
		err = w.deps.Runner.Generate(ctx)
	case stages.Keys:
		err = w.deps.Runner.Scaffold(ctx, res.Env)
	case stages.Secrets:
		err = w.secretsLoop(ctx, res.Env)
	case stages.Deployment:
		err = w.deps.Runner.Deploy(ctx, res.Env)
		// Nothing to invalidate: deployment state is never memoized —
		// the next Check re-dials, which is exactly the point.
	case stages.Bootstrap:
		// The offer machinery here is deliberately generic: once any
		// registry step gains a probe and is confirmed open, the row
		// turns Missing and THIS line offers it — no sequencer change.
		err = w.deps.Runner.Bootstrap(ctx, res.Env)
	default:
		err = ErrDeclined
	}
	if errors.Is(err, ErrDeclined) || errors.Is(err, ErrAborted) {
		return ErrDeclined
	}
	if err != nil {
		w.note(fmt.Sprintf("Stage %s%s did not complete: %v", res.Stage, envSuffix(res.Env), err))
	}
	return err
}

func envSuffix(env string) string {
	if env == "" {
		return ""
	}
	return " (" + env + ")"
}

// secretsLoop is the check → edit → re-audit loop the plan promised:
// SOPS stays the only writer, and trust lands in the RE-audit, not in a
// clean editor exit. Guidance for every unset key comes from the
// requirements table's Purpose column; a second round labels the
// stubborn ones "still empty".
func (w *walker) secretsLoop(ctx context.Context, envName string) error {
	first := true
	prev := map[string]bool{}
	for {
		rep, err := w.deps.Resolver.AuditSecrets(ctx, envName)
		if err != nil {
			w.note(err.Error())
			return ErrDeclined
		}
		if len(rep.Open) == 0 {
			if !first {
				w.note("Vault for " + envName + " is complete.")
			}
			return nil
		}

		for _, f := range rep.Open {
			guidance := f.Purpose
			if guidance == "" {
				guidance = "required, unset (normally generated at setup — unset is unexpected)"
			}
			if prev[f.Key] {
				guidance += " — still empty"
			}
			w.note(f.Key + ": " + guidance)
			prev[f.Key] = true
		}

		if w.opts.Yes {
			// --yes accepts offers; it does not type into an editor on
			// the human's behalf.
			w.note("Secrets still unset for " + envName + " — fill them: domus secrets edit -e " + envName)
			return ErrDeclined
		}

		key, err := w.deps.Shell.Prompt("Open the editor for "+envName+"?",
			Choice{Key: "e", Default: true},
			Choice{Key: "s"})
		if err != nil {
			return ErrDeclined
		}
		if key != "e" {
			return ErrDeclined
		}
		if err := w.deps.Runner.EditSecrets(ctx, envName); err != nil {
			if !errors.Is(err, ErrDeclined) {
				w.note("Editor run failed for " + envName + ": " + err.Error())
			}
			return ErrDeclined
		}
		// The vault changed on disk — the memoized decrypt must go with
		// it, or the re-audit would compare against the pre-edit world.
		w.deps.Resolver.Invalidate()
		first = false
	}
}

func (w *walker) note(text string) { w.deps.Shell.Note(text) }
