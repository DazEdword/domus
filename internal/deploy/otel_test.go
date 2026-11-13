package deploy

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOtelUpLocalStartsStack(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Otel().Up(context.Background(), "dev"))

	assert.Equal(t, 1, fc.otelUp)
	got := rec.Output()
	assert.Contains(t, got, "==> Starting OTEL stack for dev")
	assert.Contains(t, got, "OK: OTEL stack started")
	assert.Contains(t, got, "Open http://localhost:3000")
}

func TestOtelUpRemoteRunsOverSSH(t *testing.T) {
	svc, _, remote, fc, rec := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Otel().Up(context.Background(), "prod"))

	assert.Zero(t, fc.otelUp, "remote path must not touch the local compose manager")
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Equal(t, prodTarget, sshs[0].Target)
	assert.Contains(t, sshs[0].Script, "docker-compose.otel.yml")
	assert.Contains(t, sshs[0].Script, "'up' '-d'")
	assert.Contains(t, rec.Output(), "OK: OTEL stack started")
}

func TestOtelDownLocalStopsStack(t *testing.T) {
	svc, _, _, fc, rec := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Otel().Down(context.Background(), "dev"))

	assert.Equal(t, 1, fc.otelDown)
	assert.Contains(t, rec.Output(), "OK: OTEL stack stopped")
}

func TestOtelDownRemoteRunsOverSSH(t *testing.T) {
	svc, _, remote, fc, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Otel().Down(context.Background(), "prod"))

	assert.Zero(t, fc.otelDown)
	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Contains(t, sshs[0].Script, "docker-compose.otel.yml")
	assert.Contains(t, sshs[0].Script, "'down'")
}

func TestOtelLogsLocalDefaultsToGrafana(t *testing.T) {
	svc, exec, _, _, _ := newTestService(t, localDeployYAML)

	require.NoError(t, svc.Otel().Logs(context.Background(), "dev", ""))

	calls := exec.find("docker")
	require.Len(t, calls, 1)
	args := strings.Join(calls[0].Args, " ")
	assert.Contains(t, args, "docker-compose.otel.yml")
	assert.Contains(t, args, "logs -f --tail=100 grafana")
}

// TestOtelLogsRemoteQuotesServiceAndReusesOtelArgs pins the unified remote
// path: the service name travels shell-quoted and the otel file paths come
// from remoteOtelArgs (no restated literals).
func TestOtelLogsRemoteQuotesServiceAndReusesOtelArgs(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)

	require.NoError(t, svc.Otel().Logs(context.Background(), "prod", "prometheus"))

	sshs := remote.find("ssh")
	require.Len(t, sshs, 1)
	assert.Contains(t, sshs[0].Script, testRemoteDir+"/deploy/docker/docker-compose.otel.yml")
	assert.Contains(t, sshs[0].Script, "'prometheus'")
}
