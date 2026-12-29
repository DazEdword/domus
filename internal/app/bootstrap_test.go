package app

// bootstrapFlow tests: the offer/run/receipt choreography over scripted
// steps, and the photos-admin candidate resolution that rides it. The
// real probes live in internal/deploy; these double through closures so
// the flow is tested without a stack.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/state"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// switchStep is a step that stays open until run: the scripted fixture
// for probe → offer → run → re-probe.
func switchStep(id string, ran *int) deploy.Step {
	return deploy.Step{
		ID: id, Service: "auth", Title: "Flip " + id,
		Guidance: "by hand: " + id,
		Done:     func(context.Context, deploy.StepDeps) (bool, error) { return *ran > 0, nil },
		Run:      func(context.Context, deploy.StepDeps) error { *ran++; return nil },
	}
}

func flowDeps() deploy.StepDeps {
	return deploy.StepDeps{EnvName: "dev", Cfg: &config.Deployment{Name: "dev"}}
}

func TestBootstrapFlowDeclinedRunsNothing(t *testing.T) {
	ran := 0
	ui := &recordingUI{}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran)}, flowDeps(), nil, BootstrapOptions{})
	require.NoError(t, err)
	assert.Zero(t, ran, "no answer is not yes (the offer defaults to no)")
	assert.NotContains(t, ui.output(), "verified done")
}

func TestBootstrapFlowYesRunsAndVerifies(t *testing.T) {
	ran := 0
	ui := &recordingUI{replies: []string{"y"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran)}, flowDeps(), nil, BootstrapOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, ran)
	// The receipt is the probe's second verdict, not the Run's exit code.
	assert.Contains(t, ui.output(), "x verified done")
}

func TestBootstrapFlowRunOptionSkipsTheOffer(t *testing.T) {
	ran := 0
	ui := &recordingUI{} // no replies: an offer would decline
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran)}, flowDeps(), nil, BootstrapOptions{Run: true})
	require.NoError(t, err)
	assert.Equal(t, 1, ran, "the walk already confirmed at stage level")
	assert.NotContains(t, ui.output(), "Run 1 open first-startup step(s)")
}

func TestBootstrapFlowCheckIsTableOnly(t *testing.T) {
	ran := 0
	ui := &recordingUI{replies: []string{"y"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran)}, flowDeps(), nil, BootstrapOptions{Check: true})
	require.NoError(t, err, "--check is the CI-safe path")
	assert.Zero(t, ran)
}

func TestBootstrapFlowNothingOpenPointsAtSignOff(t *testing.T) {
	ran := 1 // already converged
	ui := &recordingUI{}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran)}, flowDeps(), nil, BootstrapOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, ran)
	assert.Contains(t, ui.output(), "Nothing open")
	assert.Contains(t, ui.output(), DocsSignOff, "the human checks are the sign-off guide's, not the table's")
}

func TestBootstrapFlowUnverifiableStepsAreConvergedToo(t *testing.T) {
	ran := 0
	boom := deploy.Step{
		ID: "probe", Service: "auth", Title: "Flaky probe",
		Guidance: "retry",
		// Unverifiable until Run converges it: the run set includes
		// unknown steps on purpose.
		Done: func(context.Context, deploy.StepDeps) (bool, error) {
			if ran == 0 {
				return false, errors.New("stack unreachable")
			}
			return true, nil
		},
		Run: func(context.Context, deploy.StepDeps) error { ran++; return nil },
	}
	ui := &recordingUI{replies: []string{"y"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev", []deploy.Step{boom}, flowDeps(), nil, BootstrapOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, ran)
	assert.Contains(t, ui.output(), "probe verified done")
}

func TestBootstrapFlowFailureKeepsGoingThenReports(t *testing.T) {
	first, second := 0, 0
	broken := deploy.Step{
		ID: "broken", Service: "auth", Title: "Always fails",
		Guidance: "do it manually",
		Done:     func(context.Context, deploy.StepDeps) (bool, error) { return false, nil },
		Run:      func(context.Context, deploy.StepDeps) error { first++; return errors.New("boom") },
	}
	ui := &recordingUI{replies: []string{"y"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{broken, switchStep("ok", &second)}, flowDeps(), nil, BootstrapOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1 first-startup step(s) incomplete")
	assert.Equal(t, 1, first)
	assert.Equal(t, 1, second, "one step's failure never cancels the rest of the run")
	assert.Contains(t, ui.output(), "Fallback: do it manually")
}

func TestBootstrapFlowDegraded(t *testing.T) {
	ui := &recordingUI{}
	s := &Session{UI: ui}
	depsErr := errors.New("vault sealed to a different age key")

	// --check still renders the (unverified) table and exits clean.
	require.NoError(t, bootstrapFlow(context.Background(), s, "dev",
		deploy.Steps(nil), deploy.StepDeps{}, depsErr, BootstrapOptions{Check: true}))
	assert.Contains(t, ui.output(), "Step status unavailable")

	// A run without the deployment/vault fails with the named repair.
	err := bootstrapFlow(context.Background(), s, "dev",
		deploy.Steps(nil), deploy.StepDeps{}, depsErr, BootstrapOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "need the deployment and vault")
}

func TestBootstrapFlowUnknownStepID(t *testing.T) {
	s := &Session{UI: &recordingUI{}}
	err := bootstrapFlow(context.Background(), s, "dev",
		deploy.Steps(nil), flowDeps(), nil, BootstrapOptions{Step: "nope"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown bootstrap step")
}

// ---------------------------------------------------------------------------
// photos-admin candidate resolution inside the flow
// ---------------------------------------------------------------------------

// immichHandler scripts Immich's setup sequence: open (validation
// complaint) until signed up, then the admin-exists guard wording.
func immichHandler(t *testing.T, signedUp *bool, body *map[string]string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/admin-sign-up" {
			t.Errorf("immich handler: unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if *signedUp {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":"Admin setup is not available"}`)
			return
		}
		if r.ContentLength <= 2 { // `{}` probe body: guard passes, validation complains
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":["email must be an email"]}`)
			return
		}
		got := map[string]string{}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("immich handler: decode signup body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		*body = got
		*signedUp = true
		w.WriteHeader(http.StatusCreated)
	}
}

func photosDeps(t *testing.T, cfg *config.Deployment) (deploy.StepDeps, *bool, *map[string]string) {
	t.Helper()
	signedUp := false
	sent := map[string]string{}
	srv := httptest.NewServer(immichHandler(t, &signedUp, &sent))
	t.Cleanup(srv.Close)
	deps := flowDeps()
	deps.Cfg = cfg
	deps.AccessURLs = map[string]string{"Photos": srv.URL}
	deps.HTTP = srv.Client()
	return deps, &signedUp, &sent
}

func manifestWithAdmins() *config.Deployment {
	cfg := &config.Deployment{Name: "dev", AdminEmail: "nobody@dev.home"}
	cfg.LLDAP.Groups = []string{"admin", "family"}
	cfg.LLDAP.Users = []config.LLDAPUser{
		{ID: "parent1", Email: "parent1@dev.home", DisplayName: "Parent One", Groups: []string{"admin", "family"}},
		{ID: "parent2", Email: "parent2@dev.home", DisplayName: "Parent Two", Groups: []string{"admin", "family"}},
		{ID: "child", Email: "child@dev.home", DisplayName: "Child", Groups: []string{"family"}},
	}
	return cfg
}

func TestBootstrapFlowPhotosAdminSelectsAndPrompts(t *testing.T) {
	deps, signedUp, sent := photosDeps(t, manifestWithAdmins())
	ui := &recordingUI{replies: []string{"y", "parent2", "hunter2"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{stepFromRegistry(t, "photos-admin")}, deps, nil, BootstrapOptions{})
	require.NoError(t, err)

	require.True(t, *signedUp, "the run POSTed the signup")
	assert.Equal(t, "parent2@dev.home", (*sent)["email"], "the human picked parent2 from the admin group")
	assert.Equal(t, "hunter2", (*sent)["password"], "the prompt answer is what got sent")
	assert.Equal(t, "Parent Two", (*sent)["name"])
	assert.Contains(t, ui.output(), "photos-admin verified done")
}

func TestBootstrapFlowPhotosAdminAdminEmailWinsWithoutAsking(t *testing.T) {
	cfg := manifestWithAdmins()
	cfg.AdminEmail = "parent2@dev.home"
	deps, signedUp, sent := photosDeps(t, cfg)
	ui := &recordingUI{replies: []string{"y", "pw-for-parent2"}} // offer, password; no SelectOne consumed
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{stepFromRegistry(t, "photos-admin")}, deps, nil, BootstrapOptions{})
	require.NoError(t, err)
	require.True(t, *signedUp)
	assert.Equal(t, "parent2@dev.home", (*sent)["email"], "admin_email breaks the tie; nobody is asked twice")
	assert.Equal(t, "pw-for-parent2", (*sent)["password"])
}

func TestBootstrapFlowPhotosAdminDevPasswordNeedsNoPrompt(t *testing.T) {
	cfg := &config.Deployment{Name: "dev"}
	cfg.LLDAP.Groups = []string{"admin", "family"}
	cfg.LLDAP.Users = []config.LLDAPUser{
		{ID: "fc-admin", Email: "admin@dev.home", DisplayName: "Admin", Groups: []string{"admin"}, Password: "dev-admin-2026"},
	}
	deps, signedUp, sent := photosDeps(t, cfg)
	ui := &recordingUI{replies: []string{"y"}} // offer only
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{stepFromRegistry(t, "photos-admin")}, deps, nil, BootstrapOptions{})
	require.NoError(t, err)
	require.True(t, *signedUp)
	assert.Equal(t, "dev-admin-2026", (*sent)["password"], "plaintext dev test creds skip the prompt")
}

func TestBootstrapFlowPhotosAdminNoAdminUserFailsLoudly(t *testing.T) {
	cfg := &config.Deployment{Name: "dev"}
	cfg.LLDAP.Users = []config.LLDAPUser{{ID: "child", Email: "c@d.e", Groups: []string{"family"}}}
	deps, signedUp, _ := photosDeps(t, cfg)
	ui := &recordingUI{replies: []string{"y"}}
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{stepFromRegistry(t, "photos-admin")}, deps, nil, BootstrapOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no lldap.users entry is in the admin group")
	assert.False(t, *signedUp, "the demand is named before anything dials")
}

func TestBootstrapFlowPhotosAdminDeclinedSkipsOnlyItself(t *testing.T) {
	deps, signedUp, _ := photosDeps(t, manifestWithAdmins())
	ran := 0
	ui := &recordingUI{replies: []string{"y", ""}} // yes to the run, no to the selection
	s := &Session{UI: ui}

	err := bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("x", &ran), stepFromRegistry(t, "photos-admin")}, deps, nil, BootstrapOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, ran, "the other step still converges")
	assert.False(t, *signedUp)
	assert.Contains(t, ui.output(), "Immich admin onboarding skipped")
}

// stepFromRegistry pulls the real step under test out of the registry so
// the flow exercises production closures, not lookalikes.
func stepFromRegistry(t *testing.T, id string) deploy.Step {
	t.Helper()
	for _, s := range deploy.Steps(nil) {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("step %q not registered", id)
	return deploy.Step{}
}

func TestBootstrapRecordsVerifiedSteps(t *testing.T) {
	dir := t.TempDir()
	paths := project.At(dir)
	ran := 1 // already converged: the step verifies on the first probe

	s := &Session{UI: &recordingUI{}, Paths: paths}
	require.NoError(t, bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("pg-databases", &ran)}, flowDeps(), nil, BootstrapOptions{}))

	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"dev": {"pg-databases"}}, st.BootstrapSteps,
		"verified ids are recorded per environment")

	// --check reports but never records: no state write on the dry path.
	st.BootstrapSteps = nil
	require.NoError(t, st.Save(paths.StateFile))
	s2 := &Session{UI: &recordingUI{}, Paths: paths}
	require.NoError(t, bootstrapFlow(context.Background(), s2, "dev",
		[]deploy.Step{switchStep("pg-databases", &ran)}, flowDeps(), nil, BootstrapOptions{Check: true}))
	st, err = state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Empty(t, st.BootstrapSteps, "--check must not advance the record")
}

func TestBootstrapDeclinedRunStillRecords(t *testing.T) {
	dir := t.TempDir()
	paths := project.At(dir)
	open, done := 0, 1

	s := &Session{UI: &recordingUI{}, Paths: paths} // no "y": the offer declines
	require.NoError(t, bootstrapFlow(context.Background(), s, "dev",
		[]deploy.Step{switchStep("pg-databases", &done), switchStep("lldap-seed", &open)},
		flowDeps(), nil, BootstrapOptions{}))

	st, err := state.Load(paths.StateFile)
	require.NoError(t, err)
	assert.Equal(t, []string{"pg-databases"}, st.BootstrapSteps["dev"],
		"the converged step is recorded; the declined open one is not")
}
