package app

import (
	"context"
	"testing"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --fast is wiring, not model policy: it skips only the dials that
// would actually SSH out. Local listings are cheap and always run, and
// --local (PreferLocal) outranks the skip because the deploy service's
// own UsesRemote decides — never a re-read of project.yaml.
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

	// PreferLocal makes every environment local, so a fast resolver
	// probes all of them: nothing "fails" with the skip message.
	rep := res.Check(context.Background())
	for _, row := range rep {
		if row.Stage == onboard.Deployment {
			assert.NotContains(t, row.Detail, "not probed")
		}
	}
}
