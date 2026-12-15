package deploy

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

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

func (f *scriptedRemote) RunPipeline(_ context.Context, _ command.RemoteTarget, _ command.StreamOptions, script string) error {
	return f.errFor(script)
}

func (f *scriptedRemote) OutputPipeline(_ context.Context, _ command.RemoteTarget, script string) (string, error) {
	return "", f.errFor(script)
}

func (f *scriptedRemote) Put(_ context.Context, _ command.RemoteTarget, path string, content io.Reader) error {
	f.calls = append(f.calls, "put "+path)
	_, err := io.Copy(io.Discard, content)
	return err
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

	t.Run("a spent probe deadline IS the answer: silence, not a fault", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		<-ctx.Done()
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		info, err := hostInfoService(t, remote).HostInfo(ctx, "prod")

		require.NoError(t, err,
			"the budget is the question — 'did it answer within the deadline' has a real answer: no")
		assert.False(t, info.SSH)
	})

	t.Run("reachable host without docker", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"docker info": true}}
		info, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.NoError(t, err)
		assert.Equal(t, HostInfo{Remote: true, SSH: true, Docker: false}, info,
			"this is the exact shape of a fresh, unprovisioned VPS")
	})

	t.Run("an untrusted host key ships its own remedy", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true},
			failWith: errors.New("command failed: exit status 255: Host key verification failed.")}
		info, err := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		require.NoError(t, err, "still a fact: the probe learned WHY nothing connected")
		assert.False(t, info.SSH)
		assert.Contains(t, info.SSHNote, "host key is not trusted yet")
		assert.Contains(t, info.SSHNote, "ssh -p 2222 testuser@2001:db8::1",
			"the remedy is the exact command the human must run once")
	})

	t.Run("a changed host key names ssh-keygen -R", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true},
			failWith: errors.New("command failed: exit status 255: Host key verification failed: " +
				"REMOTE HOST IDENTIFICATION HAS CHANGED")}
		info, _ := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		assert.Contains(t, info.SSHNote, "ssh-keygen -R 2001:db8::1")
	})

	t.Run("plain network silence stays terse", func(t *testing.T) {
		remote := &scriptedRemote{failFor: map[string]bool{"true": true}}
		info, _ := hostInfoService(t, remote).HostInfo(context.Background(), "prod")

		assert.Empty(t, info.SSHNote)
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

// freshRemote answers by dial identity: a doomed identity's ssh exits 255,
// every other dial succeeds. It records each RemoteTarget it saw — the
// bootstrap dial is judged by WHO it dials, not what it runs.
type freshRemote struct {
	calls   []command.RemoteTarget
	doomed  map[string]bool
	failErr error // when set, failed dials return it instead of an ssh exit
}

func (r *freshRemote) dial(t command.RemoteTarget) error {
	r.calls = append(r.calls, t)
	if !r.doomed[t.User+"@"+t.Host+":"+t.Port] {
		return nil
	}
	if r.failErr != nil {
		return r.failErr
	}
	return errors.New("exit status 255")
}

func (r *freshRemote) Run(_ context.Context, t command.RemoteTarget, _ string) error {
	return r.dial(t)
}

func (r *freshRemote) Output(_ context.Context, t command.RemoteTarget, _ string) (string, error) {
	return "", r.dial(t)
}

func (r *freshRemote) RunStream(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, _ string) error {
	return r.dial(t)
}

func (r *freshRemote) RunPipeline(_ context.Context, t command.RemoteTarget, _ command.StreamOptions, _ string) error {
	return r.dial(t)
}

func (r *freshRemote) OutputPipeline(_ context.Context, t command.RemoteTarget, _ string) (string, error) {
	return "", r.dial(t)
}

func (r *freshRemote) Put(_ context.Context, t command.RemoteTarget, _ string, content io.Reader) error {
	if _, err := io.Copy(io.Discard, content); err != nil {
		return err
	}
	return r.dial(t)
}

func (r *freshRemote) RsyncTo(context.Context, command.RemoteTarget, command.StreamOptions, string, string, ...string) error {
	return nil
}

func TestBootstrapAnswered(t *testing.T) {
	t.Run("a host that takes the root dial answers", func(t *testing.T) {
		remote := &freshRemote{}
		answered, err := hostInfoService(t, remote).BootstrapAnswered(context.Background(), "prod")

		require.NoError(t, err)
		assert.True(t, answered)
		require.Len(t, remote.calls, 1)
		assert.Equal(t, command.RemoteTarget{User: "root", Host: "2001:db8::1", Port: "22"}, remote.calls[0],
			"the documented fresh-host identity, never the project.yaml one")
	})

	t.Run("a refused root dial is a fact, not a fault", func(t *testing.T) {
		remote := &freshRemote{doomed: map[string]bool{"root@2001:db8::1:22": true}}
		answered, err := hostInfoService(t, remote).BootstrapAnswered(context.Background(), "prod")

		require.NoError(t, err)
		assert.False(t, answered)
	})

	t.Run("a spent probe deadline is the answer: silence, not a fault", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		<-ctx.Done()
		remote := &freshRemote{doomed: map[string]bool{"root@2001:db8::1:22": true}}
		answered, err := hostInfoService(t, remote).BootstrapAnswered(ctx, "prod")

		require.NoError(t, err, "the deadline asks 'did it answer in time'; the answer is no")
		assert.False(t, answered)
	})

	t.Run("a local environment has no host to bootstrap", func(t *testing.T) {
		remote := &freshRemote{}
		answered, err := hostInfoService(t, remote).BootstrapAnswered(context.Background(), "dev")

		require.NoError(t, err)
		assert.False(t, answered)
		assert.Empty(t, remote.calls, "nothing is dialled")
	})

	t.Run("a missing ssh client is a fault", func(t *testing.T) {
		remote := &freshRemote{doomed: map[string]bool{"root@2001:db8::1:22": true},
			failErr: &exec.Error{Name: "ssh", Err: exec.ErrNotFound}}
		_, err := hostInfoService(t, remote).BootstrapAnswered(context.Background(), "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot run the root ssh dial")
	})

	t.Run("a spent context is an error — we never got an answer", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		remote := &freshRemote{doomed: map[string]bool{"root@2001:db8::1:22": true}}
		_, err := hostInfoService(t, remote).BootstrapAnswered(ctx, "prod")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "did not finish")
	})
}
