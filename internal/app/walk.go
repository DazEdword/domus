package app

// The guided walk: renders the derived checklist, completes open stages
// one confirmation each. Progress is derived, so "start over" and "resume"
// are the same act. The walk decides WHEN to ask and WHAT TO RUN NEXT;
// internal/onboard decides WHAT IS TRUE; actions are the same performers
// (and risk gates) the individual verbs use.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/onboard"
)

// StageAction completes one stage for the named environment ("" for
// user/project scope). Idempotent, never bypasses a risk gate.
type StageAction func(ctx context.Context, envName string) error

// StageActions is the walk's one capability list: offered iff registered,
// so --skip-deploy just leaves the entry out. Secrets wraps its action in
// a check→edit→re-audit loop; a clean Project run invalidates the
// resolver.
type StageActions map[onboard.ID]StageAction

// WalkUI is the walk's human surface. Ask errors when there is no answer
// at all (Ctrl+C, EOF); the walk then ends softly.
type WalkUI interface {
	// Show renders the current checklist.
	Show(rep onboard.Report)
	// Ask poses one yes/no offer and reports whether to run it.
	Ask(q Offer) (bool, error)
	// Note writes a single line of walk commentary.
	Note(text string)
	// Work runs fn — a blocking derivation — under an animated spinner.
	Work(text string, fn func())
}

// Offer is one ask: the question, what saying yes does, and the derived
// verdict that opens the row. Meaning lives in these fields, never in a
// bracket of typed keys.
type Offer struct {
	Title   string // "Run project generation?"
	Purpose string // what saying yes does, in human terms
	Detail  string // the derived verdict that makes this row open
	Affirm  string // the yes answer's own word, required: "Run", "Open"
}

// Description is the offer's supporting text, shown alongside the title.
func (q Offer) Description() string {
	lines := make([]string, 0, 2)
	if q.Purpose != "" {
		lines = append(lines, q.Purpose)
	}
	if q.Detail != "" {
		lines = append(lines, q.Detail)
	}
	return strings.Join(lines, "\n")
}

// askShape phrases one stage in its own terms; "%s" is the environment
// name for env-scoped rows.
type askShape struct {
	title   string
	purpose string
	// inside: the stage confirms inside its action, so the walk does not
	// also offer it (--yes must never mean "type into my editor").
	inside bool
}

// stageAsk is the walk's question vocabulary; unlisted stages fall back
// to their row label, so a new row is always askable.
var stageAsk = map[onboard.ID]askShape{
	onboard.Project: {
		title:   "Run the project wizard?",
		purpose: "Writes the project file every stage under it reads.",
	},
	onboard.Generation: {
		title:   "Run project generation?",
		purpose: "Rebuilds the deploy/ tree from project.yaml.",
	},
	onboard.ControlTools: {
		title:   "Prepare this control node?",
		purpose: "Installs the pinned toolchain (sops, age, ansible-core) via mise, plus any missing system package.",
	},
	onboard.Keys: {
		title:   "Set up the vault for %s?",
		purpose: "Creates %s's age key, registers it in .sops.yaml, and seeds its secrets file.",
	},
	onboard.Secrets: {
		title:   "Fill in %s's secrets?",
		purpose: "Names the required keys that are unset, then opens the editor; SOPS re-encrypts on save.",
		inside:  true,
	},
	onboard.Deployment: {
		title:   "Bring up the %s stack?",
		purpose: "Pulls the images and starts the services.",
	},
	onboard.Bootstrap: {
		title:   "Run %s's first-startup steps?",
		purpose: "Initializes the app — the steps 'domus deploy bootstrap' lists.",
	},
}

// WalkOptions is the walk's selection: which stage(s) are in play and
// how much asking is waived.
type WalkOptions struct {
	// Only names a single stage to run and exit (--stage).
	Only onboard.ID
	// From starts the walk at a stage, skipping anything earlier (--from).
	From onboard.ID
	// Envs restricts environment-scoped stages (-e). Empty: all.
	Envs []string
	// Yes accepts every offer. Risk gates stay interactive regardless.
	Yes bool
}

type walk struct {
	ui       WalkUI
	actions  StageActions
	resolver *onboard.Resolver
	opts     WalkOptions
	tried    map[string]bool // "stage/env" rows already offered or attempted

	// Probes are expensive (decrypts, SSH dials), so the last derivation
	// is reused until something runs: stale is set by execute, starts
	// true, and the closing receipt of an untouched walk is free.
	last  onboard.Report
	stale bool

	// The closing receipt renders whenever the screen is behind: derived
	// counts computations, displayed the one last painted.
	derived   int
	displayed int
}

func newWalk(u WalkUI, actions StageActions, resolver *onboard.Resolver) *walk {
	return &walk{ui: u, actions: actions, resolver: resolver,
		tried: map[string]bool{}, stale: true}
}

// Walk runs the checklist. Nil means every human outcome (finished,
// skipped, declined, out of input); errors are real faults. The closing
// checklist prints unless the map on screen is still the truth.
func Walk(ctx context.Context, u WalkUI, resolver *onboard.Resolver, actions StageActions, opts WalkOptions) error {
	return newWalk(u, actions, resolver).run(ctx, opts)
}

func (w *walk) run(ctx context.Context, opts WalkOptions) error {
	w.opts = opts
	err := w.loop(ctx)
	if !w.current() {
		w.show(w.check(ctx))
	}
	return err
}

// check derives the report under the spinner, unless it is still fresh.
func (w *walk) check(ctx context.Context) onboard.Report {
	if !w.stale && w.last != nil {
		return w.last
	}
	w.ui.Work("Checking project status…", func() {
		w.last = w.resolver.Check(ctx)
	})
	w.stale = false
	w.derived++
	return w.last
}

// current reports whether the screen holds the freshest answer.
func (w *walk) current() bool { return !w.stale && w.derived == w.displayed }

// show paints the checklist and marks it displayed.
func (w *walk) show(rep onboard.Report) {
	w.displayed = w.derived
	w.ui.Show(rep)
}

func rowKey(res onboard.Result) string { return string(res.Stage) + "/" + res.Env }

var fromIndex = func() map[onboard.ID]int {
	m := map[onboard.ID]int{}
	for i, id := range onboard.Order() {
		m[id] = i
	}
	return m
}()

// runnable is registration, not a switch.
func (w *walk) runnable(id onboard.ID) bool {
	_, ok := w.actions[id]
	return ok
}

// asksInside reports a stage whose action carries its own confirmation.
func (w *walk) asksInside(id onboard.ID) bool {
	shape, ok := stageAsk[id]
	return ok && shape.inside
}

func (w *walk) visible(res onboard.Result) bool {
	if w.opts.Only != "" {
		return res.Stage == w.opts.Only
	}
	// --from hides everything before the named stage; honouring it for
	// project is the point of the flag.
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

func (w *walk) loop(ctx context.Context) error {
	if w.opts.Only == "" {
		// Open by showing where we are; the checklist is the walk's map.
		w.show(w.check(ctx))
	}
	if w.opts.Only != "" {
		return w.runOnly(ctx)
	}

	for {
		rep := w.check(ctx)
		next, ok := w.firstOpen(rep)
		if !ok {
			return nil
		}

		// One confirmation per stage; Secrets confirms inside its own
		// stage, after the audit has named the keys.
		if !w.asksInside(next.Stage) {
			run, err := w.offer(next)
			if err != nil {
				// Ctrl+C, EOF, a broken shell: end softly. Nothing is
				// recorded, so stopping here IS resuming later.
				return nil
			}
			if !run {
				// "No" leaves the row open and walks on; later rows are
				// declined one at a time.
				w.tried[rowKey(next)] = true
				continue
			}
		}

		if err := w.execute(ctx, next); err != nil && !errors.Is(err, ErrDeclined) {
			// Hard faults end the walk; declines and skipped rows just
			// mark it tried and move on.
			return err
		}
		w.tried[rowKey(next)] = true
	}
}

// runOnly executes one stage everywhere it is open (--stage): naming it
// IS the confirmation; risk gates still run.
func (w *walk) runOnly(ctx context.Context) error {
	rep := w.check(ctx)
	var open []onboard.Result
	var seen *onboard.Result
	for _, res := range rep {
		if res.Stage != w.opts.Only || !w.visible(res) {
			continue
		}
		row := res
		seen = &row
		if res.Status == onboard.Missing {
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

func stageStateNote(res onboard.Result) string {
	switch res.Status {
	case onboard.Done:
		return "Stage " + string(res.Stage) + " is already complete."
	case onboard.Blocked:
		return "Stage " + string(res.Stage) + " cannot run yet — " + res.Detail + "."
	default:
		return "Stage " + string(res.Stage) + " is not open: " + res.Detail + "."
	}
}

// firstOpen finds the first offerable row; the report's env-major order
// is the walk's: finish one environment before starting the next.
func (w *walk) firstOpen(rep onboard.Report) (onboard.Result, bool) {
	for _, res := range rep {
		if res.Status != onboard.Missing || !w.runnable(res.Stage) || !w.visible(res) || w.tried[rowKey(res)] {
			continue
		}
		return res, true
	}
	return onboard.Result{}, false
}

func (w *walk) offer(res onboard.Result) (bool, error) {
	if w.opts.Yes {
		return true, nil
	}
	return w.ui.Ask(w.questionFor(res))
}

// questionFor phrases one offer from stageAsk, falling back to the row
// label: robotic but never wrong.
func (w *walk) questionFor(res onboard.Result) Offer {
	shape, ok := stageAsk[res.Stage]
	if !ok {
		title := "Run " + string(res.Stage) + "?"
		if res.Env != "" {
			title = "Run " + string(res.Stage) + " for " + res.Env + "?"
		}
		shape = askShape{title: title, purpose: "Runs " + res.Hint + "."}
	}
	if res.Env != "" {
		shape.title = strings.ReplaceAll(shape.title, "%s", res.Env)
		shape.purpose = strings.ReplaceAll(shape.purpose, "%s", res.Env)
	}
	return Offer{
		Title:   shape.title,
		Purpose: shape.purpose,
		Detail:  res.Detail,
		Affirm:  "Run",
	}
}

// execute runs the stage's registered action. ErrDeclined means a human
// said no somewhere in the chain: the walk continues, the row is tried.
func (w *walk) execute(ctx context.Context, res onboard.Result) error {
	fn, ok := w.actions[res.Stage]
	if !ok {
		return ErrDeclined
	}
	var err error
	switch res.Stage {
	case onboard.Secrets:
		// The action opens the editor; the loop re-audits — that is
		// where trust lands.
		err = w.secretsLoop(ctx, res.Env, fn)
	default:
		err = fn(ctx, res.Env)
		if err == nil && res.Stage == onboard.Project {
			// The wizard rewrote the source of truth: every memoized
			// read — environment lists included — must go.
			w.resolver.Invalidate()
		}
	}
	// A run (even a failed one) may have moved the derived state: the
	// next check re-dials, making the closing checklist a verification.
	// A human "no" ran nothing, so the screen stays the truth.
	if !errors.Is(err, ErrDeclined) {
		w.stale = true
		if err != nil {
			w.note(fmt.Sprintf("Stage %s%s did not complete: %v", res.Stage, envSuffix(res.Env), err))
		}
	}
	return err
}

func envSuffix(env string) string {
	if env == "" {
		return ""
	}
	return " (" + env + ")"
}

// secretsLoop is the check→edit→re-audit loop: SOPS stays the only
// writer and trust lands in the RE-audit; a second round labels stubborn
// keys "still empty".
func (w *walk) secretsLoop(ctx context.Context, envName string, edit StageAction) error {
	first := true
	prev := map[string]bool{}
	for {
		rep, err := w.resolver.AuditSecrets(ctx, envName)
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
			// --yes accepts offers; it never types into an editor.
			w.note("Secrets still unset for " + envName + " — fill them: domus secrets edit -e " + envName)
			return ErrDeclined
		}

		open, err := w.ui.Ask(Offer{
			Title:   "Open the editor for " + envName + "?",
			Purpose: "SOPS re-encrypts the vault when you save.",
			Detail:  fmt.Sprintf("%d required key(s) still unset", len(rep.Open)),
			Affirm:  "Open",
		})
		if err != nil || !open {
			return ErrDeclined
		}
		if err := edit(ctx, envName); err != nil {
			if !errors.Is(err, ErrDeclined) {
				w.note("Editor run failed for " + envName + ": " + err.Error())
			}
			return ErrDeclined
		}
		// The vault changed: drop the memoized decrypt or the re-audit
		// compares against the pre-edit world.
		w.resolver.Invalidate()
		first = false
	}
}

func (w *walk) note(text string) { w.ui.Note(text) }
