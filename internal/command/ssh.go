package command

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// RemoteTarget identifies an SSH endpoint.
type RemoteTarget struct {
	User string
	Host string
	Port string // empty means the ssh client default
}

// String renders the user@host address form.
func (t RemoteTarget) String() string {
	return fmt.Sprintf("%s@%s", t.User, t.Host)
}

// RsyncHost brackets IPv6 addresses for rsync target strings.
func (t RemoteTarget) RsyncHost() string {
	if strings.Contains(t.Host, ":") {
		return "[" + t.Host + "]"
	}
	return t.Host
}

// DockerHost renders the Docker CLI -H connection string for a remote
// daemon. The port MUST be carried in the URL: docker's ssh:// connection
// helper spawns a bare ssh invocation with no -p flag, so an omitted port
// silently falls back to 22 — dead on any host whose SSH was migrated.
func (t RemoteTarget) DockerHost() string {
	if t.Port != "" {
		return "ssh://" + t.User + "@" + t.RsyncHost() + ":" + t.Port
	}
	return "ssh://" + t.String()
}

// RemoteExecutor runs commands and copies files on a remote host over SSH.
// It is the single gateway for remote operations; deploy code should never
// build ssh/rsync argv itself.
type RemoteExecutor interface {
	// Run executes a raw shell script on the remote host, discarding output.
	Run(ctx context.Context, t RemoteTarget, script string) error
	// Output executes a raw shell script and captures its stdout.
	Output(ctx context.Context, t RemoteTarget, script string) (string, error)
	// RunStream executes a raw shell script with IO wired to opts.
	// A remote TTY is requested when opts.Stdin is non-nil.
	RunStream(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error
	// RsyncTo copies src into the remote directory dstDir. The extra args
	// are inserted before the -e/endpoint flags (e.g. --delete, --exclude=...).
	RsyncTo(ctx context.Context, t RemoteTarget, opts StreamOptions, src, dstDir string, extra ...string) error
}

// SSH is a RemoteExecutor backed by the system OpenSSH client binary.
// Connection sharing, auth, and host-key verification are delegated to
// ~/.ssh/config; no -o overrides are injected so user config wins.
type SSH struct {
	// Bin overrides the ssh executable. Empty means "ssh".
	Bin string
	// RsyncBin overrides the rsync executable. Empty means "rsync".
	RsyncBin string
}

var _ RemoteExecutor = (*SSH)(nil)

func (s *SSH) sshBin() string {
	if s.Bin != "" {
		return s.Bin
	}
	return "ssh"
}

func (s *SSH) rsyncBin() string {
	if s.RsyncBin != "" {
		return s.RsyncBin
	}
	return "rsync"
}

// connectionArgs returns the ssh argv up to (but excluding) the remote command.
func (s *SSH) connectionArgs(t RemoteTarget, tty bool) []string {
	var args []string
	if t.Port != "" {
		args = append(args, "-p", t.Port)
	}
	if tty {
		args = append(args, "-t")
	}
	return append(args, t.String())
}

// buildSSHCommand wires an ssh invocation for the given script and stream opts.
func (s *SSH) buildSSHCommand(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, s.sshBin(), append(s.connectionArgs(t, opts.Stdin != nil), script)...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd
}

func (s *SSH) Run(ctx context.Context, t RemoteTarget, script string) error {
	cmd := s.buildSSHCommand(ctx, t, StreamOptions{}, script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// The reason ssh refused (host key, auth, network) lives in
		// stderr; dropping it turns fixable refusals into mystery
		// silences upstream.
		return commandError(err, stderr.String())
	}
	return nil
}

func (s *SSH) Output(ctx context.Context, t RemoteTarget, script string) (string, error) {
	return runCmd(s.buildSSHCommand(ctx, t, StreamOptions{}, script))
}

func (s *SSH) RunStream(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error {
	return s.buildSSHCommand(ctx, t, opts, script).Run()
}

func (s *SSH) RsyncTo(ctx context.Context, t RemoteTarget, opts StreamOptions, src, dstDir string, extra ...string) error {
	args := []string{"-avz", "--no-g"}
	args = append(args, extra...)
	args = append(args, "-e", "ssh -p "+t.Port)
	args = append(args, src, fmt.Sprintf("%s@%s:%s", t.User, t.RsyncHost(), dstDir))

	cmd := exec.CommandContext(ctx, s.rsyncBin(), args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd.Run()
}

// RemoteCommand builds a shell-safe remote command string: an optional
// KEY='value' environment prefix followed by the command and quoted args.
func RemoteCommand(env map[string]string, name string, args ...string) string {
	var cmdParts []string
	for k, v := range env {
		// Quote each value to prevent shell interpretation of metacharacters
		cmdParts = append(cmdParts, fmt.Sprintf("%s=%s", k, shellQuote(v)))
	}
	cmdParts = append(cmdParts, name)
	for _, a := range args {
		// Quote each argument to prevent shell injection
		cmdParts = append(cmdParts, shellQuote(a))
	}
	return strings.Join(cmdParts, " ")
}

// shellQuote wraps s in single quotes so POSIX shells treat it as a literal.
// Unlike Go's %q, embedded newlines survive verbatim (required for multi-line
// values such as PEM keys); inner single quotes use the '\” idiom.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
