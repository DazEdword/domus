package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fastVerify pulls the package budgets into test time: a spent grace must
// cost milliseconds, not minutes.
func fastVerify(t *testing.T, grace time.Duration) {
	t.Helper()
	oldGrace, oldBeat, oldStep := deployVerifyGrace, verifyBeat, stepVerifyGrace
	deployVerifyGrace, verifyBeat, stepVerifyGrace = grace, time.Millisecond, grace
	t.Cleanup(func() {
		deployVerifyGrace, verifyBeat, stepVerifyGrace = oldGrace, oldBeat, oldStep
	})
}

func TestVerifyDomainClassifiesAnswers(t *testing.T) {
	t.Run("a live route answers immediately", func(t *testing.T) {
		fastVerify(t, time.Second)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		check := verifyDomain(context.Background(), srv.Client(), "Drive", srv.URL, time.Now().Add(time.Second))
		require.True(t, check.OK)
		assert.Equal(t, http.StatusOK, check.Status)
		assert.Empty(t, check.Err)
	})

	t.Run("an SSO redirect chain is a serving route", func(t *testing.T) {
		fastVerify(t, time.Second)
		var mu sync.Mutex
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			hits++
			mu.Unlock()
			if r.URL.Path == "/login" {
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Redirect(w, r, "/login", http.StatusFound)
		}))
		defer srv.Close()

		check := verifyDomain(context.Background(), srv.Client(), "Photos", srv.URL, time.Now().Add(time.Second))
		assert.True(t, check.OK, "302 → 200 through the portal is exactly a healthy edge")
		assert.GreaterOrEqual(t, hits, 2, "the redirect was followed")
	})

	t.Run("a gateway failure becomes good when the upstream recovers", func(t *testing.T) {
		fastVerify(t, 2*time.Second)
		var mu sync.Mutex
		first := true
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			wasFirst := first
			first = false
			mu.Unlock()
			if wasFirst {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		check := verifyDomain(context.Background(), srv.Client(), "Drive", srv.URL, time.Now().Add(2*time.Second))
		assert.True(t, check.OK, "the retry waited out the cold start and got the truth")
	})

	t.Run("a persistent 502 fails with its last answer", func(t *testing.T) {
		fastVerify(t, 100*time.Millisecond)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()

		check := verifyDomain(context.Background(), srv.Client(), "Drive", srv.URL, time.Now().Add(100*time.Millisecond))
		require.False(t, check.OK)
		assert.Equal(t, http.StatusBadGateway, check.Status)
		assert.Equal(t, "HTTP 502", check.Answer())
	})

	t.Run("a dead endpoint fails with the transport reason", func(t *testing.T) {
		fastVerify(t, 100*time.Millisecond)
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		url := srv.URL
		srv.Close() // nothing listens anymore

		check := verifyDomain(context.Background(), http.DefaultClient, "Drive", url, time.Now().Add(100*time.Millisecond))
		require.False(t, check.OK)
		assert.Zero(t, check.Status)
		assert.Contains(t, check.Answer(), "no answer:")
	})

	t.Run("a cancelled context ends the wait without inventing an answer", func(t *testing.T) {
		fastVerify(t, time.Minute) // the budget is not what stops this
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		check := verifyDomain(ctx, srv.Client(), "Drive", srv.URL, time.Now().Add(time.Minute))
		require.False(t, check.OK)
		assert.Zero(t, check.Status, "the request never completed: there is no last answer to keep")
		assert.Contains(t, check.Answer(), "canceled")
	})
}

func TestServiceVerifyDomains(t *testing.T) {
	fastVerify(t, time.Second)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	cfg := &config.Deployment{
		Name: "prod",
		AccessURLs: map[string]string{
			"Drive":    srv.URL,
			"Photos":   srv.URL + "/down",
			"Jellyfin": "https://jelly.example", // external: not this deploy's answer
		},
		ExternalServices: map[string]config.ExternalService{
			"jellyfin": {Subdomain: "jelly", Upstream: "jelly-nginx:8080"},
		},
	}
	svc := &Service{}

	checks := svc.VerifyDomains(context.Background(), cfg)
	require.Len(t, checks, 2, "external stacks are excluded and labels are ordered")
	assert.Equal(t, []string{"Drive", "Photos"}, []string{checks[0].Label, checks[1].Label})
	assert.True(t, checks[0].OK)
	assert.False(t, checks[1].OK)

	failed := FailingDomains(checks)
	require.Len(t, failed, 1)
	assert.Equal(t, "Photos", failed[0].Label)

	t.Run("no internal urls is no verdict, not a pass", func(t *testing.T) {
		assert.Nil(t, (&Service{}).VerifyDomains(context.Background(), &config.Deployment{}))
	})

	t.Run("the shared grace is spent once, not per domain", func(t *testing.T) {
		fastVerify(t, 150*time.Millisecond)
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer slow.Close()

		start := time.Now()
		multi := &config.Deployment{AccessURLs: map[string]string{
			"A": slow.URL, "B": slow.URL, "C": slow.URL,
		}}
		out := (&Service{}).VerifyDomains(context.Background(), multi)
		require.Len(t, out, 3)
		assert.Less(t, time.Since(start), time.Second,
			"three dead domains share one budget; per-domain grace would be minutes")
	})
}

// TestUpVerifiesDomainsWhenWaited pins the deploy-up integration: the
// domain pass runs exactly when the deploy waited for health, and never
// on --no-wait.
func TestUpVerifiesDomainsWhenWaited(t *testing.T) {
	fastVerify(t, time.Second)
	var mu sync.Mutex
	seen := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		seen++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	yaml := `
shared:
  subdomains:
    drive: drive
environments:
  dev:
    name: dev
    domain: drive.test
    access_urls:
      Drive: "` + srv.URL + `"
`
	svc, _, _, _, _ := newTestService(t, yaml)
	// The seam is pointed at the local server, so the probe answers for
	// real without leaving the process.
	svc.HTTPClient = func(*config.Deployment) *http.Client { return srv.Client() }

	res, err := svc.Up(context.Background(), "dev", false)
	require.NoError(t, err)
	assert.Nil(t, res.Domains, "--no-wait returns before any verdict is promised")
	assert.Zero(t, seen, "and it never dials the edge")

	res, err = svc.Up(context.Background(), "dev", true)
	require.NoError(t, err)
	require.Len(t, res.Domains, 1)
	assert.Equal(t, "Drive", res.Domains[0].Label)
	assert.True(t, res.Domains[0].OK)
	assert.Positive(t, seen)
}

// TestNewProbeClientTLSPolicy drives the real probe client against a
// self-signed loopback server: dev accepts it, every other environment
// fails verification.
func TestNewProbeClientTLSPolicy(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.StartTLS()
	defer srv.Close()

	t.Run("dev accepts its self-signed stack", func(t *testing.T) {
		res, err := NewProbeClient(&config.Deployment{Name: "dev", TLS: "internal", Domain: "dev.test"}).Get(srv.URL)
		require.NoError(t, err)
		defer res.Body.Close()
		assert.Equal(t, http.StatusOK, res.StatusCode)
	})

	t.Run("a non-dev environment rejects the same certificate", func(t *testing.T) {
		_, err := NewProbeClient(&config.Deployment{Name: "homelab", TLS: "acme", Domain: "home.example"}).Get(srv.URL)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "x509", "rejected by verification, not by luck")
	})

	t.Run("internal certificates outside dev are still verified", func(t *testing.T) {
		_, err := NewProbeClient(&config.Deployment{Name: "staging", TLS: "internal", Domain: "staging.example"}).Get(srv.URL)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "x509", "the tls mode never relaxes a non-dev environment")
	})
}
