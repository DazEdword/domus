package deploy

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/dazedword/domus/internal/config"
)

// Domain verification: what the family actually sees. Container health
// answers "is the process up"; only a request through the edge answers
// "does the route serve". A deploy whose containers are green while a
// domain 502s behind Caddy is exactly the drive incident, and it must not
// be called a success.
//
// The bar is the honest minimum: a NON-5xx answer proves Caddy reached an
// upstream that answered. Redirects to the SSO login (302), an auth
// rejection (401/403) or an app-level 404 all mean the route is alive;
// only the gateway classes (502/503/504, or no answer at all) mean the
// stack is unreachable through its own proxy.

// DomainCheck is one public label's settled verdict.
type DomainCheck struct {
	Label  string
	URL    string
	Status int // last answer; 0 when the request never completed
	Err    string
	OK     bool
}

// Answer renders the last thing the domain said, for tables and errors.
func (c DomainCheck) Answer() string {
	if c.Status > 0 {
		return fmt.Sprintf("HTTP %d", c.Status)
	}
	return "no answer: " + c.Err
}

// Verification budgets. A healthy-but-slow boot needs them: Caddy wires
// its routes as upstreams come up, and heavy first-run services (seafile
// behind a 180s start_period) answer 502 until seahub is listening.
// Vars so the cold-path tests do not spend minutes real.
var (
	// deployVerifyGrace bounds the whole post-deploy pass: healthy-but-
	// slow boots need the edge to finish wiring routes, and the budget is
	// shared, so a pass of dead domains costs it once, not per label.
	deployVerifyGrace = 90 * time.Second
	// stepVerifyGrace bounds a bootstrap step's wait. Seafile restarts
	// re-run the full 180s startup the compose healthcheck allows.
	stepVerifyGrace = 180 * time.Second
	verifyBeat      = 5 * time.Second
)

// httpDoer is the seam both verification entry points dial through;
// *http.Client satisfies it, tests hand in canned transports.
type httpDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// NewProbeClient builds the verification client. TLS verification is
// relaxed for dev alone: its self-signed stack is synthetic by design
// (see config.Deployment.IsDev). Every other environment is verified
// like the public web, whatever its `tls:` mode — the policy is the
// environment, never the certificate source.
func NewProbeClient(cfg *config.Deployment) *http.Client {
	tr := &http.Transport{}
	if cfg != nil {
		//nolint:gosec // the skip is exactly IsDev: dev is local-only by validation
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: cfg.IsDev()}
	}
	return &http.Client{Timeout: probeClientTimeout, Transport: tr}
}

// probeClientTimeout bounds one probe request end to end: dial,
// handshake, answer.
const probeClientTimeout = 15 * time.Second

// gatewayFailure lists the answers that mean "the stack is unreachable
// behind its own proxy" rather than a verdict on the app itself: Caddy
// answered, but no healthy upstream did.
func gatewayFailure(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// verifyDomain hits one URL until it answers non-5xx, the deadline is
// spent, or the context dies. Redirects are followed (a login-portal
// chain is a healthy route); bodies are drained unread — the status is
// the answer. Failing fast is the point of a shared deadline: a pass of
// dead domains costs the budget once, not once per label, and the last
// answer still stands — never a silent pass.
func verifyDomain(ctx context.Context, client httpDoer, label, url string, deadline time.Time) DomainCheck {
	check := DomainCheck{Label: label, URL: url}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			check.Err = err.Error()
			return check
		}
		res, err := client.Do(req)
		if err == nil && res.StatusCode > 0 {
			check.Status, check.Err = res.StatusCode, ""
			io.Copy(io.Discard, io.LimitReader(res.Body, 1<<10)) //nolint:errcheck,gosec // drain-and-close
			res.Body.Close()                                     //nolint:errcheck // already drained
			if !gatewayFailure(check.Status) {
				check.OK = true
				return check
			}
		} else if err != nil {
			check.Status, check.Err = 0, err.Error()
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return check
		}
		select {
		case <-ctx.Done():
			return check
		case <-time.After(verifyBeat):
		}
	}
}

// VerifyDomains probes the environment's own service URLs (external
// stacks answer for themselves — see config.Deployment.InternalAccessURLs)
// in stable label order, so the outcome table reads the same every run.
// It is the deploy-up pass: containers are already green, the shared
// grace only waits out route wiring.
func (s *Service) VerifyDomains(ctx context.Context, cfg *config.Deployment) []DomainCheck {
	urls := cfg.InternalAccessURLs()
	if len(urls) == 0 {
		return nil
	}
	labels := make([]string, 0, len(urls))
	for label := range urls {
		labels = append(labels, label)
	}
	sort.Strings(labels)

	// Say the quiet part where the verdict is read: a green dev pass
	// means "served, certificate unverified".
	if cfg.IsDev() {
		s.prog().Warn("TLS relaxed: dev serves self-signed certificates; every other environment is verified strictly")
	}

	client := s.probeClient(cfg)
	deadline := time.Now().Add(deployVerifyGrace)
	out := make([]DomainCheck, 0, len(labels))
	for _, label := range labels {
		out = append(out, verifyDomain(ctx, client, label, urls[label], deadline))
	}
	return out
}

// probeClient resolves the verification client, honoring the test seam.
func (s *Service) probeClient(cfg *config.Deployment) *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient(cfg)
	}
	return NewProbeClient(cfg)
}

// FailingDomains names the checks that did not get through, for the
// deploy outcome, the walk's error, and the UI alike.
func FailingDomains(checks []DomainCheck) []DomainCheck {
	var bad []DomainCheck
	for _, c := range checks {
		if !c.OK {
			bad = append(bad, c)
		}
	}
	return bad
}
