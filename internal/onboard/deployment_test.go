package onboard

import (
	"context"
	"errors"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
)

func csum(service, status string) compose.ContainerSummary {
	return compose.ContainerSummary{Name: "p-" + service + "-1", Service: service, Status: status}
}

// stubProbe records calls and replays a canned result.
type stubProbe struct {
	containers []compose.ContainerSummary
	err        error
	calls      int
}

func (p *stubProbe) ps(context.Context, string) ([]compose.ContainerSummary, error) {
	p.calls++
	return p.containers, p.err
}

func newProbeResolver(t *testing.T, probe *stubProbe, fast bool) *Resolver {
	t.Helper()

	// auditFixture: dev is local, homelab carries a remote_host.
	r := NewResolver(project.At(auditFixture(t)), "")
	r.LookPath = lookAll
	if probe != nil {
		r.PsProbe = probe.ps
	}
	r.Fast = fast
	return r
}

func TestCheckDeploymentVerdicts(t *testing.T) {
	def := byID[Deployment]

	t.Run("running", func(t *testing.T) {
		probe := &stubProbe{containers: []compose.ContainerSummary{csum("caddy", "Up"), csum("postgres-init", "Exited (0)")}}
		row := newProbeResolver(t, probe, false).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Done, row.Status)
		assert.Equal(t, "2 containers running", row.Detail)
		assert.Empty(t, row.Hint)
	})

	t.Run("never deployed is missing not unverified", func(t *testing.T) {
		row := newProbeResolver(t, &stubProbe{}, false).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status, "an empty listing is a fact")
		assert.Contains(t, row.Detail, "never been deployed")
		assert.Equal(t, "domus deploy up -e dev", row.Hint)
	})

	t.Run("degraded names services and the logs escape hatch", func(t *testing.T) {
		probe := &stubProbe{containers: []compose.ContainerSummary{
			csum("caddy", "Up"), csum("immich", "Restarting (1) 2 seconds ago"), csum("radicale", "Exited (7)"),
		}}
		row := newProbeResolver(t, probe, false).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "open: immich")
		assert.Contains(t, row.Detail, "failed: radicale")
		assert.Contains(t, row.Detail, "domus deploy logs <svc> -e dev")
		assert.Equal(t, "domus deploy up -e dev", row.Hint)
	})

	t.Run("unreachable daemon is unverified", func(t *testing.T) {
		probe := &stubProbe{err: errors.New("cannot connect to the Docker daemon")}
		row := newProbeResolver(t, probe, false).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status, "no verdict, no lie, no hint")
		assert.Contains(t, row.Detail, "probe unavailable")
		assert.Empty(t, row.Hint)
	})

	t.Run("probe not wired is unverified", func(t *testing.T) {
		row := newProbeResolver(t, nil, false).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not wired")
	})
}

func TestCheckDeploymentFastSkipsRemoteOnly(t *testing.T) {
	def := byID[Deployment]

	probe := &stubProbe{containers: []compose.ContainerSummary{csum("caddy", "Up")}}
	r := newProbeResolver(t, probe, true)

	home := r.checkDeployment(context.Background(), def, "homelab")
	assert.Equal(t, Unverified, home.Status)
	assert.Contains(t, home.Detail, "not probed (fast)")

	// The skipped row is unverified, not missing: absence of a probe is
	// absence of knowledge, nothing else.
	assert.Empty(t, home.Hint)

	dev := r.checkDeployment(context.Background(), def, "dev")
	assert.Equal(t, Done, dev.Status, "local listings are cheap — --fast never skips them")
	assert.Equal(t, 1, probe.calls, "exactly the local dial")
}

// The Check() integration: with keys complete and a wired probe, the
// deployment row replaces the old unwired placeholder.
func TestCheckWiresDeploymentRow(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysDev(t, root)

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.Loader = &fakeLoader{cfg: nil} // zero secrets — only deployment matters here
	r.LookPath = lookNone
	r.PsProbe = (&stubProbe{containers: []compose.ContainerSummary{csum("caddy", "Up 1 minute")}}).ps

	rep := r.Check(context.Background())
	row := rowFor(t, rep, Deployment, "dev")
	assert.Equal(t, Done, row.Status)
	assert.Equal(t, "1 container running", row.Detail)

	// Upstream honesty: homelab's deployment waits on its own keys row,
	// so the probe is never dialed for it.
	assert.Equal(t, Blocked, rowFor(t, rep, Deployment, "homelab").Status)
	assert.Equal(t, Blocked, rowFor(t, rep, Deployment, "prod").Status)
}
