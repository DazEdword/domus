package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/command"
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

// sshStub answers the two HostInfo dials. failSSH scripts a host that
// never answers; failDocker scripts one that answers ssh but has no
// docker — the shape of a fresh, unprovisioned machine. doomed refuses
// whole identities ("user@host:port") regardless of script, so the
// identity ladder's second dial answers while the first one doesn't.
type sshStub struct {
	failSSH    bool
	failDocker bool
	doomed     map[string]bool
	calls      []string
}

func (s *sshStub) Run(_ context.Context, t command.RemoteTarget, script string) error {
	s.calls = append(s.calls, script)
	if s.doomed[t.User+"@"+t.Host+":"+t.Port] || s.failSSH ||
		(s.failDocker && strings.Contains(script, "docker")) {
		return errors.New("exit status 255")
	}
	return nil
}

func (s *sshStub) Output(ctx context.Context, t command.RemoteTarget, script string) (string, error) {
	return "", s.Run(ctx, t, script)
}

func (s *sshStub) RunStream(ctx context.Context, t command.RemoteTarget, _ command.StreamOptions, script string) error {
	return s.Run(ctx, t, script)
}

func (s *sshStub) RunPipeline(ctx context.Context, t command.RemoteTarget, _ command.StreamOptions, script string) error {
	return s.Run(ctx, t, script)
}

func (s *sshStub) OutputPipeline(ctx context.Context, t command.RemoteTarget, script string) (string, error) {
	return "", s.Run(ctx, t, script)
}

func (s *sshStub) Put(_ context.Context, _ command.RemoteTarget, _ string, content io.Reader) error {
	_, err := io.Copy(io.Discard, content)
	return err
}

func (s *sshStub) RsyncTo(context.Context, command.RemoteTarget, command.StreamOptions, string, string, ...string) error {
	return nil
}

func TestCheckDependenciesSentences(t *testing.T) {
	root := fakeProject(t)
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})

	cfg, err := dsvc.ConfigFor("dev")
	require.NoError(t, err)
	require.NoError(t, checkDependencies(context.Background(), dsvc, "dev", cfg),
		"a local deployment has nothing to dial")

	cfg, err = dsvc.ConfigFor("prod")
	require.NoError(t, err)

	t.Run("ssh silence keeps the access sentence", func(t *testing.T) {
		dsvc.Remote = &sshStub{failSSH: true}
		err := checkDependencies(context.Background(), dsvc, "prod", cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "testuser@2001:db8::1 did not answer over ssh")
		assert.Contains(t, err.Error(), DocsDeploy)
	})

	t.Run("a reachable host without docker names the playbook", func(t *testing.T) {
		dsvc.Remote = &sshStub{failDocker: true}
		err := checkDependencies(context.Background(), dsvc, "prod", cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "answers over ssh but has no docker")
		assert.Contains(t, err.Error(), "domus onboard -e prod")
		assert.Contains(t, err.Error(), DocsProvision,
			"the fix, the verb, and the guide all ride in the sentence")
	})

	t.Run("a provisioned host passes", func(t *testing.T) {
		dsvc.Remote = &sshStub{}
		require.NoError(t, checkDependencies(context.Background(), dsvc, "prod", cfg))
	})
}

// The walk's entry proof is access, not provisioning: a fresh VPS must
// WALK to its provision row, not end the journey on a docker complaint.
func TestCheckAccessProvesSshAlone(t *testing.T) {
	root := fakeProject(t)
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})
	cfg, err := dsvc.ConfigFor("prod")
	require.NoError(t, err)

	dsvc.Remote = &sshStub{failDocker: true}
	require.NoError(t, checkAccess(context.Background(), dsvc, "prod", cfg),
		"no docker is the provision row's fact to tell, not an entry fault")

	dsvc.Remote = &sshStub{failSSH: true}
	err = checkAccess(context.Background(), dsvc, "prod", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "testuser@2001:db8::1 does not answer over ssh")
	assert.Contains(t, err.Error(), DocsSSH)
}

// The entry ladder: provisioning CREATES the deploy identity, so a fresh
// host must enter through the documented bootstrap door — otherwise the
// walk demands the very thing the provision stage exists to install.
func TestCheckAccessLadder(t *testing.T) {
	root := fakeProject(t)
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})
	cfg, err := dsvc.ConfigFor("prod")
	require.NoError(t, err)

	t.Run("a silent deploy identity enters via root on port 22", func(t *testing.T) {
		remote := &sshStub{doomed: map[string]bool{"testuser@2001:db8::1:2222": true}}
		dsvc.Remote = remote
		require.NoError(t, checkAccess(context.Background(), dsvc, "prod", cfg),
			"a never-provisioned VPS walks to its provision row")
	})

	t.Run("no identity answers ends the entry with both names", func(t *testing.T) {
		dsvc.Remote = &sshStub{doomed: map[string]bool{
			"testuser@2001:db8::1:2222": true,
			"root@2001:db8::1:22":       true,
		}}
		err := checkAccess(context.Background(), dsvc, "prod", cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not answer over ssh")
		assert.Contains(t, err.Error(), "root on port 22", "the ladder is stated, not hidden")
		assert.Contains(t, err.Error(), DocsSSH)
	})
}

func TestProvisionProbePolicy(t *testing.T) {
	root := fakeProject(t)
	dsvc := deploy.NewService(project.At(root), nil, console.Streams{})

	t.Run("fast skips only real dials", func(t *testing.T) {
		facts, err := provisionProbe(dsvc, true)(context.Background(), "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not probed (fast)")
		assert.False(t, facts.Remote)

		// dev is local: cheap to answer even in a fast run.
		facts, err = provisionProbe(dsvc, true)(context.Background(), "dev")
		require.NoError(t, err)
		assert.False(t, facts.Remote, "this machine is the host")
	})

	t.Run("--local answers locally, no skip", func(t *testing.T) {
		dsvc.PreferLocal = true
		facts, err := provisionProbe(dsvc, true)(context.Background(), "prod")
		require.NoError(t, err)
		assert.False(t, facts.Remote)
		dsvc.PreferLocal = false
	})

	t.Run("dialing reports the machine's facts", func(t *testing.T) {
		dsvc.Remote = &sshStub{failDocker: true}
		facts, err := provisionProbe(dsvc, false)(context.Background(), "prod")
		require.NoError(t, err)
		assert.Equal(t, deploy.HostInfo{Remote: true, SSH: true}, facts)
	})

	t.Run("a silent deploy identity asks root on 22 before giving up", func(t *testing.T) {
		dsvc.Remote = &sshStub{doomed: map[string]bool{"testuser@2001:db8::1:2222": true}}
		facts, err := provisionProbe(dsvc, false)(context.Background(), "prod")
		require.NoError(t, err)
		assert.Equal(t, deploy.HostInfo{Remote: true, BootstrapSSH: true}, facts,
			"the fresh-host signature the provision row turns into a Missing verdict")
	})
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
