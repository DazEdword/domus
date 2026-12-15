package onboard

import (
	"context"
	"fmt"

	"github.com/dazedword/domus/internal/notifications"
)

// MailProbe answers the relay row's live question for one environment:
// it resolves the deployment's SMTP block, loads the vault's password,
// and runs the internal/notifications handshake. An error means the
// probe could not speak at all (unreadable config, undecryptable vault,
// a relay that never answered): an unverified row, never a guessed one.
// A report with a Failed rung is an ANSWER — the row goes missing.
type MailProbe func(ctx context.Context, envName string) (notifications.Report, error)

// checkMail is the outbound-mail verdict. The configuration half is pure
// project.yaml fact (mailpit done, no relay missing); the verification
// half is a live handshake against the relay, run only for entered
// environments like every other dial.
func (r *Resolver) checkMail(ctx context.Context, def stageDef, envName string) Result {
	proj, err := r.project()
	if err != nil || proj == nil {
		return Result{Stage: def.id, Env: envName, Detail: "deployment config unavailable"}
	}
	depl, ok := proj.Environments[envName]
	if !ok {
		return Result{Stage: def.id, Env: envName, Detail: "environment not in project"}
	}
	// Mailpit IS the relay for this environment — no external dial proves
	// more than "the capture box is where mail lands".
	if depl.Compose.Mailpit {
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: "mailpit captures this environment's mail"}
	}
	if depl.SMTP.Host == "" {
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "no SMTP relay — password resets and alerts cannot work",
			Hint:   def.hint}
	}
	if !r.worksOn(envName) {
		return deferredRow(def, envName)
	}
	if r.MailProbe == nil {
		return unwiredRow(def, envName)
	}
	r.report(Mail, envName) // a live dial out: the slow kind
	rep, err := r.MailProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "relay probe unavailable: " + brief(err)}
	}
	if rep.Passed() {
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: "relay verified: " + rep.Endpoint + " — " + verifiedPhrase(rep)}
	}
	if f, bad := rep.Failed(); bad {
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: fmt.Sprintf("relay not working — %s: %s", f.Step, f.Detail),
			Hint:   mailHint(f.Step, envName)}
	}
	return Result{Stage: def.id, Env: envName, Detail: "relay verdict unavailable"}
}

// verifiedPhrase turns the ladder's tail into one honest clause: which
// identity the relay accepted, or that it asks for none.
func verifiedPhrase(rep notifications.Report) string {
	switch auth := rep.Finding(notifications.Authenticate); {
	case auth.Status == notifications.Skipped && rep.User == "":
		return "unauthenticated submission, as configured"
	case rep.User != "":
		return "relay accepts " + rep.User
	default:
		return "handshake complete"
	}
}

// mailHint names the completing command for the rung that broke: a
// credential refusal is vault work, anything up the ladder is the
// relay's own coordinates, edited in the wizard.
func mailHint(step notifications.Step, envName string) string {
	if step == notifications.Authenticate {
		return "domus secrets edit -e " + envName
	}
	return "domus init"
}
