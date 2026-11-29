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

// stubProbe records calls and replays a canned verdict — the classify
// step mirrors what the production probe gets from deploy.Service.
type stubProbe struct {
	containers []compose.ContainerSummary
	err        error
	calls      int
}

func (p *stubProbe) ps(context.Context, string) (compose.HealthReport, error) {
	p.calls++
	if p.err != nil {
		return compose.HealthReport{}, p.err
	}
	return compose.Health(p.containers), nil
}

func newProbeResolver(t *testing.T, probe *stubProbe) *Resolver {
	t.Helper()

	// auditFixture: dev is local, homelab carries a remote_host.
	r := NewResolver(project.At(auditFixture(t)), "")
	r.LookPath = lookAll
	// Scripted control verdict: the host's mise install is nobody's business
	// here — deployment rows are judged on the PsProbe answer alone.
	r.Control = fakeControl{rep: controlAllReady()}
	if probe != nil {
		r.PsProbe = probe.ps
	}
	return r
}

func TestCheckDeploymentVerdicts(t *testing.T) {
	def := byID[Deployment]

	t.Run("running", func(t *testing.T) {
		probe := &stubProbe{containers: []compose.ContainerSummary{csum("caddy", "Up"), csum("postgres-init", "Exited (0)")}}
		row := newProbeResolver(t, probe).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Done, row.Status)
		assert.Equal(t, "2 containers running", row.Detail)
		assert.Empty(t, row.Hint)
	})

	t.Run("never deployed is missing not unverified", func(t *testing.T) {
		row := newProbeResolver(t, &stubProbe{}).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status, "an empty listing is a fact")
		assert.Contains(t, row.Detail, "never been deployed")
		assert.Equal(t, "domus deploy up -e dev", row.Hint)
	})

	t.Run("degraded names services and the logs escape hatch", func(t *testing.T) {
		probe := &stubProbe{containers: []compose.ContainerSummary{
			csum("caddy", "Up"), csum("immich", "Restarting (1) 2 seconds ago"), csum("radicale", "Exited (7)"),
		}}
		row := newProbeResolver(t, probe).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "open: immich")
		assert.Contains(t, row.Detail, "failed: radicale")
		assert.Contains(t, row.Detail, "domus deploy logs <svc> -e dev")
		assert.Equal(t, "domus deploy up -e dev", row.Hint)
	})

	t.Run("unreachable daemon is unverified", func(t *testing.T) {
		probe := &stubProbe{err: errors.New("cannot connect to the Docker daemon")}
		row := newProbeResolver(t, probe).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status, "no verdict, no lie, no hint")
		assert.Contains(t, row.Detail, "probe unavailable")
		assert.Empty(t, row.Hint)
	})

	t.Run("a skipped probe is unverified too — the --fast answer rides in through the probe", func(t *testing.T) {
		probe := &stubProbe{err: errors.New("remote environment — not probed (fast)")}
		row := newProbeResolver(t, probe).checkDeployment(context.Background(), def, "homelab")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not probed (fast)")
		assert.Empty(t, row.Hint, "absence of a probe is absence of knowledge, nothing else")
	})

	t.Run("probe not wired is unverified", func(t *testing.T) {
		row := newProbeResolver(t, nil).checkDeployment(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not wired")
	})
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
	r.Control = fakeControl{rep: controlAllReady()}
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
