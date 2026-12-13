package command

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemoteTargetString(t *testing.T) {
	two := RemoteTarget{User: "testuser", Host: "2001:db8::1"}
	assert.Equal(t, "testuser@2001:db8::1", two.String())
}

func TestRemoteTargetRsyncHost(t *testing.T) {
	cases := []struct {
		name string
		host string
		want string
	}{
		{"ipv4", "192.0.2.75", "192.0.2.75"},
		{"hostname", "vps.example.com", "vps.example.com"},
		{"ipv6 bracketed", "2001:db8::1", "[2001:db8::1]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt := RemoteTarget{User: "u", Host: tc.host}
			assert.Equal(t, tc.want, tt.RsyncHost())
		})
	}
}

func TestRemoteTargetDockerHost(t *testing.T) {
	// Port and IPv6 brackets are mandatory: docker's ssh helper starts a
	// bare ssh with no -p, so a dropped port silently means 22.
	tt := RemoteTarget{User: "testuser", Host: "2001:db8::1", Port: "2222"}
	assert.Equal(t, "ssh://testuser@[2001:db8::1]:2222", tt.DockerHost())

	noPort := RemoteTarget{User: "testuser", Host: "vps.example.com"}
	assert.Equal(t, "ssh://testuser@vps.example.com", noPort.DockerHost())
}

func TestSSHRsyncArgv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX rsync shim required")
	}

	s := &SSH{RsyncBin: "echo"}
	var out strings.Builder
	tt := RemoteTarget{User: "testuser", Host: "2001:db8::1", Port: "2222"}

	err := s.RsyncTo(context.Background(), tt, StreamOptions{Stdout: &out},
		"/src/", "/opt/testproject/", "--delete", "--exclude=.git")
	require.NoError(t, err)

	line := out.String()
	assert.Contains(t, line, "-avz --no-g --delete --exclude=.git")
	assert.Contains(t, line, "-e ssh -p 2222")
	assert.Contains(t, line, "testuser@[2001:db8::1]:/opt/testproject/")
}

func TestSSHBuildCommandArgv(t *testing.T) {
	s := &SSH{}

	t.Run("plain script", func(t *testing.T) {
		cmd := s.buildSSHCommand(context.Background(),
			RemoteTarget{User: "testuser", Host: "example.com"}, StreamOptions{}, "docker ps")
		assert.Equal(t, []string{"ssh", "testuser@example.com", "docker ps"}, cmd.Args)
	})

	t.Run("port", func(t *testing.T) {
		cmd := s.buildSSHCommand(context.Background(),
			RemoteTarget{User: "testuser", Host: "example.com", Port: "2222"}, StreamOptions{}, "docker ps")
		assert.Equal(t, []string{"ssh", "-p", "2222", "testuser@example.com", "docker ps"}, cmd.Args)
	})

	t.Run("tty requested with stdin", func(t *testing.T) {
		cmd := s.buildSSHCommand(context.Background(),
			RemoteTarget{User: "testuser", Host: "example.com", Port: "2222"},
			StreamOptions{Stdin: strings.NewReader("")}, "sh")
		assert.Equal(t, []string{"ssh", "-p", "2222", "-t", "testuser@example.com", "sh"}, cmd.Args)
	})

	t.Run("no tty without stdin", func(t *testing.T) {
		cmd := s.buildSSHCommand(context.Background(),
			RemoteTarget{User: "testuser", Host: "example.com"}, StreamOptions{}, "sh")
		assert.NotContains(t, cmd.Args, "-t")
	})
}

func TestSSHRunMissingServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ssh required")
	}
	s := &SSH{}
	err := s.Run(context.Background(), RemoteTarget{User: "nobody", Host: "127.0.0.1", Port: "1"}, "echo test")
	require.Error(t, err)
}
