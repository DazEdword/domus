package command

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildEnvMergesWithProcessEnv(t *testing.T) {
	t.Setenv("EXISTING_VAR", "existing_value")

	result := buildEnv(map[string]string{
		"NEW_VAR": "new_value",
	})

	foundExisting := false
	foundNew := false
	for _, e := range result {
		if e == "EXISTING_VAR=existing_value" {
			foundExisting = true
		}
		if e == "NEW_VAR=new_value" {
			foundNew = true
		}
	}
	assert.True(t, foundExisting, "process env should be preserved")
	assert.True(t, foundNew, "new env var should be added")
}

func TestBuildEnvOverridesProcessEnv(t *testing.T) {
	t.Setenv("OVERRIDE_VAR", "original")

	result := buildEnv(map[string]string{
		"OVERRIDE_VAR": "overridden",
	})

	found := false
	for _, e := range result {
		if e == "OVERRIDE_VAR=overridden" {
			found = true
			break
		}
	}
	assert.True(t, found, "provided env should be appended")
}

func TestBuildEnvEmpty(t *testing.T) {
	result := buildEnv(nil)
	// Should still contain process environment
	assert.NotEmpty(t, result)
}

func TestManagerRunSuccess(t *testing.T) {
	m := &Manager{}
	err := m.Run(context.Background(), "true")
	assert.NoError(t, err)
}

func TestManagerRunFailure(t *testing.T) {
	m := &Manager{}
	err := m.Run(context.Background(), "false")
	assert.Error(t, err)
}

func TestManagerRunIncludesStderr(t *testing.T) {
	m := &Manager{}
	err := m.Run(context.Background(), "sh", "-c", "echo boom >&2; exit 3")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")

	// The exit status remains reachable for callers that inspect it.
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 3, exitErr.ExitCode())
}

func TestExitCode(t *testing.T) {
	m := &Manager{}
	err := m.Run(context.Background(), "sh", "-c", "exit 200")
	require.Error(t, err)
	assert.Equal(t, 200, ExitCode(err))

	// Non-exit errors (and nil) have no code to report.
	assert.Equal(t, -1, ExitCode(nil))
	assert.Equal(t, -1, ExitCode(errors.New("exec: not found")))
}

func TestRunWithEnvIncludesStderr(t *testing.T) {
	m := &Manager{}
	err := m.RunWithEnv(context.Background(), map[string]string{"MARKER": "m"}, "sh",
		"-c", "echo oops $MARKER >&2; exit 1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "oops m")
}

func TestManagerRunWithOutput(t *testing.T) {
	m := &Manager{}
	output, err := m.RunWithOutput(context.Background(), "echo", "hello world")
	require.NoError(t, err)
	assert.Equal(t, "hello world\n", output)
}

func TestManagerRunWithOutputCapturesStderr(t *testing.T) {
	m := &Manager{}
	_, err := m.RunWithOutput(context.Background(), "sh", "-c", "echo error_msg >&2; exit 1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "error_msg")
}

func TestManagerRunWithEnv(t *testing.T) {
	m := &Manager{}
	err := m.RunWithEnv(context.Background(), map[string]string{"TEST_VAR": "test_value"}, "sh", "-c", "test $TEST_VAR = test_value")
	assert.NoError(t, err)
}

func TestManagerRunWithEnvAndOutput(t *testing.T) {
	m := &Manager{}
	output, err := m.RunWithEnvAndOutput(context.Background(), map[string]string{"MSG": "from_env"}, "sh", "-c", "echo $MSG")
	require.NoError(t, err)
	assert.Equal(t, "from_env\n", output)
}

func TestManagerRunWithEnvAndOutputFailure(t *testing.T) {
	m := &Manager{}
	_, err := m.RunWithEnvAndOutput(context.Background(), nil, "sh", "-c", "exit 42")
	require.Error(t, err)
}

func TestManagerRespectsDir(t *testing.T) {
	tmpDir := t.TempDir()
	m := &Manager{Dir: tmpDir}

	output, err := m.RunWithOutput(context.Background(), "pwd")
	require.NoError(t, err)
	// pwd output includes trailing newline
	assert.Equal(t, tmpDir+"\n", output)
}

func TestManagerContextCancellation(t *testing.T) {
	m := &Manager{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := m.Run(ctx, "sleep", "10")
	assert.Error(t, err)
}

func TestRunWithEnvLeaksProcessEnv(t *testing.T) {
	m := &Manager{}

	// Set a process env var
	t.Setenv("PROCESS_VAR", "process_value")

	// Verify it leaks into child processes (documents current behavior)
	allOutput, err := m.RunWithEnvAndOutput(context.Background(), map[string]string{"EXPECTED": "yes"}, "sh", "-c", "env")
	require.NoError(t, err)
	assert.Contains(t, allOutput, "PROCESS_VAR=process_value")
}

func TestRunCmdSuccess(t *testing.T) {
	cmd := exec.Command("echo", "hello")
	output, err := runCmd(cmd)
	require.NoError(t, err)
	assert.Equal(t, "hello\n", output)
}

func TestRunCmdFailureIncludesStderr(t *testing.T) {
	cmd := exec.Command("sh", "-c", "echo failure_reason >&2; exit 1")
	_, err := runCmd(cmd)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failure_reason")
}

func TestRunCmdStdoutPreservedOnFailure(t *testing.T) {
	cmd := exec.Command("sh", "-c", "echo stdout_data; echo err_data >&2; exit 1")
	output, err := runCmd(cmd)
	require.Error(t, err)
	assert.Equal(t, "stdout_data\n", output)
	assert.Contains(t, err.Error(), "err_data")
}

func TestRunCmdEmptyOutput(t *testing.T) {
	cmd := exec.Command("true")
	output, err := runCmd(cmd)
	require.NoError(t, err)
	assert.Empty(t, strings.TrimSpace(output))
}

func TestRunStreamWritesToStreams(t *testing.T) {
	var stdout strings.Builder
	r := &Manager{Dir: t.TempDir()}

	err := r.RunStream(context.Background(), StreamOptions{Stdout: &stdout}, "echo", "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello\n", stdout.String())
}

func TestRunStreamPassesEnv(t *testing.T) {
	var stdout strings.Builder
	r := &Manager{Dir: t.TempDir()}

	err := r.RunStream(context.Background(), StreamOptions{
		Env:    map[string]string{"MY_VAR": "my-value"},
		Stdout: &stdout,
	}, "sh", "-c", "echo $MY_VAR")
	require.NoError(t, err)
	assert.Equal(t, "my-value\n", stdout.String())
}

func TestRunStreamErrorOnFailure(t *testing.T) {
	r := &Manager{Dir: t.TempDir()}

	err := r.RunStream(context.Background(), StreamOptions{}, "false")
	require.Error(t, err)
}

func TestRemoteCommandFormat(t *testing.T) {
	cmd := RemoteCommand(map[string]string{"FOO": "bar baz"}, "docker", "ps", "-a")

	assert.Contains(t, cmd, `FOO='bar baz'`)
	assert.Contains(t, cmd, `docker 'ps' '-a'`)
}

func TestRemoteCommandPreservesMultilineValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell required")
	}

	pem := "-----BEGIN PRIVATE KEY-----\nMIIBv2Junk\n-----END PRIVATE KEY-----\n"
	cmd := RemoteCommand(map[string]string{"KEY": pem}, "sh", "-c", `printf %s "$KEY"`)

	out, err := exec.Command("sh", "-c", cmd).Output()
	require.NoError(t, err)
	assert.Equal(t, pem, string(out))
}

func TestRemoteCommandEscapesSingleQuotes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell required")
	}

	cmd := RemoteCommand(map[string]string{"KEY": "it's $HOME `x`"}, "sh", "-c", `printf %s "$KEY"`)

	out, err := exec.Command("sh", "-c", cmd).Output()
	require.NoError(t, err)
	assert.Equal(t, "it's $HOME `x`", string(out))
}
