package command

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func TestSecretScriptFormat(t *testing.T) {
	script := SecretScript(map[string]string{
		"ZED":   "z",
		"ALPHA": "a b",
	}, "docker", "compose", "up", "-d")

	// Sorted keys: the payload is deterministic, so tests (and audits)
	// can pin it byte-for-byte.
	assert.Equal(t,
		"export ALPHA='a b'\n"+
			"export ZED='z'\n"+
			"exec docker 'compose' 'up' '-d'", script,
		"no trailing newline: callers may append shell syntax; the builders terminate it")
}

func TestSecretScriptRoundTripsThroughStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell required")
	}

	pem := "-----BEGIN PRIVATE KEY-----\nMIIBv2Junk\n-----END PRIVATE KEY-----\n"
	tricky := "it's $HOME `x` and a\\b"
	script := SecretScript(map[string]string{"KEY": pem, "TRICKY": tricky},
		"sh", "-c", `printf '%s|%s' "$KEY" "$TRICKY"`)

	// sh -s is exactly what the pipeline runs remotely; feeding the script
	// through stdin here proves the delivery shape preserves every value
	// verbatim — quotes, newlines, and metacharacters intact.
	cmd := exec.Command("sh", "-s")
	cmd.Stdin = strings.NewReader(script + "\n")
	out, err := cmd.Output()
	require.NoError(t, err)
	assert.Equal(t, pem+"|"+tricky, string(out))
}

func TestSSHBuildPipelineCommand(t *testing.T) {
	s := &SSH{}
	const secret = "hunter2"

	cmd := s.buildPipelineCommand(context.Background(),
		RemoteTarget{User: "testuser", Host: "example.com", Port: "2222"},
		StreamOptions{},
		SecretScript(map[string]string{"TOKEN": secret}, "docker", "compose", "up"))

	// The whole point: argv is the fixed literal pipeline, the secret
	// lives only in the stdin payload.
	assert.Equal(t, []string{"ssh", "-p", "2222", "testuser@example.com", "sh", "-s"}, cmd.Args)
	assert.NotContains(t, strings.Join(cmd.Args, " "), secret)
	assert.NotContains(t, cmd.Args, "-t", "stdin is the script, not a user: never a TTY")

	require.NotNil(t, cmd.Stdin)
	payload, err := io.ReadAll(cmd.Stdin)
	require.NoError(t, err)
	assert.Contains(t, string(payload), "export TOKEN='hunter2'")
	assert.True(t, strings.HasSuffix(string(payload), "\n"), "payload is newline-terminated")
}

func TestSSHPutRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell required")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "domus 'odd'.env")

	// putScript is the exact remote half of Put; running it locally proves
	// the quoting survives hostile paths and that umask lands on the file.
	cmd := exec.Command("sh", "-c", putScript(path))
	cmd.Stdin = strings.NewReader("export A='b b'\n")
	require.NoError(t, cmd.Run())

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "export A='b b'\n", string(b))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "077 umask must stick")
}
