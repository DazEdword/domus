package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

//go:generate mockgen -source=runner.go -destination=mock_runner.go -package=command Runner

type Runner interface {
	Run(ctx context.Context, name string, args ...string) error
	RunWithOutput(ctx context.Context, name string, args ...string) (string, error)
	RunWithEnv(ctx context.Context, env map[string]string, name string, args ...string) error
	RunWithEnvAndOutput(ctx context.Context, env map[string]string, name string, args ...string) (string, error)
}

type Manager struct {
	Dir string
}

// commandError wraps a failed exec error with the subprocess's stderr (when
// there was any) so callers surface WHY a command failed, not just its exit
// code. This is the single error shape every Manager method returns.
func commandError(err error, stderr string) error {
	if stderr != "" {
		return fmt.Errorf("command failed: %w: %s", err, strings.TrimSpace(stderr))
	}
	return fmt.Errorf("command failed: %w", err)
}

func ExitCode(err error) int {
	var status interface{ ExitCode() int }
	if errors.As(err, &status) {
		return status.ExitCode()
	}
	return -1
}

// runCmd executes the command and captures stdout/stderr.
// On failure, stderr is appended to the error if available.
func runCmd(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	output := stdout.String()
	if err != nil {
		return output, commandError(err, stderr.String())
	}
	return output, nil
}

func (r *Manager) Run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return commandError(err, stderr.String())
	}
	return nil
}

func (r *Manager) RunWithOutput(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.Dir
	return runCmd(cmd)
}

// buildEnv merges the provided env map into the current process environment.
func buildEnv(env map[string]string) []string {
	envSlice := os.Environ()
	for k, v := range env {
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}
	return envSlice
}

func (r *Manager) RunWithEnv(ctx context.Context, env map[string]string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.Dir
	cmd.Env = buildEnv(env)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return commandError(err, stderr.String())
	}
	return nil
}

func (r *Manager) RunWithEnvAndOutput(ctx context.Context, env map[string]string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.Dir
	cmd.Env = buildEnv(env)
	return runCmd(cmd)
}

// StreamOptions configures streaming execution: the command's IO is wired to
// the provided streams instead of being captured.
type StreamOptions struct {
	Env    map[string]string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// RunStream executes a command with its IO connected to the given streams.
// Suitable for long-running, interactive, or log-following commands.
func (r *Manager) RunStream(ctx context.Context, opts StreamOptions, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.Dir
	if opts.Env != nil {
		cmd.Env = buildEnv(opts.Env)
	}
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd.Run()
}
