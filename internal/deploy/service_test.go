package deploy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestEnvLoader(t *testing.T, root string) *env.Loader {
	t.Helper()
	return env.NewLoader(&command.Manager{Dir: root}, root)
}

type recordedCall struct {
	Name string
	Args []string
	Env  map[string]string
}

type fakeExec struct {
	calls  []recordedCall
	err    error
	output string // canned stdout for RunWithOutput
	outErr error
}

func (f *fakeExec) RunStream(_ context.Context, opts command.StreamOptions, name string, args ...string) error {
	f.calls = append(f.calls, recordedCall{Name: name, Args: args, Env: opts.Env})
	return f.err
}

func (f *fakeExec) RunWithOutput(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, recordedCall{Name: name, Args: args})
	return f.output, f.outErr
}

func (f *fakeExec) find(name string) []recordedCall {
	var out []recordedCall
	for _, c := range f.calls {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// remoteCall records one RemoteExecutor invocation for assertions.
type remoteCall struct {
	Kind   string // "ssh", "rsync", or "put"
	Target command.RemoteTarget
	Script string
	Src    string
	Dst    string
	Stdin  string // bytes streamed by Put
	Extra  []string
}

type fakeRemote struct {
	calls  []remoteCall
	err    error
	output string // canned stdout for Output/OutputPipeline (captured execs)
}

func (f *fakeRemote) Run(_ context.Context, t command.RemoteTarget, script string) error {
	f.calls = append(f.calls, remoteCall{Kind: "ssh", Target: t, Script: script})
	return f.err
}

func (f *fakeRemote) Output(_ context.Context, t command.RemoteTarget, script string) (string, error) {
	f.calls = append(f.calls, remoteCall{Kind: "ssh", Target: t, Script: script})
	return f.output, f.err
}

func (f *fakeRemote) RunStream(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, script string) error {
	f.calls = append(f.calls, remoteCall{Kind: "ssh", Target: t, Script: script})
	return f.err
}

func (f *fakeRemote) RunPipeline(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, script string) error {
	f.calls = append(f.calls, remoteCall{Kind: "ssh", Target: t, Script: script})
	return f.err
}

func (f *fakeRemote) OutputPipeline(_ context.Context, t command.RemoteTarget, script string) (string, error) {
	f.calls = append(f.calls, remoteCall{Kind: "ssh", Target: t, Script: script})
	return f.output, f.err
}

func (f *fakeRemote) Put(_ context.Context, t command.RemoteTarget, path string, content io.Reader) error {
	b, err := io.ReadAll(content)
	if err != nil {
		return err
	}
	f.calls = append(f.calls, remoteCall{Kind: "put", Target: t, Dst: path, Stdin: string(b)})
	return f.err
}

func (f *fakeRemote) RsyncTo(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, src, dstDir string, extra ...string) error {
	f.calls = append(f.calls, remoteCall{Kind: "rsync", Target: t, Src: src, Dst: dstDir, Extra: extra})
	return f.err
}

func (f *fakeRemote) find(kind string) []remoteCall {
	var out []remoteCall
	for _, c := range f.calls {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}

// prodTarget is the remote endpoint declared in remoteDeployYAML.
var prodTarget = command.RemoteTarget{User: "testuser", Host: "2001:db8::1", Port: "2222"}

type fakeCompose struct {
	upCalls     []string
	pullCalls   []string
	downCalls   []bool
	restartCall int
	otelUp      int
	otelDown    int
	containers  []compose.ContainerSummary

	// psResults, when set, is consumed one sample per Ps call (the last
	// entry repeats) — the polling tests' scripted health timeline.
	psResults [][]compose.ContainerSummary
	psCalls   int

	// execCalls records container execs (the bootstrap probes' seam).
	execCalls []fakeExecCall
	execOut   string
	execErr   error

	// upErr, when set, is what Up returns — the dependency-abort script.
	upErr error
}

type fakeExecCall struct {
	Service string
	Cmd     []string
}

func (f *fakeCompose) Up(_ context.Context, envName string, _ map[string]string, _ ...string) error {
	f.upCalls = append(f.upCalls, envName)
	return f.upErr
}

func (f *fakeCompose) Pull(_ context.Context, envName string, _ map[string]string, _ ...string) error {
	f.pullCalls = append(f.pullCalls, envName)
	return nil
}

func (f *fakeCompose) Restart(_ context.Context, _ string, _ map[string]string, _ ...string) error {
	f.restartCall++
	return nil
}

func (f *fakeCompose) Down(_ context.Context, _ string, _ map[string]string, withVolumes bool, _ ...string) error {
	f.downCalls = append(f.downCalls, withVolumes)
	return nil
}

func (f *fakeCompose) Ps(_ context.Context, _ string, _ map[string]string, _ ...string) ([]compose.ContainerSummary, error) {
	f.psCalls++
	if len(f.psResults) > 0 {
		i := f.psCalls - 1
		if i >= len(f.psResults) {
			i = len(f.psResults) - 1
		}
		return f.psResults[i], nil
	}
	return f.containers, nil
}

func (f *fakeCompose) Exec(_ context.Context, _ string, service string, cmd []string, _ map[string]string, _ ...string) (string, error) {
	f.execCalls = append(f.execCalls, fakeExecCall{Service: service, Cmd: cmd})
	return f.execOut, f.execErr
}

func (f *fakeCompose) OtelUp(_ context.Context, _ string, _ map[string]string) error {
	f.otelUp++
	return nil
}

func (f *fakeCompose) OtelDown(_ context.Context, _ string, _ map[string]string, _ bool) error {
	f.otelDown++
	return nil
}

// fakeProbe stands in for the edge. A waited Up always runs its domain
// pass, and the fixtures' derived URLs (https://drive., https://photos.)
// resolve nowhere: dialed for real, each lookup retried on the 5s beat
// until the 90s verification grace is spent — which is exactly what made
// this package's unit tests take six minutes. Off the network, the same
// pass settles instantly with the honest verdict: no answer, not a pass.
// Tests that want a served answer inject their own httptest client.
type fakeProbe struct{}

func (fakeProbe) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no edge in a unit test")
}

// newTestService builds a Service wired with fakes over a temp project layout.
func newTestService(t *testing.T, deployYAML string) (*Service, *fakeExec, *fakeRemote, *fakeCompose, *console.Recorder) {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "configs"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte(deployYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"), []byte("DOMAIN=dev.test\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.prod"), []byte("DOMAIN=example.com\n"), 0o600))

	rec := &console.Recorder{}
	exec := &fakeExec{}
	remote := &fakeRemote{}
	fc := &fakeCompose{containers: []compose.ContainerSummary{
		{Name: "testproject-auth-1", Service: "authelia", Status: "running", Ports: "9091"},
	}}

	svc := &Service{
		Paths:    project.At(root),
		Progress: rec,
		Exec:     exec,
		Remote:   remote,
		Env:      newTestEnvLoader(t, root),
		Config:   &config.Manager{},
		Compose:  func(_ string) (ComposeAPI, error) { return fc, nil },
		Wait:     func(_ context.Context, _ time.Duration) {},
		HTTPClient: func(*config.Deployment) *http.Client {
			return &http.Client{Timeout: time.Second, Transport: fakeProbe{}}
		},
	}
	// Belt and braces: no unit test pays a real verification budget, even
	// one that points a probe at a dead endpoint. Tests that need a
	// specific budget set it themselves.
	fastVerify(t, 200*time.Millisecond)
	return svc, exec, remote, fc, rec
}

const localDeployYAML = `
environments:
  dev:
    name: dev
`

// testRemoteDir is the remote_dir declared in remoteDeployYAML; assertions
// build their expectations from it so fixture and checks can't drift apart.
const testRemoteDir = "/opt/testproject"

const remoteDeployYAML = `
environments:
  dev:
    name: dev
  prod:
    name: prod
    display_name: production
    remote_host: "2001:db8::1"
    remote_user: "testuser"
    remote_port: "2222"
    remote_dir: "` + testRemoteDir + `"
`

func TestUpLocal(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)

	res, err := svc.Up(context.Background(), "dev", true)
	require.NoError(t, err)

	assert.Equal(t, []string{"dev"}, fc.pullCalls)
	assert.Equal(t, []string{"dev"}, fc.upCalls)

	// The container status and the settled health verdict come back
	// typed for the caller to present.
	require.Len(t, res.Containers, 1)
	assert.Equal(t, "testproject-auth-1", res.Containers[0].Name)
	assert.Equal(t, compose.HealthRunning, res.Health.Status)
	assert.Equal(t, 1, fc.psCalls, "green on the first sample — no idle polling")
	require.NotNil(t, res.Deployment)
	assert.False(t, res.Remote)

	got := rec.Output()
	assert.Contains(t, got, "==> Deploying dev Environment")
	assert.Contains(t, got, "OK: Services started")
}

func TestUpFailureAppendsCrashedDependencyLogs(t *testing.T) {
	svc, exec, _, fc, _ := newTestService(t, localDeployYAML)
	fc.upErr = errors.New("dependency failed to start: container kitchenowl_back exited (1)")
	exec.output = "oic.exception.CommunicationError: Trying 'https://auth.dev.home/.well-known/openid-configuration', status 502"

	_, err := svc.Up(context.Background(), "dev", true)
	require.Error(t, err)

	// The compose error survives (wrapped errors chain intact) and the
	// log tail explains it.
	assert.Contains(t, err.Error(), "kitchenowl_back exited (1)")
	assert.Contains(t, err.Error(), "last logs from kitchenowl_back:")
	assert.Contains(t, err.Error(), "CommunicationError")

	// The fetch quotes the regex-bounded name and merges the container's
	// stderr (where Python tracebacks live).
	sh := exec.find("sh")
	require.Len(t, sh, 1)
	require.Len(t, sh[0].Args, 2)
	assert.Equal(t, "-c", sh[0].Args[0])
	assert.Contains(t, sh[0].Args[1], `docker logs --tail 40 'kitchenowl_back' 2>&1`)
}

func TestUpFailureWithoutExitedContainerIsUnchanged(t *testing.T) {
	svc, exec, _, fc, _ := newTestService(t, localDeployYAML)
	fc.upErr = errors.New("docker compose is unwell")

	_, err := svc.Up(context.Background(), "dev", true)
	require.Error(t, err)
	assert.Equal(t, "docker compose is unwell", err.Error())
	assert.Empty(t, exec.find("sh"), "no name to look up, no fetch")
}

func TestUpFailureRemoteReadsLogsOverSSH(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	cfg, err := svc.ConfigFor("prod")
	require.NoError(t, err)
	remote.output = "sqlalchemy.exc.OperationalError: connection refused"

	err = svc.upFailure(context.Background(), cfg,
		errors.New("dependency failed to start: container kitchenowl_back exited (1)"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "sqlalchemy.exc.OperationalError")
	assert.Contains(t, err.Error(), "last logs from kitchenowl_back:")

	var script string
	for _, c := range remote.find("ssh") {
		if strings.Contains(c.Script, "docker logs") {
			script = c.Script
		}
	}
	require.NotEmpty(t, script, "the log tail is fetched over ssh, not locally")
	assert.Contains(t, script, `docker logs --tail 40 'kitchenowl_back' 2>&1`)
}

func TestUpRemoteSyncsAndStarts(t *testing.T) {
	svc, _, remote, fc, rec := newTestService(t, remoteDeployYAML)
	var dialed string
	svc.Compose = func(host string) (ComposeAPI, error) {
		dialed = host
		return fc, nil
	}

	res, err := svc.Up(context.Background(), "prod", true)
	require.NoError(t, err)
	assert.True(t, res.Remote)

	rsyncs := remote.find("rsync")
	require.NotEmpty(t, rsyncs)

	// Every remote call targets the configured endpoint, port included.
	for _, c := range remote.calls {
		assert.Equal(t, prodTarget, c.Target)
	}

	// First rsync syncs the project with excludes and --delete.
	projectSync := rsyncs[0]
	assert.Contains(t, projectSync.Extra, "--delete")
	assert.Contains(t, projectSync.Extra, "--exclude=.git")
	assert.Contains(t, projectSync.Extra, "--exclude=secrets")
	assert.Equal(t, testRemoteDir+"/", projectSync.Dst)

	sshs := remote.find("ssh")
	require.NotEmpty(t, sshs)

	var joined string
	for _, c := range sshs {
		joined += c.Script + "\n"
	}
	assert.Contains(t, joined, "mkdir '-p' '"+testRemoteDir+"/deploy/env'")
	assert.NotContains(t, joined, "keys.txt")
	assert.Contains(t, joined, "compose")
	assert.Contains(t, joined, `'-d'`)
	// The raw streamed ps tail is gone: the health listing arrives as
	// typed data dialed through the SSH'd daemon instead, so docker's
	// text is never scraped.
	assert.NotContains(t, joined, "'ps'")
	assert.Equal(t, "ssh://testuser@[2001:db8::1]:2222", dialed)

	require.Len(t, res.Containers, 1, "remote deploys return the typed listing too")
	assert.Equal(t, compose.HealthRunning, res.Health.Status)

	// The age private key must never be synced to the remote; decryption is local.
	for _, c := range remote.find("rsync") {
		assert.NotContains(t, c.Src, ".sops")
	}

	got := rec.Output()
	assert.Contains(t, got, "OK: Files synced")
	assert.Contains(t, got, "OK: Encrypted secrets synced")
	assert.Contains(t, got, "OK: Services started")
}

// TestUpPollsUntilHealthy pins the polling loop: unhealthy sample,
// sleep, healthy sample, done — the moment green appears, not a fixed
// duration later.
func TestUpPollsUntilHealthy(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, localDeployYAML)
	fc.psResults = [][]compose.ContainerSummary{
		nil,
		{{Name: "x", Service: "authelia", Status: "Up 2 seconds"}},
	}
	waits := 0
	svc.Wait = func(context.Context, time.Duration) { waits++ }

	res, err := svc.Up(context.Background(), "dev", true)
	require.NoError(t, err)
	assert.Equal(t, 2, fc.psCalls)
	assert.Equal(t, 1, waits, "slept between samples")
	assert.Equal(t, compose.HealthRunning, res.Health.Status)
}

// TestUpDeadlineReportsDegraded guards the honesty clause: an unhealthy
// deadline is a VERDICT (Degraded, with the service named), never a
// silent success and never a thrown error.
func TestUpDeadlineReportsDegraded(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, localDeployYAML)
	fc.containers = []compose.ContainerSummary{
		{Name: "x", Service: "immich", Status: "Restarting (1) 2 seconds"},
	}
	svc.HealthInterval = time.Second
	svc.HealthDeadline = 3 * time.Second

	res, err := svc.Up(context.Background(), "dev", true)
	require.NoError(t, err)
	assert.Equal(t, compose.HealthDegraded, res.Health.Status)
	assert.Equal(t, []string{"immich"}, res.Health.Open)
	assert.Equal(t, 4, fc.psCalls, "deadline/interval plus the first sample")
}

func TestUpNoWaitTakesASingleSample(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, localDeployYAML)
	fc.psResults = [][]compose.ContainerSummary{
		nil,
		{{Name: "x", Service: "authelia", Status: "Up"}},
	}

	res, err := svc.Up(context.Background(), "dev", false)
	require.NoError(t, err)
	assert.Equal(t, 1, fc.psCalls, "--no-wait never loops")
	assert.Equal(t, compose.HealthNotDeployed, res.Health.Status,
		"whatever the single sample says is the truth of right now")
}

func TestDestroyRunsWhenCalled(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Destroy(context.Background(), "dev"))

	assert.Equal(t, []bool{true}, fc.downCalls)
	assert.Contains(t, rec.Output(), "OK: Environment destroyed")
}

func TestDownPreservesVolumes(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Down(context.Background(), "dev"))

	assert.Equal(t, []bool{false}, fc.downCalls)
	assert.Contains(t, rec.Output(), "OK: Environment brought down")
}

func TestPsRemoteUsesSSHHost(t *testing.T) {
	var seenHost string
	svc, _, _, _, _ := newTestService(t, remoteDeployYAML)
	svc.Compose = func(host string) (ComposeAPI, error) {
		seenHost = host
		return &fakeCompose{}, nil
	}

	_, err := svc.Ps(context.Background(), "prod")
	require.NoError(t, err)
	assert.Equal(t, "ssh://testuser@[2001:db8::1]:2222", seenHost)
}

func TestPsReturnsContainers(t *testing.T) {
	svc, _, _, _, rec := newTestService(t, localDeployYAML)

	res, err := svc.Ps(context.Background(), "dev")
	require.NoError(t, err)
	require.Len(t, res.Containers, 1)
	assert.Equal(t, "running", res.Containers[0].Status)
	assert.Contains(t, rec.Output(), "==> Service status: dev")
}

func TestHealthReturnsContainers(t *testing.T) {
	svc, _, _, _, rec := newTestService(t, localDeployYAML)

	res, err := svc.Health(context.Background(), "dev")
	require.NoError(t, err)
	require.Len(t, res.Containers, 1)
	assert.Equal(t, compose.HealthRunning, res.Health.Status)
	assert.False(t, res.Remote)
	assert.Contains(t, rec.Output(), "==> Health Check - dev")
}

func TestRestartRemoteRunsOverSSH(t *testing.T) {
	svc, _, remote, fc, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Restart(context.Background(), "prod"))

	assert.Zero(t, fc.restartCall)
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Equal(t, "2222", sshs[0].Target.Port)
	assert.Contains(t, sshs[0].Script, "restart")
	assert.Contains(t, sshs[0].Script, "DOMAIN='example.com'",
		"the env rides the pipeline like pull/up: compose must not interpolate against a blank shell")
}

func TestValidateRunsDockerCompose(t *testing.T) {
	svc, exec, _, _, rec := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Validate(context.Background(), "dev"))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	args := strings.Join(calls[0].Args, " ")
	assert.Contains(t, args, "config --quiet")
	assert.Contains(t, args, "docker-compose.dev.yml")
	assert.Contains(t, rec.Output(), "OK: Validation successful")
}

func TestLogsLocalFollows(t *testing.T) {
	svc, exec, _, _, _ := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Logs(context.Background(), "dev", "authelia"))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	args := strings.Join(calls[0].Args, " ")
	assert.Contains(t, args, "logs -f --tail=100 authelia")
}

func TestLogsLocalAllServicesOmitsArg(t *testing.T) {
	svc, exec, _, _, _ := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Logs(context.Background(), "dev", ""))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	assert.NotContains(t, calls[0].Args[len(calls[0].Args)-1], "authelia")
}

func TestUseRemoteRespectsPreferLocal(t *testing.T) {
	svc, _, _, _, _ := newTestService(t, remoteDeployYAML)

	cfg := &config.Deployment{Name: "prod", RemoteHost: "h"}
	assert.True(t, svc.useRemote(cfg))

	svc.PreferLocal = true
	assert.False(t, svc.useRemote(cfg))

	// PreferLocal is the single override; the removed DEPLOY_LOCAL env var has
	// no effect anymore.
	svc.PreferLocal = false
	t.Setenv("DEPLOY_LOCAL", "1")
	assert.True(t, svc.useRemote(cfg))
}

const protectedLocalDeployYAML = `
environments:
  prod:
    name: prod
    display_name: production
`

func TestConfigForExposesTypedFacts(t *testing.T) {
	svc, _, _, _, _ := newTestService(t, remoteDeployYAML)

	cfg, err := svc.ConfigFor("prod")
	require.NoError(t, err)
	assert.Equal(t, "production", cfg.DisplayName)
	assert.Equal(t, "2001:db8::1", cfg.RemoteHost)
	assert.Equal(t, "testuser", cfg.RemoteUser)
	assert.Equal(t, testRemoteDir, cfg.RemoteDir)

	assert.True(t, UsesRemote(cfg, false))
	assert.False(t, UsesRemote(cfg, true))
}

func TestConfigForInvalidEnvironment(t *testing.T) {
	svc, _, _, _, _ := newTestService(t, localDeployYAML)

	_, err := svc.ConfigFor("staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestDownProtectedRunsWhenCalled(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, protectedLocalDeployYAML)

	require.NoError(t, svc.Down(context.Background(), "prod"))
	assert.Equal(t, []bool{false}, fc.downCalls)
}

func TestDestroyProtectedRunsWhenCalled(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, protectedLocalDeployYAML)

	require.NoError(t, svc.Destroy(context.Background(), "prod"))
	assert.Equal(t, []bool{true}, fc.downCalls)
}

func TestRestartProtectedRunsWhenCalled(t *testing.T) {
	svc, _, _, fc, _ := newTestService(t, protectedLocalDeployYAML)

	require.NoError(t, svc.Restart(context.Background(), "prod"))
	assert.Equal(t, 1, fc.restartCall)
}

// TestPreferLocalRoutesAllVerbsLocally guards the routing policy: with
// PreferLocal set, no verb may touch the remote host — no remote executor
// calls and no ssh:// compose endpoint.
func TestPreferLocalRoutesAllVerbsLocally(t *testing.T) {
	verbs := []struct {
		name string
		run  func(t *testing.T, svc *Service)
	}{
		{"up", func(t *testing.T, svc *Service) {
			_, err := svc.Up(context.Background(), "prod", false)
			require.NoError(t, err)
		}},
		{"down", func(t *testing.T, svc *Service) {
			require.NoError(t, svc.Down(context.Background(), "prod"))
		}},
		{"destroy", func(t *testing.T, svc *Service) {
			require.NoError(t, svc.Destroy(context.Background(), "prod"))
		}},
		{"health", func(t *testing.T, svc *Service) {
			_, err := svc.Health(context.Background(), "prod")
			require.NoError(t, err)
		}},
		{"ps", func(t *testing.T, svc *Service) {
			_, err := svc.Ps(context.Background(), "prod")
			require.NoError(t, err)
		}},
		{"restart", func(t *testing.T, svc *Service) {
			require.NoError(t, svc.Restart(context.Background(), "prod"))
		}},
		{"logs", func(t *testing.T, svc *Service) {
			require.NoError(t, svc.Logs(context.Background(), "prod", "authelia"))
		}},
		{"shell", func(t *testing.T, svc *Service) {
			require.NoError(t, svc.Shell(context.Background(), "prod", "authelia"))
		}},
	}

	for _, tc := range verbs {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
			svc.PreferLocal = true

			var composeHosts []string
			inner := svc.Compose
			svc.Compose = func(host string) (ComposeAPI, error) {
				composeHosts = append(composeHosts, host)
				return inner(host)
			}

			tc.run(t, svc)

			assert.Empty(t, remote.calls, "verb %q must not use remote transport", tc.name)
			for _, h := range composeHosts {
				assert.Empty(t, h, "verb %q must not target a remote compose host", tc.name)
			}
		})
	}
}

// TestDownRemoteRunsOverSSH pins the unified remote path: down runs over
// quoted compose args, never the local compose manager.
func TestDownRemoteRunsOverSSH(t *testing.T) {
	svc, _, remote, fc, rec := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Down(context.Background(), "prod"))

	assert.Empty(t, fc.downCalls)
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Equal(t, prodTarget, sshs[0].Target)
	assert.Contains(t, sshs[0].Script, "'down'")
	assert.Contains(t, sshs[0].Script, "docker-compose.prod.yml")
	assert.Contains(t, sshs[0].Script, "DOMAIN='example.com'",
		"teardown parses the same topology the stack was built from")
	assert.Contains(t, rec.Output(), "OK: Environment brought down")
}

// TestDestroyRemoteRemovesVolumes pins the unified destroy path.
func TestDestroyRemoteRemovesVolumes(t *testing.T) {
	svc, _, remote, fc, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Destroy(context.Background(), "prod"))

	assert.Empty(t, fc.downCalls)
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Contains(t, sshs[0].Script, "'down' '--volumes'")
	assert.Contains(t, sshs[0].Script, "DOMAIN='example.com'",
		"volume deletion must never interpolate against a blank shell")
}

// TestHealthRemoteUsesTypedListing pins the unified health path: remote
// goes through the SSH-dialed daemon and returns the same typed listing
// and verdict a local check would — no scraped stream, no empty result.
func TestHealthRemoteUsesTypedListing(t *testing.T) {
	var dialed string
	svc, _, _, fc, rec := newTestService(t, remoteDeployYAML)
	svc.Compose = func(host string) (ComposeAPI, error) {
		dialed = host
		return fc, nil
	}

	res, err := svc.Health(context.Background(), "prod")
	require.NoError(t, err)

	assert.Equal(t, "ssh://testuser@[2001:db8::1]:2222", dialed)
	require.Len(t, res.Containers, 1)
	assert.Equal(t, compose.HealthRunning, res.Health.Status)
	assert.True(t, res.Remote)
	assert.Contains(t, rec.Output(), "==> Health Check - prod")
}

// The escape hatch: --raw must reach the exact bytes docker prints,
// local through docker compose args, remote through SSH, with --all so
// nothing is hidden that the typed listing shows.
func TestRawPsLocalStreamsComposeAll(t *testing.T) {
	svc, exec, _, _, _ := newTestService(t, localDeployYAML)

	require.NoError(t, svc.RawPs(context.Background(), "dev"))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	args := strings.Join(calls[0].Args, " ")
	assert.Contains(t, args, "ps --all")
	assert.Contains(t, args, "docker-compose.dev.yml")
}

func TestRawPsRemoteStreamsOverSSH(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.RawPs(context.Background(), "prod"))

	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Contains(t, sshs[0].Script, "'ps' '--all'")
}

// TestRemoteFailureRedactsScriptAndWrapsCause guards the secret-exposure
// fix: pipelined scripts embed env values, so returned errors and logs
// must never contain them — while still wrapping the underlying cause.
func TestRemoteFailureRedactsScriptAndWrapsCause(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	svc.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	boom := errors.New("ssh: connection closed")
	remote.err = boom

	err := svc.Restart(context.Background(), "prod")
	require.Error(t, err)

	assert.ErrorIs(t, err, boom, "cause must survive via %w")
	assert.NotContains(t, err.Error(), "compose", "the remote script must not leak into the error")
}

func TestContainerExecLocalThroughCompose(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)
	fc.execOut = "yes"

	out, err := svc.ContainerExec(context.Background(), "dev", "seafile", []string{"sh", "-c", "grep ..."})
	require.NoError(t, err)
	assert.Equal(t, "yes", out)

	// Exec runs per probe: its var load must stay silent, or the walk's
	// derivation prints "validated" over and over.
	assert.Empty(t, rec.Lines, "exec must not print progress")

	require.Len(t, fc.execCalls, 1)
	assert.Equal(t, "seafile", fc.execCalls[0].Service)
	assert.Equal(t, []string{"sh", "-c", "grep ..."}, fc.execCalls[0].Cmd)
}

func TestContainerExecRemoteRunsOverSSH(t *testing.T) {
	svc, _, remote, fc, _ := newTestService(t, remoteDeployYAML)
	remote.output = `{"data":{}}`

	out, err := svc.ContainerExec(context.Background(), "prod", "lldap", []string{"sh", "-c", "curl ..."})
	require.NoError(t, err)
	assert.Equal(t, `{"data":{}}`, out)

	// The exec runs where the stack runs — over SSH, not against a
	// locally parsed remote project (the Shell precedent).
	assert.Empty(t, fc.execCalls)
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Equal(t, prodTarget, sshs[0].Target)
	assert.Contains(t, sshs[0].Script, "'exec' '-T' 'lldap'")

	// Values embed in the payload, so this must be the pipelined script.
	assert.True(t, strings.HasPrefix(sshs[0].Script, "export "), "captured exec ships through the stdin pipeline")
	assert.Contains(t, sshs[0].Script, "exec docker 'compose'")
	assert.Contains(t, sshs[0].Script, " 2>&1", "merged-stream contract survives the pipeline")
}

func TestContainerExecRemoteFailureNamesTheHost(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	remote.err = assert.AnError

	_, err := svc.ContainerExec(context.Background(), "prod", "lldap", []string{"true"})
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, err.Error(), "2001:db8::1")
	assert.False(t, strings.HasSuffix(err.Error(), ":") || strings.HasSuffix(err.Error(), "()"),
		"a silent remote failure carries no empty tail")
}

func TestRestartServiceLocalAndRemote(t *testing.T) {
	svc, exec, _, fc, _ := newTestService(t, localDeployYAML)
	require.NoError(t, svc.RestartService(context.Background(), "dev", "seafile"))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	args := strings.Join(calls[0].Args, " ")
	assert.Contains(t, args, "restart seafile")
	assert.Zero(t, fc.restartCall, "one service, never the whole stack")

	svcR, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	require.NoError(t, svcR.RestartService(context.Background(), "prod", "seafile"))
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Contains(t, sshs[0].Script, "'restart' 'seafile'")
	assert.Contains(t, sshs[0].Script, "DOMAIN='example.com'",
		"one-service restart carries the env too — no blank-variable warning floods")
}

// The vault transport contract: env values ride the SSH channel as a
// stdin pipeline, never argv. Down pins the shape for every mutating verb.
func TestRemoteComposePipelinesVaultValues(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Down(context.Background(), "prod"))

	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.True(t, strings.HasPrefix(sshs[0].Script, "export "),
		"values open the payload as exports, so no shell word ever holds them")
	assert.Contains(t, sshs[0].Script, "export DOMAIN='example.com'\n")
	assert.Contains(t, sshs[0].Script, "exec docker 'compose'",
		"exec replaces the remote shell: one process carries the env")
}

// The interactive session cannot pipeline (the user's TTY owns stdin), so
// values are staged onto the target's tmpfs by a secret-free wrapper.
func TestShellRemoteStagesEnvOnTmpfs(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Shell(context.Background(), "prod", "authelia"))

	puts := remote.find("put")
	require.Len(t, puts, 1, "the export blob travels as streamed file content")
	require.Regexp(t, `^/dev/shm/domus\.prod\.[0-9a-f]{8}\.env$`, puts[0].Dst,
		"per-session nonce: concurrent shells never share (or clean) one file")
	assert.Equal(t, prodTarget, puts[0].Target)
	assert.Contains(t, puts[0].Stdin, "export DOMAIN='example.com'")

	sshs := remote.find("ssh")
	require.Len(t, sshs, 2, "session plus belt-and-braces cleanup")
	session := sshs[0].Script
	assert.NotContains(t, session, "example.com",
		"the wrapper script is argv of ssh: it must carry paths, never values")
	assert.Contains(t, session, ". '"+puts[0].Dst+"'")
	assert.Contains(t, session, "trap 'rm -f '"+puts[0].Dst+"'' EXIT INT TERM",
		"the staged file dies with the session, trap-first")
	assert.Contains(t, session, "'exec' 'authelia' 'sh'")
	assert.NotContains(t, sshs[1].Script, "example.com")
	assert.Contains(t, sshs[1].Script, "rm -f '"+puts[0].Dst+"'")
}

// A hostile environment name must not steer the staged path out of
// /dev/shm (env names are unvalidated at load until the config fix lands).
func TestRemoteSecretPathSanitizes(t *testing.T) {
	assert.Equal(t, "/dev/shm/domus.prod.aabbccdd.env",
		remoteSecretPath("prod", []byte{0xaa, 0xbb, 0xcc, 0xdd}))
	assert.Equal(t, "/dev/shm/domus.x_.._.._etc_passwd.aabbccdd.env",
		remoteSecretPath("x/../../etc/passwd", []byte{0xaa, 0xbb, 0xcc, 0xdd}))
}

// The degraded read-only view (vault missing) carries no values, so the
// plain argv compose is fine.
func TestRawPsWithoutVaultStaysOnArgvPath(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	empty := t.TempDir()
	svc.Env = env.NewLoader(&command.Manager{Dir: empty}, empty)

	require.NoError(t, svc.RawPs(context.Background(), "prod"))

	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.NotContains(t, sshs[0].Script, "export",
		"no vault, no payload: nothing was decrypted to serve a read-only verb")
	assert.True(t, strings.HasPrefix(sshs[0].Script, "docker 'compose'"))
}
