package app

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeIdentityRemote answers by SSH identity: a doomed identity's ssh exits
// 255 (refused — a fact), every other dial succeeds. It records who was
// dialled, in order, because the identity ladder is exactly about that.
type fakeIdentityRemote struct {
	calls   []command.RemoteTarget
	doomed  map[string]bool
	failErr error // when set, failed dials return it instead of an ssh exit
}

func (r *fakeIdentityRemote) dial(t command.RemoteTarget) error {
	r.calls = append(r.calls, t)
	if !r.doomed[t.User+"@"+t.Host+":"+t.Port] {
		return nil
	}
	if r.failErr != nil {
		return r.failErr
	}
	return errors.New("exit status 255")
}

func (r *fakeIdentityRemote) Run(_ context.Context, t command.RemoteTarget, _ string) error {
	return r.dial(t)
}

func (r *fakeIdentityRemote) Output(_ context.Context, t command.RemoteTarget, _ string) (string, error) {
	return "", r.dial(t)
}

func (r *fakeIdentityRemote) RunStream(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, _ string) error {
	return r.dial(t)
}

func (r *fakeIdentityRemote) RunPipeline(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, _ string) error {
	return r.dial(t)
}

func (r *fakeIdentityRemote) OutputPipeline(_ context.Context, t command.RemoteTarget, _ string) (string, error) {
	return "", r.dial(t)
}

func (r *fakeIdentityRemote) Put(_ context.Context, t command.RemoteTarget, _ string, content io.Reader) error {
	if _, err := io.Copy(io.Discard, content); err != nil {
		return err
	}
	return r.dial(t)
}

func (r *fakeIdentityRemote) RsyncTo(context.Context, command.RemoteTarget, command.StreamOptions, string, string, ...string) error {
	return nil
}

func ladderService(t *testing.T, remote command.RemoteExecutor) *deploy.Service {
	t.Helper()
	svc := deploy.NewService(project.At(fakeProject(t)), nil, console.Streams{})
	svc.Remote = remote
	return svc
}

func TestDetectFreshHost(t *testing.T) {
	const (
		deployID = "testuser@2001:db8::1:2222" // fakeProject's prod identity
		bootID   = "root@2001:db8::1:22"       // the documented fresh-host identity
	)

	t.Run("a reachable deploy identity needs no switch", func(t *testing.T) {
		remote := &fakeIdentityRemote{}
		v := detectFreshHost(context.Background(), ladderService(t, remote), "prod")

		assert.False(t, v.bootstrap)
		assert.Empty(t, v.warning)
	})

	t.Run("only root on 22 answers: steer into bootstrap", func(t *testing.T) {
		remote := &fakeIdentityRemote{doomed: map[string]bool{deployID: true}}
		v := detectFreshHost(context.Background(), ladderService(t, remote), "prod")

		assert.True(t, v.bootstrap, "a host that answers root:22 and not the deploy identity is fresh")
		require.NotEmpty(t, v.warning)
		assert.Contains(t, v.warning, "detection:")
		assert.Contains(t, v.warning, deployID)
		require.Len(t, remote.calls, 2, "deploy identity first, bootstrap second")
		assert.Equal(t, bootID,
			remote.calls[1].User+"@"+remote.calls[1].Host+":"+remote.calls[1].Port)
	})

	t.Run("nothing answers: warn, do not switch", func(t *testing.T) {
		remote := &fakeIdentityRemote{doomed: map[string]bool{deployID: true, bootID: true}}
		v := detectFreshHost(context.Background(), ladderService(t, remote), "prod")

		assert.False(t, v.bootstrap, "silence on both identities proves nothing")
		assert.Contains(t, v.warning, "no ssh identity answers "+deployID)
		assert.Contains(t, v.warning, DocsSSH, "the remedy rides in the sentence")
	})

	t.Run("a probe that cannot ask declines to judge", func(t *testing.T) {
		remote := &fakeIdentityRemote{doomed: map[string]bool{deployID: true},
			failErr: &exec.Error{Name: "ssh", Err: exec.ErrNotFound}}
		v := detectFreshHost(context.Background(), ladderService(t, remote), "prod")

		assert.False(t, v.bootstrap)
		assert.Empty(t, v.warning, "the playbook reports its own missing-ssh failure")
	})

	t.Run("local targets skip the ladder", func(t *testing.T) {
		svc := ladderService(t, &fakeIdentityRemote{})
		svc.PreferLocal = true
		v := detectFreshHost(context.Background(), svc, "prod")

		assert.Equal(t, hostVerdict{}, v)
	})

	t.Run("environments without a playbook are never dialled", func(t *testing.T) {
		remote := &fakeIdentityRemote{}
		v := detectFreshHost(context.Background(), ladderService(t, remote), "")

		assert.Equal(t, hostVerdict{}, v)
		assert.Empty(t, remote.calls)
	})
}

// The verb's gate must still run after detection: a declined plan executes
// nothing. The dials land on 127.0.0.1 ports that refuse instantly, so the
// test never burns the probe timeout.
func TestProvisionRunGatesBeforeRunning(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  prod:\n    name: prod\n    remote_host: \"127.0.0.1\"\n    remote_user: testuser\n    remote_port: \"1\"\n"), 0o600))

	ui := &recordingUI{replies: []string{"n"}}
	sess := &Session{Paths: project.At(root), UI: ui}

	// Whether detection lands on the fresh-host switch or the dead-host
	// warning depends on a local sshd answering root on 22 — never the
	// assertion's business. What is: the plan is shown, "n" aborts, and
	// no playbook runs.
	require.NoError(t, ProvisionRun(context.Background(), sess, "vps", ProvisionOptions{}))

	require.Len(t, ui.provisionPlans, 1, "the plan is shown before anything runs")
	assert.Equal(t, "VPS", ui.provisionPlans[0].DisplayName)
	out := ui.output()
	assert.Contains(t, out, "WARN: Aborted.")
}
