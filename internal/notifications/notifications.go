// Package notifications is the outbound-mail domain: it proves that a
// relay's configuration works WITHOUT ever writing an envelope.
//
// The probe answers one question — does this smtp block (plus the vault's
// SMTP_PASSWORD) complete an authenticated SMTP handshake? — so the
// onboarding checklist can call the mail row true. Deliverability
// (SPF/DKIM, inbox placement) is a different fact and belongs to the
// sign-off guide's manual proof; nothing here sends, queues, or accepts
// a message.
package notifications

import (
	"context"
	"net"
	"strconv"
	"strings"
)

// Relay is one configured outbound relay: the project.yaml smtp block
// plus the vault-minted password. The zero Relay is invalid. Password is
// write-only by contract: it never enters a Report, a Finding detail, or
// an error string.
type Relay struct {
	Host     string
	Port     int
	User     string
	Password string
	// Insecure accepts a relay that offers no transport security (local
	// MTAs). A hosted provider must never need it.
	Insecure bool
}

// Addr is the endpoint the probe dials, host:port.
func (r Relay) Addr() string {
	return net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
}

// Step names one rung of the handshake ladder. Findings come back in
// this order, so a rendered table always shows the whole ladder — a rung
// a failed handshake never reached reads Skipped, not absent.
type Step uint8

const (
	// Resolve: the configured host names an address.
	Resolve Step = iota
	// Connect: the TCP endpoint answers with an SMTP greeting.
	Connect
	// Secure: transport security is in place (implicit TLS or STARTTLS).
	Secure
	// Capabilities: EHLO answered and the relay stated what it speaks.
	Capabilities
	// Authenticate: the relay accepted — or refused — the credentials.
	Authenticate
)

func (s Step) String() string {
	switch s {
	case Resolve:
		return "resolve"
	case Connect:
		return "connect"
	case Secure:
		return "secure"
	case Capabilities:
		return "capabilities"
	case Authenticate:
		return "authenticate"
	}
	return "unknown"
}

// steps is the ladder in probe order — the single list that sizes every
// Report and defines "above".
var steps = []Step{Resolve, Connect, Secure, Capabilities, Authenticate}

// Verdict is one rung's outcome. NoVerdict is the zero value on purpose:
// a rung nobody wrote means "no verdict", never a silent pass.
type Verdict uint8

const (
	NoVerdict Verdict = iota
	Passed
	// Failed: the relay or its configuration demonstrably does not
	// work at this rung — a fact, not a probe fault.
	Failed
	// Skipped: the rung does not apply to this relay's shape (a local
	// MTA without AUTH), or the ladder stopped before it.
	Skipped
)

func (v Verdict) String() string {
	switch v {
	case Passed:
		return "passed"
	case Failed:
		return "failed"
	case Skipped:
		return "skipped"
	}
	return "unverified"
}

// Finding is one rung's verdict with a one-line explanation. Detail is
// safe to render: it names endpoints and server replies, never
// credentials.
type Finding struct {
	Step   Step
	Status Verdict
	Detail string
}

// Report is one relay's full handshake outcome: a finding for every rung
// of the ladder, in order.
type Report struct {
	Endpoint string // host:port the probe dialled
	User     string // the identity offered for AUTH ("" when none)
	Findings []Finding
}

// NewReport lays out the ladder for one relay: every rung starts
// NoVerdict, so a probe that stops early still renders the whole truth.
func NewReport(r Relay) Report {
	rep := Report{Endpoint: r.Addr()}
	if u := strings.TrimSpace(r.User); u != "" {
		rep.User = u
	}
	rep.Findings = make([]Finding, 0, len(steps))
	for _, s := range steps {
		rep.Findings = append(rep.Findings, Finding{Step: s})
	}
	return rep
}

// Set writes one rung's verdict, replacing its unwritten placeholder.
func (rep *Report) Set(step Step, status Verdict, detail string) {
	for i := range rep.Findings {
		if rep.Findings[i].Step == step {
			rep.Findings[i] = Finding{Step: step, Status: status, Detail: detail}
			return
		}
	}
	rep.Findings = append(rep.Findings, Finding{Step: step, Status: status, Detail: detail})
}

// SetAbove marks every rung above step that nobody answered as skipped
// because the ladder stopped at reason, keeping every Report complete.
func (rep *Report) SetAbove(step Step, reason string) {
	for _, s := range steps {
		if s <= step {
			continue
		}
		for i := range rep.Findings {
			if rep.Findings[i].Step == s && rep.Findings[i].Status == NoVerdict {
				rep.Findings[i] = Finding{Step: s, Status: Skipped, Detail: "not attempted — " + reason}
			}
		}
	}
}

// Failed returns the first rung that demonstrably broke, so a row's
// detail can name WHERE the configuration fails, not just THAT it does.
func (rep Report) Failed() (Finding, bool) {
	for _, f := range rep.Findings {
		if f.Status == Failed {
			return f, true
		}
	}
	return Finding{}, false
}

// Finding returns one rung's verdict; the zero Finding (NoVerdict) reads
// back for a rung this Report does not carry at all.
func (rep Report) Finding(step Step) Finding {
	for _, f := range rep.Findings {
		if f.Step == step {
			return f
		}
	}
	return Finding{Step: step}
}

// Passed reports whether the handshake verified the relay: every rung
// answered, none failed, and the three rungs that must positively work —
// resolve, connect, capabilities — did. A ladder cut short (their
// rungs Skipped) is incomplete, not a pass; Secure and Authenticate may
// be Skipped by a relay shape (insecure local MTA, no AUTH advertised).
func (rep Report) Passed() bool {
	if len(rep.Findings) < len(steps) {
		return false
	}
	for _, f := range rep.Findings {
		switch f.Status {
		case Failed, NoVerdict:
			return false
		}
	}
	for _, s := range []Step{Resolve, Connect, Capabilities} {
		if rep.Finding(s).Status != Passed {
			return false
		}
	}
	return true
}

// Prober answers "does this relay configuration work" for one relay.
// The production implementation is Verifier; checklist tests substitute
// their own.
type Prober interface {
	// Verify runs the handshake ladder. A nil error means the exchange
	// reached a real verdict — the Report is authoritative, and a Failed
	// rung is an answer, not a fault. A non-nil error means the probe
	// could not get an answer at all (no route, deadline, DNS silence):
	// no verdict, never a guess.
	Verify(ctx context.Context, r Relay) (Report, error)
}

var _ Prober = (*Verifier)(nil)
