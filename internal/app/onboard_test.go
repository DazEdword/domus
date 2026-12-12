package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeploymentProbeFastSkipsOnlyRealDials(t *testing.T) {
	root := fakeProject(t) // dev is local; prod names a remote host
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})
	probe := deploymentProbe(dsvc, true)

	_, err := probe(context.Background(), "prod")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not probed (fast)")

	// dev: the probe runs. fakeProject has no vault artifacts, so it
	// fails on environment loading — plumbing, not the fast policy.
	_, err = probe(context.Background(), "dev")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "not probed")

	// --local: prod would execute locally, which is cheap — so fast
	// no longer excuses a skip.
	dsvc.PreferLocal = true
	_, err = probe(context.Background(), "prod")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "not probed")
}

func TestProbeErrorForWording(t *testing.T) {
	deadlined, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-deadlined.Done()
	alive, cancelAlive := context.WithCancel(context.Background())
	defer cancelAlive()
	cause := errors.New(`error during connect: Get "http://docker.example.com/v1.57/containers/json"`)

	err := probeErrorFor(deadlined, "testuser@2001:db8::1", cause)
	assert.Contains(t, err.Error(), "testuser@2001:db8::1 did not answer over ssh within 10s")
	assert.Contains(t, err.Error(), "ssh testuser@2001:db8::1 docker info",
		"the remedy rides in the sentence")
	assert.NotContains(t, err.Error(), "docker.example.com",
		"raw client internals do not drown the human clause")

	err = probeErrorFor(deadlined, "", cause)
	assert.Contains(t, err.Error(), "docker daemon did not answer within 10s")

	err = probeErrorFor(alive, "testuser@2001:db8::1", cause)
	assert.Contains(t, err.Error(), "deployment probe for testuser@2001:db8::1 failed: error during connect",
		"a non-timeout failure keeps its cause, with the endpoint named")

	err = probeErrorFor(alive, "", cause)
	assert.Contains(t, err.Error(), "deployment probe failed: error during connect")
}

// The bootstrap seam phrases its spent timeout the same way.
func TestStepsProbeErrorWording(t *testing.T) {
	deadlined, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-deadlined.Done()
	alive, cancelAlive := context.WithCancel(context.Background())
	defer cancelAlive()

	err := probeError(deadlined, "prod", errors.New("context deadline exceeded"))
	assert.Contains(t, err.Error(), "prod did not answer within 25s — is its host reachable?")

	cause := errors.New("failed to load env file")
	assert.ErrorIs(t, probeError(alive, "prod", cause), cause,
		"no timeout claim without a spent timeout")
}

func TestDialTargetKeepsEndpointAndCause(t *testing.T) {
	root := fakeProject(t)
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})

	cfg, err := dsvc.ConfigFor("dev")
	require.NoError(t, err)
	require.NoError(t, dialTarget(context.Background(), dsvc, "dev", cfg),
		"a local deployment has nothing to dial")

	cfg, err = dsvc.ConfigFor("prod")
	require.NoError(t, err)
	// fakeProject names testuser@2001:db8::1 but ships no vault: the
	// listing fails on plumbing while the budget is still alive — the
	// cause must survive, not be laundered into "unreachable".
	err = dialTarget(context.Background(), dsvc, "prod", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot deploy prod on testuser@2001:db8::1 yet")
}

// NewResolver assembles the derivation for a session; the user-config row
// keys off the resolved file path.
func TestNewResolverCarriesSessionPrefs(t *testing.T) {
	root := fakeProject(t)
	sess := &Session{Paths: project.At(root), UI: &recordingUI{}, PreferLocal: true, UserConfigPath: "nowhere.yaml"}

	res := NewResolver(sess, true)
	require.NotNil(t, res)
	// Scripted control verdict: this test pins probe-skip wiring, not
	// whatever mise this machine happens to have.
	res.Control = scriptedControl{rep: readyControl}

	// --local outranks the routing: nothing is remote, so the rows carry
	// no endpoint and the gate has nothing to prove.
	assert.Equal(t, "", res.Target("prod"))
	require.NoError(t, res.Dial(context.Background(), "prod"))

	// PreferLocal makes every environment local, so a fast resolver
	// probes all of them: nothing "fails" with the skip message.
	rep := res.Check(context.Background())
	for _, row := range rep {
		if row.Stage == onboard.Deployment || row.Stage == onboard.Bootstrap {
			assert.NotContains(t, row.Detail, "not probed")
		}
	}
}

// fast means "no dials out": the bootstrap step probes ARE ssh/HTTPS
// calls, so they skip for remote environments too, with the same
// unverified sentence the listing uses.
func TestNewResolverFastSkipsRemoteStepProbes(t *testing.T) {
	root := fakeProject(t) // dev local; prod remote; no vault anywhere
	sess := &Session{Paths: project.At(root), UI: &recordingUI{}, UserConfigPath: "nowhere.yaml"}
	res := NewResolver(sess, true)
	res.Control = scriptedControl{rep: readyControl}

	rep := res.Check(context.Background())
	assert.Contains(t, rowFor(rep, onboard.Bootstrap, "prod").Detail, "not probed (fast)")
	assert.NotContains(t, rowFor(rep, onboard.Bootstrap, "dev").Detail, "not probed",
		"local environments still get a real attempt")
}
