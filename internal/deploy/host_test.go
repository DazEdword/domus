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
// the HostFacts contract treats a failed dial as a verdict.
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

func hostFactsService(t *testing.T, remote command.RemoteExecutor) *Service {
	t.Helper()

	svc, _, _, _, _ := newTestService(t, remoteDeployYAML)
	svc.Remote = remote
	return svc
}

func TestHostFactsLocalAnswersTrivially(t *testing.T) {
	remote := &scriptedRemote{}
	facts, err := hostFactsService(t, remote).HostFacts(context.Background(), "dev")

	require.NoError(t, err)
	assert.True(t, facts.SSH)
	assert.True(t, facts.Docker)
	assert.Empty(t, remote.calls, "this machine is the host: nothing is dialled")
}

func TestHostFactsRemote(t *testing.T) {
	t.Run("provisioned host answers both dials", func(t *testing.T) {
		remote := &scriptedRemote{}
		facts, err := hostFactsService(t, remote).HostFacts(context.Background(), "prod")

		require.NoError(t, err)
		assert.Equal(t, HostFacts{SSH: true, Docker: true}, facts)
		require.Len(t, remote.calls, 2)
		assert.Contains(t, remote.calls[1], "docker info")
	})

	t.Run("ssh silence is a verdict, not an error", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		facts, err := hostFactsService(t, remote).HostFacts(context.Background(), "prod")

		require.NoError(t, err, "a refused dial tells us something real")
		assert.False(t, facts.SSH)
		assert.Len(t, remote.calls, 1, "the docker question is never asked blind")
	})

	t.Run("reachable host without docker", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"docker info": true}}
		facts, err := hostFactsService(t, remote).HostFacts(context.Background(), "prod")

		require.NoError(t, err)
		assert.Equal(t, HostFacts{SSH: true, Docker: false}, facts,
			"this is the exact shape of a fresh, unprovisioned VPS")
	})

	t.Run("a missing ssh client is a fault, not silence", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true},
			failWith: &exec.Error{Name: "ssh", Err: exec.ErrNotFound}}
		_, err := hostFactsService(t, remote).HostFacts(context.Background(), "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot run the ssh dial")
	})

	t.Run("a spent context is an error — we never got an answer", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		_, err := hostFactsService(t, remote).HostFacts(ctx, "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "did not finish")
	})
}
