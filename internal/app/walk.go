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
	"github.com/dazedword/domus/internal/project"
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
	// fn's step func relabels the live line: long operations announce
	// their phase instead of hanging on one generic phrase.
	Work(text string, fn func(step func(string)))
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
	// docs is the guide line shown under the offer's verdict, phrased by
	// the stage itself ("Prerequisites and proofs: <url>"), so the link
	// says what the page is for.
	docs string
	// inside: the stage confirms inside its action, so the walk does not
	// also offer it (--yes must never mean "type into my editor").
	inside bool
}

// stageAsk is the walk's question vocabulary; unlisted stages fall back
// to their row label, so a new row is always askable.
var stageAsk = map[onboard.ID]askShape{
	onboard.Project: {
		title:   "Run the project wizard?",
		purpose: "Writes the project manifest file (source of truth).",
		docs:    "What project.yaml collects, and every answer in it: " + DocsStartProject,
	},
	onboard.Generation: {
		title:   "Run project generation?",
		purpose: "Rebuilds the deploy/ tree from project.yaml.",
	},
	onboard.ControlTools: {
		title:   "Prepare this control node?",
		purpose: "Installs the pinned toolchain (sops, age, ansible-core) via mise, plus any missing system package.",
		docs:    "What mise installs and why it stays pinned: " + DocsToolchain,
	},
	onboard.Keys: {
		title:   "Set up the vault for %s?",
		purpose: "Creates %s's age key, registers it in .sops.yaml, and seeds its secrets file.",
		docs:    "Back up what this creates — without the age key the vault is unrecoverable: " + DocsKeys,
	},
	onboard.Secrets: {
		title:   "Fill in %s's secrets?",
		purpose: "Names the required keys that are unset, then opens the editor; SOPS re-encrypts on save.",
		inside:  true,
	},
	onboard.Provision: {
		title:   "Provision the %s host?",
		purpose: "Runs the first-run Ansible playbook — installs docker, creates the admin user, hardens ssh and the firewall. It assumes root SSH on port 22.",
		docs:    "Prerequisites and proofs: " + DocsProvision,
	},
	onboard.Deployment: {
		title:   "Bring up the %s stack?",
		purpose: "Pulls the images and starts the services.",
		docs:    "What the first deploy should have proven: " + DocsDeploy,
	},
	onboard.Bootstrap: {
		title:   "Run %s's first-startup steps?",
		purpose: "Initializes the app — the steps 'domus deploy bootstrap' lists.",
		docs:    "What each first-startup step does, and the manual ones after: " + DocsBootstrap,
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

	// trialAsked: the trial question, once per env per walk, never
	// nagged. entered: the environments whose live probes may run —
	// marked only by enter (see entryEnv).
	trialAsked map[string]bool
	entered    map[string]bool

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
		tried: map[string]bool{}, trialAsked: map[string]bool{}, entered: map[string]bool{},
		stale: true}
}

// Walk runs the checklist. Nil means every human outcome (finished,
// skipped, declined, out of input); errors are real faults. The closing
// checklist prints unless the map on screen is still the truth.
func Walk(ctx context.Context, u WalkUI, resolver *onboard.Resolver, actions StageActions, opts WalkOptions) error {
	return newWalk(u, actions, resolver).run(ctx, opts)
}

func (w *walk) run(ctx context.Context, opts WalkOptions) error {
	w.opts = opts
	// Live dials run only for ENTERED environments (see entryEnv). Dev is
	// entered from the start: its probes are local and frame the trial
	// question. -e selects its own frontier; --stage derives everything.
	if w.resolver != nil && opts.Only == "" {
		if len(opts.Envs) > 0 {
			for _, e := range opts.Envs {
				w.entered[e] = true
			}
		} else {
			w.entered[project.EnvDev] = true
		}
		w.resolver.Active = func(envName string) bool { return w.entered[envName] }
	}
	err := w.loop(ctx)
	if !w.current() {
		w.show(w.check(ctx))
	}
	if err == nil {
		w.signOff()
	}
	return err
}

// check derives the report under the spinner unless it is still fresh.
func (w *walk) check(ctx context.Context) onboard.Report {
	if !w.stale && w.last != nil {
		return w.last
	}
	w.last = derive(ctx, w.ui, w.resolver)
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

		// One environment at a time: the front un-entered environment is
		// asked, proven, and entered before anything behind it is dialled.
		// Its rows read Deferred until then.
		if envName := w.entryEnv(rep); envName != "" {
			stop, err := w.enter(ctx, rep, envName)
			if err != nil || stop {
				return err
			}
			continue
		}

		next, ok := w.firstOpen(rep)
		if !ok {
			return nil
		}

		// Dev is a trial, not a milestone: asked once before its first
		// open row. "No" retires every dev row for this run.
		if w.offersTrial(next, rep) {
			w.trialAsked[next.Env] = true
			if realDeployStarted(rep) {
				// The fork is behind them: the journey promised dev
				// first, so it is neither asked nor walked after prod.
				w.skipEnv(rep, next.Env)
				w.note("A real deployment has already started — the " + next.Env +
					" trial moment has passed. To walk it anyway: domus onboard -e " + next.Env)
				continue
			}
			run, err := w.ask(trialOffer(next, rep))
			if err != nil {
				return nil
			}
			if !run {
				w.skipEnv(rep, next.Env)
				w.note("Skipping the " + next.Env + " trial — walking on to " +
					strings.Join(otherEnvs(rep, next.Env), ", ") + ".")
				continue
			}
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

func (w *walk) offer(res onboard.Result) (bool, error) { return w.ask(w.questionFor(res)) }

// ask poses one fully-phrased offer: --yes waives the question itself,
// never what comes after a yes.
func (w *walk) ask(q Offer) (bool, error) {
	if w.opts.Yes {
		return true, nil
	}
	return w.ui.Ask(q)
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
	// An offer that touches a machine says WHERE it lands: the human
	// confirms a remote deployment or a remote provisioning with the
	// endpoint on screen, not two rsync steps later.
	needsTarget := res.Stage == onboard.Deployment || res.Stage == onboard.Provision
	if needsTarget && w.resolver != nil {
		shape.purpose = attachTarget(shape.purpose, w.resolver.Target(res.Env))
	}
	detail := res.Detail
	if shape.docs != "" {
		if detail != "" {
			detail += "\n"
		}
		detail += shape.docs
	}
	return Offer{
		Title:   shape.title,
		Purpose: shape.purpose,
		Detail:  detail,
		Affirm:  "Run",
	}
}

// attachTarget grafts " on <target>" onto the deploy offer's sentence
// instead of stacking punctuation. An empty target leaves it alone.
func attachTarget(purpose, target string) string {
	if target == "" {
		return purpose
	}
	if rest, ok := strings.CutSuffix(purpose, "."); ok {
		return rest + " on " + target + "."
	}
	return purpose + " on " + target
}

// localTrials are offered as a playground, never assumed: nobody
// onboards FOR dev — the real deployment is the user's own.
var localTrials = map[string]bool{project.EnvDev: true}

// offersTrial: the local-trial fork is due while dev is demonstrably not
// up (Missing/Blocked deployment row) and other environments remain to
// walk on to. --stage and -e already answer it; once per walk, never
// nagged.
func (w *walk) offersTrial(res onboard.Result, rep onboard.Report) bool {
	if w.opts.Only != "" || len(w.opts.Envs) > 0 {
		return false
	}
	if !localTrials[res.Env] || w.trialAsked[res.Env] {
		return false
	}
	// Only a demonstrably-down trial is askable: Missing, or Blocked
	// behind the env's own open rows. Done or unknown is not an offer.
	if dep, ok := reportRow(rep, onboard.Deployment, res.Env); !ok ||
		(dep.Status != onboard.Missing && dep.Status != onboard.Blocked) {
		return false
	}
	return len(otherEnvs(rep, res.Env)) > 0
}

// trialOffer phrases the fork. Detail is the derived deployment verdict,
// shown as-is: it is why the rows are open and why trying them is on the
// table.
func trialOffer(res onboard.Result, rep onboard.Report) Offer {
	offer := Offer{
		Title: "Try the " + res.Env + " stack locally first?",
		Purpose: "Runs the full " + res.Env + " stack on this control node — a playground before the real deployment. " +
			"Saying no skips every " + res.Env + " row and walks on to the environments you actually deploy.",
		Affirm: "Try",
	}
	if dep, ok := reportRow(rep, onboard.Deployment, res.Env); ok && dep.Status == onboard.Missing {
		offer.Detail = dep.Detail
	}
	return offer
}

// realDeployStarted: a non-trial env with its vault scaffolded has begun
// its real deployment. Past that point the dev trial is hindsight, not a
// fork.
func realDeployStarted(rep onboard.Report) bool {
	for _, res := range rep {
		if res.Stage == onboard.Keys && res.Status == onboard.Done && !localTrials[res.Env] {
			return true
		}
	}
	return false
}

// entryEnv reports the environment awaiting entry: the FRONT one — first
// in report order whose first unresolved row is Missing or Deferred. A
// Blocked-headed chain is stuck upstream, not workable, and must never
// jump the order. "" when the front is entered or idle.
func (w *walk) entryEnv(rep onboard.Report) string {
	seen := map[string]bool{}
	for _, res := range rep {
		if res.Env == "" || !w.visible(res) || seen[res.Env] {
			continue
		}
		seen[res.Env] = true
		for _, row := range rep {
			if row.Env != res.Env || !w.visible(row) || row.Status == onboard.Done || w.tried[rowKey(row)] {
				continue
			}
			if row.Status != onboard.Missing && row.Status != onboard.Deferred {
				break // blocked or verdict-less first row: no work here yet
			}
			if !w.entered[row.Env] {
				return row.Env // entry pending
			}
			return "" // the front is entered: walk it out before any entry
		}
	}
	return ""
}

// enter performs an environment's entry ritual: remote entries are
// announced (destination, docs link) and PROVEN — a refused dial ends
// the walk with a hard error; a no retires the environment, never
// dialled. Then the environment is entered and its rows dial live.
func (w *walk) enter(ctx context.Context, rep onboard.Report, envName string) (stop bool, err error) {
	if w.needsPermission(envName) {
		target := w.resolver.Target(envName)
		keep, askErr := w.ask(entryOffer(envName, target))
		if askErr != nil {
			return true, nil // Ctrl+C at the question ends the walk like any ask
		}
		if !keep {
			w.skipEnv(rep, envName)
			w.note("Skipping " + envName + " — its rows stay open; 'domus onboard -e " + envName + "' walks them later.")
			return false, nil
		}
		// The dial is a blocking remote action: it runs under the
		// spinner, not in silence.
		dialErr := error(nil)
		w.ui.Work("Checking ssh access to "+target+"…", func(step func(string)) {
			step("Dialling " + target + " (up to " + deploymentTimeout.String() + ")…")
			dialErr = w.resolver.Dial(ctx, envName)
		})
		if dialErr != nil {
			return true, dialErr
		}
		w.note(target + " answers — walking " + envName + "'s rows.")
	}
	w.markEntered(envName)
	return false, nil
}

// markEntered is the entry proper: from here on, this environment's
// live probes run and its rows re-derive.
func (w *walk) markEntered(envName string) {
	w.entered[envName] = true
	w.stale = true
}

// needsPermission: entry must ask and prove — a remote endpoint this
// build can dial. Local envs and explicit selections (--stage, -e) have
// already answered.
func (w *walk) needsPermission(envName string) bool {
	if w.opts.Only != "" || len(w.opts.Envs) > 0 {
		return false
	}
	if w.resolver == nil || w.resolver.Dial == nil {
		return false
	}
	return w.resolver.Target(envName) != ""
}

// entryOffer is the permission question: destination, commitment, proofs
// link. The dial runs only after a yes.
func entryOffer(envName, target string) Offer {
	return Offer{
		Title:   "Getting ready to deploy " + envName + " on " + target + " — continue?",
		Purpose: "Every remaining " + envName + " row targets that host: the vault it gets sealed for, the daemon docker is dialed through, the stack that runs there. Domus will first prove " + target + " answers over ssh.",
		Detail:  "Deployment requirements and pre-flight proofs: " + DocsDeploy,
		Affirm:  "Continue",
	}
}

// skipEnv retires one environment's rows for this walk. Skipped is not
// done: the report keeps them open, the walk stops offering them.
func (w *walk) skipEnv(rep onboard.Report, envName string) {
	for _, res := range rep {
		if res.Env == envName {
			w.tried[rowKey(res)] = true
		}
	}
}

func (w *walk) signOff() {
	if w.last == nil {
		return
	}
	var up []string
	for _, res := range w.last {
		if onboard.Failed(res) {
			return // something is still missing or blocked: no outro yet
		}
		if res.Stage == onboard.Deployment && res.Status == onboard.Done && res.Env != "" {
			up = append(up, res.Env)
		}
	}
	if len(up) == 0 {
		return // a stack that never came up is nobody's sign-off
	}
	env := up[0]
	if len(up) > 1 {
		env = "<env>"
	}
	w.note("Domus has proven everything it can. What remains it can neither do nor verify — the human half, your sign-off:")
	w.note("confirm the portal and first admins, prove the calendar and contact round trips on a second device, send a mail, watch one restore land.")
	w.note("The guide walks every step: " + DocsSignOff)
	w.note("The same table, any time: domus deploy bootstrap -e " + env + " --check")
	w.note("And when the stack is signed: invite the family — " + DocsInvite)
}

// reportRow finds one derived row by stage and environment.
func reportRow(rep onboard.Report, stage onboard.ID, envName string) (onboard.Result, bool) {
	for _, res := range rep {
		if res.Stage == stage && res.Env == envName {
			return res, true
		}
	}
	return onboard.Result{}, false
}

// otherEnvs lists, in report order, the environments with env-scoped rows
// besides name.
func otherEnvs(rep onboard.Report, name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, res := range rep {
		if res.Env != "" && res.Env != name && !seen[res.Env] {
			seen[res.Env] = true
			out = append(out, res.Env)
		}
	}
	return out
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
			Detail: fmt.Sprintf("%d required key(s) still unset\nWhat each key guards and where it comes from: %s",
				len(rep.Open), DocsSecrets),
			Affirm: "Open",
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
