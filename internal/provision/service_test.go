package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeExec struct {
	calls     [][]string
	failFirst error
}

func (f *fakeExec) RunStream(_ context.Context, _ command.StreamOptions, name string, args ...string) error {
	f.calls = append(f.calls, append([]string{name}, args...))
	if f.failFirst != nil && len(f.calls) == 1 {
		err := f.failFirst
		f.failFirst = nil
		return err
	}
	return nil
}

func newTestService(t *testing.T) (*Service, *fakeExec) {
	t.Helper()
	fe := &fakeExec{}
	svc := NewService(project.At("/home/me/domus"), console.Streams{})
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
	assert.Contains(t, args, "-i /home/me/domus/deploy/provision/vps/ansible/inventory.ini")
	assert.Contains(t, args, "/home/me/domus/deploy/provision/vps/ansible/roles/vps/playbook.yml")
	assert.NotContains(t, args, "--extra-vars")
}

func TestRunInstallsCollectionsWhenRequirementsExist(t *testing.T) {
	root := t.TempDir()
	requirements := filepath.Join(root, "deploy", "provision", "vps", "ansible", "requirements.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(requirements), 0o755))
	require.NoError(t, os.WriteFile(requirements, []byte("collections: []\n"), 0o644))

	fe := &fakeExec{}
	svc := NewService(project.At(root), console.Streams{})
	svc.Exec = fe

	require.NoError(t, svc.Run(context.Background(), "vps", false))

	require.Len(t, fe.calls, 2)
	assert.Equal(t,
		[]string{"ansible-galaxy", "collection", "install", "-r", requirements},
		fe.calls[0],
	)
	assert.Equal(t, "ansible-playbook", fe.calls[1][0])
}

func TestRunFailsWhenCollectionInstallFails(t *testing.T) {
	root := t.TempDir()
	requirements := filepath.Join(root, "deploy", "provision", "vps", "ansible", "requirements.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(requirements), 0o755))
	require.NoError(t, os.WriteFile(requirements, []byte("collections: []\n"), 0o644))

	fe := &fakeExec{failFirst: errors.New("galaxy exploded")}
	svc := NewService(project.At(root), console.Streams{})
	svc.Exec = fe

	err := svc.Run(context.Background(), "vps", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "installing ansible collections")
	assert.Len(t, fe.calls, 1) // playbook never ran
}

func TestRunHomelabBootstrap(t *testing.T) {
	svc, fe := newTestService(t)

	require.NoError(t, svc.Run(context.Background(), "homelab", true))

	require.Len(t, fe.calls, 1)
	args := strings.Join(fe.calls[0], " ")
	assert.Contains(t, args, "/home/me/domus/deploy/provision/homelab/ansible/playbook.yml")
	assert.Contains(t, args, "--extra-vars ansible_user=root ansible_port=22")
}

func TestRunUnknownTarget(t *testing.T) {
	svc, fe := newTestService(t)

	err := svc.Run(context.Background(), "laptop", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown provisioning target")
	assert.Empty(t, fe.calls)
}
