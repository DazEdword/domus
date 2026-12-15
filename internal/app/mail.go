package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/notifications"
	"github.com/dazedword/domus/internal/onboard"
)

// mailProbeTimeout bounds
const mailProbeTimeout = 20 * time.Second

// mailService is the mail workflow's collaborator: it assembles one
// environment's relay credentials (the generated env plus the vault's
// SMTP_PASSWORD) and delegates the handshake to a notifications.Prober.
// One construction point per run, like every service the Session builds.
// The load and prober are fields on purpose: flow tests drive every
// branch — including the verified-ladder render — with no network and no
// sops binary, through exactly the seams production runs.
type mailService struct {
	load   func(ctx context.Context, name env.EnvName) (*env.EnvConfig, error)
	prober notifications.Prober
}

func newMailService(s *Session) *mailService {
	dsvc := s.DeployService()
	return &mailService{
		load:   dsvc.Env.Load,
		prober: &notifications.Verifier{},
	}
}

// relayFor resolves one environment's relay credentials. The password
// leaves this method only into the notifications.Relay, which never
// renders.
func (m *mailService) relayFor(ctx context.Context, envName string) (notifications.Relay, error) {
	envCfg, err := m.load(ctx, env.EnvName(envName))
	if err != nil {
		return notifications.Relay{}, err
	}
	port, err := strconv.Atoi(strings.TrimSpace(envCfg.SMTP.Port))
	if err != nil || port < 1 || port > 65535 {
		return notifications.Relay{}, fmt.Errorf("smtp port %q is not a port", envCfg.SMTP.Port)
	}
	return notifications.Relay{
		Host:     envCfg.SMTP.Host,
		Port:     port,
		User:     envCfg.SMTP.User,
		Password: envCfg.SMTP.Password,
		Insecure: strings.EqualFold(envCfg.SMTP.Insecure, "true"),
	}, nil
}

// verify resolves and handshakes in one call: the whole mail question
// for an environment, with no vault knowledge in the callers.
func (m *mailService) verify(ctx context.Context, envName string) (notifications.Report, error) {
	relay, err := m.relayFor(ctx, envName)
	if err != nil {
		return notifications.Report{}, err
	}
	return m.prober.Verify(ctx, relay)
}

// mailProbe feeds the checklist's mail row: a relay dial is a live call
// out, so --fast skips it like the other network probes (an unverified
// row, never a hang). Mailpit environments never reach the probe at all
// — checkMail resolves them from the config — so their Done survives
// fast.
func mailProbe(s *Session, fast bool) onboard.MailProbe {
	m := newMailService(s)
	return func(ctx context.Context, envName string) (notifications.Report, error) {
		if fast {
			return notifications.Report{}, errors.New("external relay — not probed (fast)")
		}
		probeCtx, cancel := context.WithTimeout(ctx, mailProbeTimeout)
		defer cancel()
		return m.verify(probeCtx, envName)
	}
}

// MailVerifyRow is one rung of the relay handshake, flattened for the
// renderer: workflows run the ladder, the UI only draws the verdict.
type MailVerifyRow struct {
	State  string // passed | failed | skipped | unverified
	Rung   string // resolve | connect | secure | capabilities | authenticate
	Detail string // what this rung proved (never a credential)
}

// MailVerifySummary is the typed outcome the UI renders: the endpoint
// dialled, the full ladder, and the honest headline.
type MailVerifySummary struct {
	Endpoint string
	Rows     []MailVerifyRow
	Verified bool
}

// MailVerify proves one environment's outbound relay without sending
// mail: the same handshake the mail row derives from, rendered rung by
// rung. The walk's mail action calls it; the checklist re-derives the
// verdict afterwards, so the action reports, it never records.
func MailVerify(ctx context.Context, s *Session, envName string) error {
	cfg, err := s.DeployService().ConfigFor(envName)
	if err != nil {
		return err
	}
	return mailVerifyFlow(ctx, s.UI, envName, cfg, newMailService(s))
}

// mailVerifyFlow is MailVerify's body, split from the session wiring the
// way bootstrapFlow is split from its deps builder: the branches and the
// render run through injectable seams, so tests see production's exact
// path without a vault, a network, or a terminal.
func mailVerifyFlow(ctx context.Context, ui UI, envName string, cfg *config.Deployment, m *mailService) error {
	ui.Header("Outbound mail: " + envName)
	if cfg.Compose.Mailpit {
		ui.Note("Mailpit is this environment's relay — dev mail lands in its UI, nothing to dial.")
		return nil
	}
	if cfg.SMTP.Host == "" {
		ui.Warn("No SMTP relay is configured for " + envName + ".")
		ui.Note("Password resets, invites and alerts wait on it. The wizard's Outbound mail")
		ui.Note("section is mandatory: re-run 'domus init' to fill it, and read the guide first:")
		ui.Note(DocsSMTP)
		return nil
	}

	var (
		rep  notifications.Report
		verr error
	)
	ui.Work("Verifying "+envName+"'s mail relay…", func(step func(string)) {
		// Same bound as the checklist dial: a dead relay reads "no
		// verdict" in seconds, never a spinner that waits forever.
		probeCtx, cancel := context.WithTimeout(ctx, mailProbeTimeout)
		defer cancel()
		step("Handshaking " + cfg.SMTP.Host + "…")
		rep, verr = m.verify(probeCtx, envName)
	})
	if verr != nil {
		// The probe could not speak: honest silence in the row, loud
		// words here. Never a guessed verdict. The cause names itself
		// (unreadable vault, spent deadline, no route) — so the remedy
		// stays generic instead of asserting what was already fixed.
		ui.Warn("Relay probe reached no verdict: " + verr.Error())
		ui.Note("The mail row stays unverified — nothing was guessed. Repair what the")
		ui.Note("error names (generated env file, vault, or network route) and re-run.")
		return nil
	}
	ui.ShowMailVerify(envName, MailVerifySummary{
		Endpoint: rep.Endpoint,
		Rows:     mailRows(rep),
		Verified: rep.Passed(),
	})
	return nil
}

// mailRows flattens the ladder for the table: every rung in order.
func mailRows(rep notifications.Report) []MailVerifyRow {
	out := make([]MailVerifyRow, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		out = append(out, MailVerifyRow{State: f.Status.String(), Rung: f.Step.String(), Detail: f.Detail})
	}
	return out
}
