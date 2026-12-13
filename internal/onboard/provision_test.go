package onboard

import (
	"context"
	"errors"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const provisionTarget = "cloud-admin@203.0.113.7"

// provisionResolver builds a resolver over the audit fixture (dev local,
// homelab remote) whose hosts answer with a scripted verdict.
func provisionResolver(t *testing.T, facts func(envName string) deploy.HostInfo, probeErr error) *Resolver {
	t.Helper()

	r := NewResolver(project.At(auditFixture(t)), "")
	r.LookPath = lookAll
	r.Control = fakeControl{rep: controlAllReady()}
	r.Targets = func(envName string) string {
		if envName == "dev" {
			return ""
		}
		return provisionTarget
	}
	r.ProvisionProbe = func(context.Context, string) (deploy.HostInfo, error) {
		if probeErr != nil {
			return deploy.HostInfo{}, probeErr
		}
		return facts(""), nil
	}
	return r
}

func TestCheckProvisionVerdicts(t *testing.T) {
	def := byID[Provision]
	remote := deploy.HostInfo{Remote: true, SSH: true, Docker: true}

	cases := []struct {
		name     string
		env      string
		facts    deploy.HostInfo
		probeErr error
		want     Result
	}{
		{
			name:  "fresh vps is missing with the provision hint",
			env:   "prod",
			facts: deploy.HostInfo{Remote: true, SSH: true},
			want: Result{Stage: Provision, Env: "prod", Status: Missing,
				Detail: "no docker on " + provisionTarget + " — the machine is not provisioned",
				Hint:   "domus provision vps"},
		},
		{
			name:  "homelab names its own playbook",
			env:   "homelab",
			facts: deploy.HostInfo{Remote: true, SSH: true},
			want: Result{Stage: Provision, Env: "homelab", Status: Missing,
				Detail: "no docker on " + provisionTarget + " — the machine is not provisioned",
				Hint:   "domus provision homelab"},
		},
		{
			// The two-identity ladder: the deploy identity is silent but
			// the documented fresh-host identity answers — a definite
			// "not provisioned yet", not an unknown.
			name:  "a host answering only root on 22 is missing",
			env:   "prod",
			facts: deploy.HostInfo{Remote: true, BootstrapSSH: true},
			want: Result{Stage: Provision, Env: "prod", Status: Missing,
				Detail: provisionTarget + " does not answer over ssh, but root on port 22 does — the machine is not provisioned yet",
				Hint:   "domus provision vps"},
		},
		{
			name:  "docker answering is the whole verdict",
			env:   "prod",
			facts: remote,
			want: Result{Stage: Provision, Env: "prod", Status: Done,
				Detail: "docker answers on " + provisionTarget},
		},
		{
			name:  "a local environment has no machine to provision",
			env:   "dev",
			facts: deploy.HostInfo{},
			want: Result{Stage: Provision, Env: "dev", Status: Done,
				Detail: "deploys to this machine — nothing to provision"},
		},
		{
			// Unreachable is not unprovisioned: domus cannot state what it
			// cannot see, so the row keeps no verdict and no hint — the
			// same honesty rule as the deployment row.
			name:  "silence over ssh is no verdict",
			env:   "prod",
			facts: deploy.HostInfo{Remote: true},
			want: Result{Stage: Provision, Env: "prod",
				Detail: "nothing answers over ssh on " + provisionTarget + " — provisioning state unknown"},
		},
		{
			name:  "ssh's stated reason becomes the row's remedy",
			env:   "prod",
			facts: deploy.HostInfo{Remote: true, SSHNote: "the host key is not trusted yet — run 'ssh -p 2222 cloud-admin@203.0.113.7' once"},
			want: Result{Stage: Provision, Env: "prod",
				Detail: "nothing answers over ssh on " + provisionTarget + " — the host key is not trusted yet — run 'ssh -p 2222 cloud-admin@203.0.113.7' once"},
		},
		{
			name:     "a probe that cannot run is unverified",
			env:      "prod",
			probeErr: errors.New("remote environment — not probed (fast)"),
			want: Result{Stage: Provision, Env: "prod",
				Detail: "probe unavailable: remote environment — not probed (fast)"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := provisionResolver(t, func(string) deploy.HostInfo { return tc.facts }, tc.probeErr)
			row := r.checkProvision(context.Background(), def, tc.env)
			assert.Equal(t, tc.want, row)
		})
	}
}

func TestCheckProvisionUnwiredAndDeferred(t *testing.T) {
	def := byID[Provision]

	t.Run("no probe wired is an honest not-checked", func(t *testing.T) {
		r := provisionResolver(t, func(string) deploy.HostInfo { return deploy.HostInfo{} }, nil)
		r.ProvisionProbe = nil
		row := r.checkProvision(context.Background(), def, "prod")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not checked by this build")
		assert.Empty(t, row.Hint)
	})

	t.Run("an un-entered environment is never dialled", func(t *testing.T) {
		r := provisionResolver(t, func(string) deploy.HostInfo {
			return deploy.HostInfo{Remote: true, SSH: true}
		}, nil)
		calls := 0
		r.ProvisionProbe = func(context.Context, string) (deploy.HostInfo, error) {
			calls++
			return deploy.HostInfo{}, nil
		}
		r.Active = func(string) bool { return false }

		row := r.checkProvision(context.Background(), def, "prod")
		assert.Equal(t, Deferred, row.Status)
		assert.Contains(t, row.Detail, "when the walk enters")
		assert.Zero(t, calls, "no dials out of turn")
	})
}

func TestProvisionProfile(t *testing.T) {
	assert.Equal(t, "vps", ProvisionProfile(project.EnvProd))
	assert.Equal(t, "homelab", ProvisionProfile(project.EnvHomelab))
	assert.Equal(t, "", ProvisionProfile(project.EnvDev))
	assert.Equal(t, "", ProvisionProfile("nonsense"))
}

// The Check() integration: provisioning sits between secrets and
// deployment, and a missing docker blocks the deploy row BY NAME — the
// cascade the fresh-VPS story exists for. Provisioning still runs while
// the env's own vault is open (it needs neither keys nor secrets).
func TestCheckProvisionBlocksDeploymentUntilProvisioned(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysFor(t, root, "prod")

	// The unprovisioned world: prod's vault is ready, the host has no
	// docker, and the walk has entered everything.
	newR := func(docker bool) *Resolver {
		r := NewResolver(project.At(root), missingUserCfg(t))
		r.Loader = &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
		r.LookPath = lookAll
		r.Control = fakeControl{rep: controlAllReady()}
		r.PsProbe = func(context.Context, string) (compose.HealthReport, error) {
			return compose.Health(nil), nil
		}
		r.Targets = func(envName string) string {
			if envName == "dev" {
				return ""
			}
			return provisionTarget
		}
		r.ProvisionProbe = func(_ context.Context, envName string) (deploy.HostInfo, error) {
			if envName == "dev" {
				return deploy.HostInfo{}, nil
			}
			return deploy.HostInfo{Remote: true, SSH: true, Docker: docker}, nil
		}
		return r
	}

	rep := newR(false).Check(context.Background())
	row := rowFor(t, rep, Provision, "prod")
	assert.Equal(t, Missing, row.Status)
	assert.Equal(t, "domus provision vps", row.Hint)
	assert.True(t, Failed(row), "an unprovisioned host fails --strict")

	dep := rowFor(t, rep, Deployment, "prod")
	assert.Equal(t, Blocked, dep.Status)
	assert.Equal(t, "waiting on provision prod", dep.Detail)

	// Provisioned: the deploy row gets its own verdict at last, and dev's
	// local answer never depended on any of this.
	rep = newR(true).Check(context.Background())
	assert.Equal(t, Done, rowFor(t, rep, Provision, "prod").Status)
	assert.Equal(t, Done, rowFor(t, rep, Provision, "dev").Status)
	dep = rowFor(t, rep, Deployment, "prod")
	assert.Equal(t, Missing, dep.Status, "the deployment probe runs once its host is ready")
	assert.Contains(t, dep.Detail, "is not deployed")
}

// A Missing keys row still blocks the deployment row ahead of the
// provisioning row: the upstream order is the list order.
func TestCheckProvisionWaitsItsTurnBehindKeys(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.Control = fakeControl{rep: controlAllReady()}
	r.ProvisionProbe = func(context.Context, string) (deploy.HostInfo, error) {
		return deploy.HostInfo{Remote: true, SSH: true}, nil
	}
	rep := r.Check(context.Background())

	// Keys are Missing (nothing was scaffolded): deployment names keys,
	// not provisioning, as its blocker.
	assert.Equal(t, "waiting on keys prod", rowFor(t, rep, Deployment, "prod").Detail)
	// The provision row itself has no keys dependency: an unprovisioned
	// host is open work even while the vault waits.
	assert.Equal(t, Missing, rowFor(t, rep, Provision, "prod").Status)
	require.NotEmpty(t, rep)
}
