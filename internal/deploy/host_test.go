package deploy

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedRemote answers each ssh script from a failure table: any
// script containing the key errors. Silence is recorded, not thrown —
// the HostInfo contract treats a failed dial as a verdict.
type scriptedRemote struct {
	calls    []string
	failFor  map[string]bool
	failWith error // error handed back for failed scripts (default: an ssh exit)
}

func (f *scriptedRemote) fail(script string) bool {
	f.calls = append(f.calls, script)
	for needle, doomed := range f.failFor {
		if doomed && strings.Contains(script, needle) {
			return true
		}
	}
	return false
}

func (f *scriptedRemote) errFor(script string) error {
	if !f.fail(script) {
		return nil
	}
	if f.failWith != nil {
		return f.failWith
	}
	return errors.New("exit status 255")
}

func (f *scriptedRemote) Run(_ context.Context, _ command.RemoteTarget, script string) error {
	return f.errFor(script)
}

func (f *scriptedRemote) Output(_ context.Context, _ command.RemoteTarget, script string) (string, error) {
	return "", f.errFor(script)
}

func (f *scriptedRemote) RunStream(_ context.Context, _ command.RemoteTarget, _ command.StreamOptions, script string) error {
	return f.errFor(script)
}

func (f *scriptedRemote) RsyncTo(_ context.Context, _ command.RemoteTarget, _ command.StreamOptions, _, _ string, _ ...string) error {
	return nil
}

func hostInfoService(t *testing.T, remote command.RemoteExecutor) *Service {
	t.Helper()

	svc, _, _, _, _ := newTestService(t, remoteDeployYAML)
	svc.Remote = remote
	return svc
}

func TestHostInfoLocalAnswersTrivially(t *testing.T) {
	remote := &scriptedRemote{}
	info, err := hostInfoService(t, remote).HostInfo(context.Background(), "dev")

	require.NoError(t, err)
	assert.False(t, info.Remote, "this machine is the host")
	assert.True(t, info.SSH)
	assert.True(t, info.Docker)
	assert.Empty(t, remote.calls, "nothing is dialled")
}

func TestHostInfoRemote(t *testing.T) {
	t.Run("provisioned host answers both dials", func(t *testing.T) {
		remote := &scriptedRemote{}
		info, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.NoError(t, err)
		assert.Equal(t, HostInfo{Remote: true, SSH: true, Docker: true}, info)
		require.Len(t, remote.calls, 2)
		assert.Contains(t, remote.calls[1], "docker info")
	})

	t.Run("ssh silence is a verdict, not an error", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		info, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.NoError(t, err, "a refused dial tells us something real")
		assert.False(t, info.SSH)
		assert.Len(t, remote.calls, 1, "the docker question is never asked blind")
	})

	t.Run("reachable host without docker", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"docker info": true}}
		info, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.NoError(t, err)
		assert.Equal(t, HostInfo{Remote: true, SSH: true, Docker: false}, info,
			"this is the exact shape of a fresh, unprovisioned VPS")
	})

	t.Run("a missing ssh client is a fault, not silence", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true},
			failWith: &exec.Error{Name: "ssh", Err: exec.ErrNotFound}}
		_, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot run the ssh dial")
	})

	t.Run("a spent context is an error — we never got an answer", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		_, err := hostInfoService(t, remote).HostInfo(ctx, "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "did not finish")
	})
}
