package notifications

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fake relay speaks just enough SMTP to walk the ladder: greeting,
// EHLO, optional STARTTLS (or TLS from first byte), AUTH PLAIN/LOGIN,
// QUIT. It never mentions MAIL/RCPT/DATA because the probe must never get
// there.

type relaySpec struct {
	// authMechs are advertised once the channel is secure (like real
	// providers); empty advertises no AUTH at all. On a relay without
	// startTLS they are advertised plainly.
	authMechs []string
	// startTLS advertises STARTTLS on the plaintext EHLO.
	startTLS bool
	// tlsFirst speaks TLS from the first byte (the 465 profile).
	tlsFirst bool
	// user/pass are the credentials the relay accepts.
	user, pass string
	// silent accepts the TCP connection and never speaks.
	silent bool
	// dropGreeting closes the connection instead of greeting.
	dropGreeting bool
}

type testRelay struct {
	spec relaySpec
	ln   net.Listener
	port int
	cert tls.Certificate

	mu    sync.Mutex
	conns []net.Conn
}

func startRelay(t *testing.T, spec relaySpec) *testRelay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	r := &testRelay{spec: spec, ln: ln, port: ln.Addr().(*net.TCPAddr).Port}
	if spec.tlsFirst || spec.startTLS {
		r.cert = selfSignedCert(t)
	}
	t.Cleanup(func() {
		_ = ln.Close()
		r.mu.Lock()
		for _, c := range r.conns {
			_ = c.Close()
		}
		r.mu.Unlock()
	})
	go r.serve()
	return r
}

func (r *testRelay) relay(user, pass string, insecure bool) Relay {
	return Relay{Host: "localhost", Port: r.port, User: user, Password: pass, Insecure: insecure}
}

// verifier wires the test relay into a production Verifier: fixed
// resolution, the relay's throwaway certificate as the only root, and —
// for the 465 profile — the implicit-TLS seam pointed at the ephemeral
// listener.
func (r *testRelay) verifier(t *testing.T) *Verifier {
	t.Helper()
	v := &Verifier{
		Lookup:      func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil },
		DialTimeout: 2 * time.Second,
	}
	if r.cert.Leaf != nil {
		pool := x509.NewCertPool()
		pool.AddCert(r.cert.Leaf)
		v.TLSConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12} //nolint:gosec // test-only root
	}
	if r.spec.tlsFirst {
		v.IsImplicitTLS = func(port int) bool { return port == r.port }
	}
	return v
}

func (r *testRelay) serve() {
	for {
		conn, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns = append(r.conns, conn)
		r.mu.Unlock()
		go r.handle(conn)
	}
}

//nolint:gocyclo // a scripted protocol handler is naturally a switch
func (r *testRelay) handle(raw net.Conn) {
	if r.spec.dropGreeting {
		_ = raw.Close()
		return
	}
	if r.spec.silent {
		// Hold the connection open without speaking; the probe's
		// deadline must classify this as no verdict.
		time.Sleep(15 * time.Second)
		return
	}
	conn := raw
	if r.spec.tlsFirst {
		tconn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{r.cert}}) //nolint:gosec // scripted test relay
		if err := tconn.Handshake(); err != nil {
			return
		}
		conn = tconn
	}
	var (
		rd  = bufio.NewReader(conn)
		upg = r.spec.tlsFirst
	)
	line := func() (string, error) {
		l, err := rd.ReadString('\n')
		return strings.TrimRight(l, "\r\n"), err
	}
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(conn, format+"\r\n", a...) }

	say("220 test-relay ESMTP domus-test")
	for {
		cmd, err := line()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(cmd, " ")
		switch strings.ToUpper(verb) {
		case "EHLO":
			say("250-test-relay")
			if r.spec.startTLS && !upg {
				say("250-STARTTLS")
			}
			if (upg || !r.spec.startTLS) && len(r.spec.authMechs) > 0 {
				say("250-AUTH %s", strings.Join(r.spec.authMechs, " "))
			}
			say("250 SIZE")
		case "STARTTLS":
			if r.cert.Leaf == nil {
				say("454 TLS unavailable")
				continue
			}
			say("220 Ready to start TLS")
			tconn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{r.cert}}) //nolint:gosec // scripted test relay
			if err := tconn.Handshake(); err != nil {
				return
			}
			conn, rd, upg = tconn, bufio.NewReader(tconn), true
		case "AUTH":
			r.doAuth(say, line, arg)
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// doAuth answers one AUTH exchange; the password never leaves the
// comparison.
func (r *testRelay) doAuth(say func(string, ...any), line func() (string, error), arg string) {
	mech, rest, _ := strings.Cut(arg, " ")
	ok := false
	switch strings.ToUpper(mech) {
	case "PLAIN":
		if raw, err := base64.StdEncoding.DecodeString(rest); err == nil {
			// The blob is <authzid>\x00user\x00pass.
			parts := strings.Split(string(raw), "\x00")
			if len(parts) == 3 {
				ok = parts[1] == r.spec.user && parts[2] == r.spec.pass
			}
		}
	case "LOGIN":
		challenge := func(prompt string) string {
			say("334 %s", base64.StdEncoding.EncodeToString([]byte(prompt)))
			l, err := line()
			if err != nil {
				return ""
			}
			decoded, err := base64.StdEncoding.DecodeString(l)
			if err != nil {
				return ""
			}
			return string(decoded)
		}
		user := challenge("Username:")
		pass := challenge("Password:")
		ok = user == r.spec.user && pass == r.spec.pass
	default:
		say("504 unrecognized authentication mechanism")
		return
	}
	if ok {
		say("235 authentication successful")
	} else {
		say("535 authentication credentials invalid")
	}
}

// selfSignedCert issues a throwaway certificate for localhost/127.0.0.1,
// pinned by the test verifier instead of skipping verification.
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-relay"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// testCtx bounds every probe so a broken test hangs seconds, forever.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestVerifyPassesFullLadder(t *testing.T) {
	cases := []struct {
		name       string
		spec       relaySpec
		user, pass string
		wantSecure string
		wantAuth   Verdict
	}{
		{
			name: "STARTTLS relay with PLAIN",
			spec: relaySpec{startTLS: true, authMechs: []string{"PLAIN LOGIN"}, user: "hello@test", pass: "s3cr3t"},
			user: "hello@test", pass: "s3cr3t",
			wantSecure: "STARTTLS negotiated",
			wantAuth:   Passed,
		},
		{
			name: "implicit TLS with LOGIN",
			spec: relaySpec{tlsFirst: true, authMechs: []string{"LOGIN"}, user: "hello@test", pass: "s3cr3t"},
			user: "hello@test", pass: "s3cr3t",
			wantSecure: "TLS from first byte",
			wantAuth:   Passed,
		},
		{
			name:       "local MTA without auth",
			spec:       relaySpec{},
			wantSecure: "insecure mode",
			wantAuth:   Skipped,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := startRelay(t, tc.spec)
			rep, err := r.verifier(t).Verify(testCtx(t), r.relay(tc.user, tc.pass, true))
			require.NoError(t, err)
			assert.True(t, rep.Passed(), "report: %+v", rep.Findings)
			require.Len(t, rep.Findings, len(steps), "the ladder always renders complete")
			for _, f := range rep.Findings {
				assert.NotEmpty(t, f.Detail, "rung %s", f.Step)
			}
			assert.Contains(t, rep.Finding(Secure).Detail, tc.wantSecure)
			assert.Equal(t, tc.wantAuth, rep.Finding(Authenticate).Status)
			// The password is write-only by contract.
			assert.NotContains(t, fmt.Sprint(rep.Findings), "s3cr3t")
		})
	}
}

func TestVerifyFailedRungs(t *testing.T) {
	cases := []struct {
		name       string
		spec       relaySpec
		user, pass string
		insecure   bool
		wantFailed Step
		wantDetail string
	}{
		{
			name: "no STARTTLS offered, secure mode required",
			spec: relaySpec{authMechs: []string{"PLAIN"}, user: "u", pass: "p"},
			user: "u", pass: "p",
			wantFailed: Secure, wantDetail: "offers no STARTTLS",
		},
		{
			name: "credentials refused",
			spec: relaySpec{startTLS: true, authMechs: []string{"PLAIN"}, user: "u", pass: "right"},
			user: "u", pass: "wrong",
			wantFailed: Authenticate, wantDetail: "(535",
		},
		{
			name: "relay demands auth, configuration has no credentials",
			spec: relaySpec{startTLS: true, authMechs: []string{"PLAIN LOGIN"}, user: "u", pass: "p"},
			user: "", pass: "",
			wantFailed: Authenticate, wantDetail: "no SMTP_USER/SMTP_PASSWORD",
		},
		{
			name: "only unsupported mechanisms",
			spec: relaySpec{startTLS: true, authMechs: []string{"CRAM-MD5"}, user: "u", pass: "p"},
			user: "u", pass: "p",
			wantFailed: Authenticate, wantDetail: "unsupported mechanisms",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := startRelay(t, tc.spec)
			rep, err := r.verifier(t).Verify(testCtx(t), r.relay(tc.user, tc.pass, tc.insecure))
			require.NoError(t, err, "a refusal is an answer, not a probe fault")
			assert.False(t, rep.Passed())
			f, ok := rep.Failed()
			require.True(t, ok)
			assert.Equal(t, tc.wantFailed, f.Step)
			assert.Contains(t, f.Detail, tc.wantDetail)
			require.Len(t, rep.Findings, len(steps))
			assert.NotContains(t, fmt.Sprint(rep.Findings), "wrong")
		})
	}
}

func TestVerifyNoVerdict(t *testing.T) {
	t.Run("refused connect is a fact", func(t *testing.T) {
		// A closed port answers RST immediately: nothing listens there.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		port := ln.Addr().(*net.TCPAddr).Port
		require.NoError(t, ln.Close())
		v := &Verifier{Lookup: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }}
		rep, err := v.Verify(testCtx(t), Relay{Host: "localhost", Port: port, User: "u", Password: "p"})
		require.NoError(t, err)
		assert.False(t, rep.Passed())
		f, ok := rep.Failed()
		require.True(t, ok)
		assert.Equal(t, Connect, f.Step)
		assert.Contains(t, f.Detail, "connection refused")
	})
	t.Run("silent relay is no verdict", func(t *testing.T) {
		r := startRelay(t, relaySpec{silent: true})
		probeCtx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		t.Cleanup(cancel)
		_, err := r.verifier(t).Verify(probeCtx, r.relay("u", "p", true))
		require.Error(t, err, "a probe that cannot speak proves nothing about the relay")
	})
	t.Run("greeting-less endpoint reaches a verdict", func(t *testing.T) {
		r := startRelay(t, relaySpec{dropGreeting: true})
		rep, err := r.verifier(t).Verify(testCtx(t), r.relay("u", "p", true))
		if err != nil {
			return // a vanished connection is also honest: no verdict
		}
		f, ok := rep.Failed()
		require.True(t, ok, "%+v", rep.Findings)
		assert.Equal(t, Connect, f.Step, "an endpoint that never greets is not an SMTP relay")
	})
	t.Run("host that resolves to nothing is a fact", func(t *testing.T) {
		v := &Verifier{Lookup: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true, Name: "smtp.gmail.con"}
		}}
		rep, err := v.Verify(testCtx(t), Relay{Host: "smtp.gmail.con", Port: 587, User: "u", Password: "p"})
		require.NoError(t, err)
		f, ok := rep.Failed()
		require.True(t, ok)
		assert.Equal(t, Resolve, f.Step)
		require.Len(t, rep.Findings, len(steps), "the ladder stays complete below the break")
		assert.Equal(t, Skipped, rep.Finding(Connect).Status)
		assert.Contains(t, rep.Finding(Authenticate).Detail, "does not resolve")
	})
	t.Run("broken resolver is no verdict", func(t *testing.T) {
		v := &Verifier{Lookup: func(context.Context, string) ([]string, error) {
			return nil, errors.New("dns server refused")
		}}
		_, err := v.Verify(testCtx(t), Relay{Host: "smtp.example.com", Port: 587, User: "u", Password: "p"})
		require.Error(t, err)
	})
}

func TestVerifyRejectsBadInput(t *testing.T) {
	v := &Verifier{}
	_, err := v.Verify(testCtx(t), Relay{Port: 587})
	require.ErrorContains(t, err, "no host")
	_, err = v.Verify(testCtx(t), Relay{Host: "smtp.test", Port: 0})
	require.ErrorContains(t, err, "not a port")
}

func TestReportLadder(t *testing.T) {
	rep := NewReport(Relay{Host: "smtp.test", Port: 587, User: "hello@test"})
	assert.Equal(t, "smtp.test:587", rep.Endpoint)
	assert.Equal(t, "hello@test", rep.User)
	require.Len(t, rep.Findings, len(steps))
	for _, f := range rep.Findings {
		assert.Equal(t, NoVerdict, f.Status, "every rung starts answerless")
	}
	assert.False(t, rep.Passed())

	rep.Set(Resolve, Passed, "1.2.3.4")
	rep.SetAbove(Resolve, "no connection")
	assert.Equal(t, Skipped, rep.Finding(Connect).Status)
	assert.Contains(t, rep.Finding(Authenticate).Detail, "no connection")

	_, ok := rep.Failed()
	assert.False(t, ok, "skipped rungs are not failures")
	assert.False(t, rep.Passed(), "an incomplete ladder is never a pass")
}
