package notifications

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"strings"
	"syscall"
	"time"
)

// Verifier is the production Prober: a stdlib SMTP handshake against the
// configured relay — resolve, connect, secure, EHLO, AUTH, QUIT — that
// never sends a message. Dialing, TLS, and resolution are injectable
// seams so tests drive the whole ladder against an in-process relay.
//
// The credential check rides on AUTH: PLAIN when advertised (net/smtp
// refuses it over plaintext, which is the protection we want), LOGIN
// otherwise. A relay that accepts submission unauthenticated (a local
// MTA) passes with the authenticate rung Skipped, not faked.
type Verifier struct {
	// Dial opens the byte stream. nil uses the stdlib dialer, ctx-aware.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLSConfig is the base client config; ServerName is applied per
	// relay. nil requires TLS 1.2+ against the system trust store.
	TLSConfig *tls.Config
	// Lookup resolves the relay host. nil uses net.DefaultResolver,
	// ctx-aware.
	Lookup func(ctx context.Context, host string) ([]string, error)
	// IsImplicitTLS decides which ports speak TLS from the first byte.
	// nil uses the 465 convention; tests override it for ephemeral
	// listeners.
	IsImplicitTLS func(port int) bool
	// DialTimeout bounds a connect when ctx carries no deadline.
	DialTimeout time.Duration
}

// implicitTLS is the submission-over-TLS convention: port 465 speaks TLS
// from the first byte; every other port negotiates STARTTLS.
const implicitTLS = 465

// Verify walks the ladder, writing every rung's verdict into the Report.
// See Prober for the error contract: errors are probe faults (no
// verdict); a Failed rung under a nil error is an answer.
func (v *Verifier) Verify(ctx context.Context, r Relay) (Report, error) {
	rep := NewReport(r)
	if strings.TrimSpace(r.Host) == "" {
		return rep, errors.New("notifications: relay has no host")
	}
	if r.Port < 1 || r.Port > 65535 {
		return rep, fmt.Errorf("notifications: relay port %d is not a port", r.Port)
	}

	// 1. Resolve. A name that resolves to nothing is a configuration
	// fact; a resolver that cannot speak is a probe fault.
	addrs, err := v.lookup(ctx, r.Host)
	if err != nil {
		if noSuchHost(err) {
			rep.Set(Resolve, Failed, "nothing answers for "+r.Host)
			rep.SetAbove(Resolve, r.Host+" does not resolve")
			return rep, nil
		}
		rep.SetAbove(Resolve, "the handshake never started")
		return rep, fmt.Errorf("resolve %s: %w", r.Host, err)
	}
	rep.Set(Resolve, Passed, strings.Join(addrs, ", "))

	// 2. Connect. A refused connection means nothing listens on this
	// endpoint — a fact about the configuration. Silence (timeout, no
	// route) is a probe fault: the control node's network says nothing
	// about what the stack's own host would see.
	conn, err := v.dial(ctx, r.Addr())
	if err != nil {
		if refused(err) {
			rep.Set(Connect, Failed, "connection refused — nothing listens on "+r.Addr())
			rep.SetAbove(Connect, "no connection")
			return rep, nil
		}
		rep.SetAbove(Connect, "no connection")
		return rep, fmt.Errorf("dial %s: %w", r.Addr(), err)
	}
	defer func() { _ = conn.Close() }()
	// net/smtp never observes ctx; the socket deadline does.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else if v.DialTimeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(v.DialTimeout))
	}
	rep.Set(Connect, Passed, r.Addr())

	// 3. Secure. Port 465 upgrades before the protocol starts; every
	// other port negotiates STARTTLS after the first EHLO, so the rung
	// is written below in the protocol's real order.
	implicit := v.implicitTLS(r.Port)
	if implicit {
		tconn := tls.Client(conn, v.tlsConfig(r.Host))
		if err := tconn.HandshakeContext(ctx); err != nil {
			_ = tconn.Close()
			if noVerdict(err) {
				rep.SetAbove(Secure, "the tls handshake did not answer")
				return rep, fmt.Errorf("tls handshake with %s: %w", r.Addr(), err)
			}
			rep.Set(Secure, Failed, "tls handshake failed: "+err.Error())
			rep.SetAbove(Secure, "no tls session")
			return rep, nil
		}
		conn = tconn
		rep.Set(Secure, Passed, fmt.Sprintf("TLS from first byte (port %d)", r.Port))
	}

	client, err := smtp.NewClient(conn, r.Host)
	if err != nil {
		// The TCP path worked (Connect is written); the endpoint just is
		// not speaking SMTP.
		if noVerdict(err) {
			rep.SetAbove(Secure, "no SMTP greeting")
			return rep, fmt.Errorf("reading greeting from %s: %w", r.Addr(), err)
		}
		rep.Set(Connect, Failed, "connected, but the endpoint is not an SMTP relay: "+err.Error())
		rep.SetAbove(Connect, "no SMTP greeting")
		return rep, nil
	}
	//nolint:errcheck // the goodbye is best-effort on every exit
	defer client.Quit()

	// EHLO up front: every later Extension read consults the advertised
	// list, so the handshake's one hello decides the capabilities rung.
	if err := client.Hello("domus-control"); err != nil {
		if noVerdict(err) {
			rep.SetAbove(Capabilities, "the relay stopped answering")
			return rep, fmt.Errorf("EHLO to %s: %w", r.Addr(), err)
		}
		if !implicit {
			rep.Set(Secure, Skipped, "not determined — the relay rejected EHLO")
		}
		rep.Set(Capabilities, Failed, "EHLO rejected: "+err.Error())
		rep.SetAbove(Capabilities, "no capabilities")
		return rep, nil
	}

	// STARTTLS is judged at the secure rung it belongs to; net/smtp
	// re-runs EHLO inside a successful upgrade, so the capabilities
	// read below sees the secure channel's advertisement.
	if !implicit {
		verdict, detail, probeErr := v.startTLS(client, r)
		rep.Set(Secure, verdict, detail)
		if probeErr != nil {
			rep.SetAbove(Secure, "tls not established")
			return rep, fmt.Errorf("STARTTLS with %s: %w", r.Addr(), probeErr)
		}
		if verdict == Failed {
			rep.SetAbove(Secure, "tls not established")
			return rep, nil
		}
	}

	// 4. Capabilities.
	mechs := strings.Fields(strings.ToUpper(authLine(client)))
	if len(mechs) > 0 {
		rep.Set(Capabilities, Passed, "AUTH "+strings.Join(mechs, " "))
	} else {
		rep.Set(Capabilities, Passed, "no AUTH advertised — the relay accepts unauthenticated submission")
	}

	// 5. Authenticate.
	v.authenticate(client, r, mechs, &rep)
	if f := rep.Finding(Authenticate); f.Status == NoVerdict {
		// The contract says nil error ⇔ authoritative report; an
		// exchange that died mid-negotiation is no verdict.
		return rep, errors.New(f.Detail)
	}
	return rep, nil
}

// authLine reads the advertised AUTH mechanism list ("" when the relay
// does not ask for credentials).
func authLine(client *smtp.Client) string {
	ok, params := client.Extension("AUTH")
	if !ok {
		return ""
	}
	return params
}

// startTLS negotiates the upgrade on a non-implicit relay. net/smtp
// re-runs EHLO inside a successful StartTLS. The returned error is
// non-nil only for the network-cut-off case that leaves the rung
// without a verdict.
func (v *Verifier) startTLS(client *smtp.Client, r Relay) (Verdict, string, error) {
	if ok, _ := client.Extension("STARTTLS"); !ok {
		if r.Insecure {
			return Skipped, "relay offers no STARTTLS — insecure mode accepts plaintext submission", nil
		}
		return Failed, "relay offers no STARTTLS and the configuration is not marked insecure", nil
	}
	if err := client.StartTLS(v.tlsConfig(r.Host)); err != nil {
		if noVerdict(err) {
			return NoVerdict, "STARTTLS did not answer", err
		}
		return Failed, "STARTTLS failed: " + err.Error(), nil
	}
	return Passed, "STARTTLS negotiated", nil
}

// authenticate judges the final rung: credentials are offered only when
// the relay asked for them, and the probe still never sends mail.
func (v *Verifier) authenticate(client *smtp.Client, r Relay, mechs []string, rep *Report) {
	switch {
	case len(mechs) == 0:
		rep.Set(Authenticate, Skipped, "nothing to prove: the relay does not ask for credentials")
	case r.User == "" || r.Password == "":
		rep.Set(Authenticate, Failed, fmt.Sprintf(
			"relay demands AUTH (%s) but no SMTP_USER/SMTP_PASSWORD is configured",
			strings.Join(mechs, " ")))
	default:
		auth, ok := pickAuth(mechs, r)
		if !ok {
			rep.Set(Authenticate, Failed, fmt.Sprintf(
				"only unsupported mechanisms advertised (%s) — the stack speaks PLAIN and LOGIN",
				strings.Join(mechs, " ")))
			return
		}
		if err := client.Auth(auth); err != nil {
			var te *textproto.Error
			switch {
			case errors.As(err, &te) && te.Code >= 500 && te.Code < 600:
				rep.Set(Authenticate, Failed, fmt.Sprintf(
					"relay refused the credentials (%d %s)", te.Code, te.Msg))
			case noVerdict(err):
				rep.Set(Authenticate, NoVerdict, "the AUTH exchange did not answer")
			default:
				rep.Set(Authenticate, Failed, "authentication exchange failed: "+err.Error())
			}
			return
		}
		rep.Set(Authenticate, Passed, "relay accepted "+r.User)
	}
}

func (v *Verifier) lookup(ctx context.Context, host string) ([]string, error) {
	if v.Lookup != nil {
		return v.Lookup(ctx, host)
	}
	if net.ParseIP(host) != nil {
		return []string{host}, nil
	}
	return net.DefaultResolver.LookupHost(ctx, host)
}

func (v *Verifier) dial(ctx context.Context, addr string) (net.Conn, error) {
	if v.Dial != nil {
		return v.Dial(ctx, "tcp", addr)
	}
	timeout := v.DialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	d := &net.Dialer{Timeout: timeout}
	return d.DialContext(ctx, "tcp", addr)
}

func (v *Verifier) tlsConfig(host string) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if v.TLSConfig != nil {
		cfg = v.TLSConfig.Clone()
	}
	cfg.ServerName = host
	return cfg
}

// implicitTLS reports the submission-over-TLS port convention through the
// (optional) seam, so tests can speak TLS from the first byte on an
// ephemeral listener.
func (v *Verifier) implicitTLS(port int) bool {
	if v.IsImplicitTLS != nil {
		return v.IsImplicitTLS(port)
	}
	return port == implicitTLS
}

// pickAuth builds the credential exchange the relay actually speaks.
func pickAuth(mechs []string, r Relay) (smtp.Auth, bool) {
	set := make(map[string]bool, len(mechs))
	for _, m := range mechs {
		set[m] = true
	}
	switch {
	case set["PLAIN"]:
		return smtp.PlainAuth("", r.User, r.Password, r.Host), true
	case set["LOGIN"]:
		return loginAuth{user: r.User, pass: r.Password}, true
	}
	return nil, false
}

// loginAuth implements SMTP's non-standard LOGIN exchange (base64
// USER / PASS challenges) for the many providers that advertise nothing
// else.
type loginAuth struct{ user, pass string }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

// Next answers the server's two prompts. Challenges are base64 per
// convention but some relays send them bare, so decoding is lenient.
func (a loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	challenge := strings.ToLower(strings.TrimSpace(string(fromServer)))
	if decoded, err := base64.StdEncoding.DecodeString(string(fromServer)); err == nil {
		challenge = strings.ToLower(strings.TrimSpace(string(decoded)))
	}
	switch {
	case strings.Contains(challenge, "user"), challenge == "":
		return []byte(a.user), nil
	case strings.Contains(challenge, "pass"):
		return []byte(a.pass), nil
	}
	return nil, fmt.Errorf("unexpected LOGIN challenge %q", challenge)
}

// noSuchHost / refused / noVerdict classify transport errors into "the
// configuration is wrong" (a fact), "the endpoint refuses it" (a fact),
// and "the probe could not speak" (no verdict).
func noSuchHost(err error) bool {
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound
}

func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}

// noVerdict reports the failures that prove nothing about the relay:
// deadlines, cancellation, and connections that vanish mid-exchange.
// A *textproto.Error (the relay's own coded reply) is deliberately NOT
// here: the server answered, which is a verdict, not a probe fault.
func noVerdict(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var nerr net.Error
	return errors.As(err, &nerr) && nerr.Timeout()
}
