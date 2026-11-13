package provision

import (
	"context"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeExec struct {
	calls [][]string
}

func (f *fakeExec) RunStream(_ context.Context, _ command.StreamOptions, name string, args ...string) error {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil
}

func newTestService(t *testing.T) (*Service, *fakeExec) {
	t.Helper()
	fe := &fakeExec{}
	svc := NewService(project.At("/home/me/akalule"), console.Streams{})
	svc.Exec = fe
	return svc, fe
}

func TestPlanVPS(t *testing.T) {
	svc, _ := newTestService(t)

	plan, err := svc.Plan("vps", false)
	require.NoError(t, err)
	assert.Equal(t, "vps", plan.Target)
	assert.Equal(t, "VPS", plan.DisplayName)
	assert.False(t, plan.Bootstrap)
	assert.Equal(t, "Requires root SSH on port 22", plan.Hint)
}

func TestPlanHomelabBootstrap(t *testing.T) {
	svc, _ := newTestService(t)

	plan, err := svc.Plan("homelab", true)
	require.NoError(t, err)
	assert.Equal(t, "homelab server", plan.DisplayName)
	assert.True(t, plan.Bootstrap)
}

func TestPlanUnknownTarget(t *testing.T) {
	svc, _ := newTestService(t)

	_, err := svc.Plan("laptop", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown provisioning target")
}

func TestRunVPSPlaybook(t *testing.T) {
	svc, fe := newTestService(t)

	require.NoError(t, svc.Run(context.Background(), "vps", false))

	require.Len(t, fe.calls, 1)
	args := strings.Join(fe.calls[0], " ")
	assert.Contains(t, args, "ansible-playbook")
	assert.Contains(t, args, "-i /home/me/akalule/deploy/provision/vps/ansible/inventory.ini")
	assert.Contains(t, args, "/home/me/akalule/deploy/provision/vps/ansible/roles/vps/playbook.yml")
	assert.NotContains(t, args, "--extra-vars")
}

func TestRunHomelabBootstrap(t *testing.T) {
	svc, fe := newTestService(t)

	require.NoError(t, svc.Run(context.Background(), "homelab", true))

	require.Len(t, fe.calls, 1)
	args := strings.Join(fe.calls[0], " ")
	assert.Contains(t, args, "/home/me/akalule/deploy/provision/homelab/ansible/playbook.yml")
	assert.Contains(t, args, "--extra-vars ansible_user=ed ansible_port=22")
}

func TestRunUnknownTarget(t *testing.T) {
	svc, fe := newTestService(t)

	err := svc.Run(context.Background(), "laptop", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown provisioning target")
	assert.Empty(t, fe.calls)
}
