package command

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"

	"github.com/dazedword/domus/internal/validate"
)

// RemoteTarget identifies an SSH endpoint.
type RemoteTarget struct {
	User string
	Host string
	Port string // empty means the ssh client default
}

// String renders the user@host address form.
func (t RemoteTarget) String() string {
	if t.User == "" {
		return t.Host
	}
	return t.User + "@" + t.Host
}

// RsyncHost brackets IPv6 addresses for rsync target strings.
func (t RemoteTarget) RsyncHost() string {
	if strings.Contains(t.Host, ":") {
		return "[" + t.Host + "]"
	}
	return t.Host
}

// hostAddress renders the [user@]host form every remote transport needs,
// bracketing an IPv6 literal so a trailing :port cannot read as another
// address group. An empty user is omitted: "@host" is a syntax error, while a
// bare host means the client's default identity.
func (t RemoteTarget) hostAddress() string {
	if t.User == "" {
		return t.RsyncHost()
	}
	return t.User + "@" + t.RsyncHost()
}

// RsyncEndpoint renders the [user@]host:path destination for rsync.
func (t RemoteTarget) RsyncEndpoint(dir string) string {
	return t.hostAddress() + ":" + dir
}

// DockerHost renders the Docker CLI -H connection string for a remote
// daemon. The port MUST be carried in the URL: docker's ssh:// connection
// helper spawns a bare ssh invocation with no -p flag, so an omitted port
// silently falls back to 22 — dead on any host whose SSH was migrated.
func (t RemoteTarget) DockerHost() string {
	host := t.hostAddress()
	if t.Port != "" {
		host += ":" + t.Port
	}
	return "ssh://" + host
}

func (t RemoteTarget) Validate() error {
	if t.User != "" {
		if err := validate.SSHUser(t.User); err != nil {
			return fmt.Errorf("ssh target user %q: %w", t.User, err)
		}
	}
	if err := validate.Host(t.Host); err != nil {
		return fmt.Errorf("ssh target host %q: %w", t.Host, err)
	}
	if t.Port != "" {
		if err := validate.Port(t.Port); err != nil {
			return fmt.Errorf("ssh target port %q: %w", t.Port, err)
		}
	}
	return nil
}

// RemoteExecutor runs commands and copies files on a remote host over SSH.
// It is the single gateway for remote operations; deploy code should never
// build ssh/rsync argv itself.
type RemoteExecutor interface {
	// Run executes a raw shell script on the remote host, discarding output.
	// Scripts travel as ssh argv: they must carry no secret material
	// (see RunPipeline/Put).
	Run(ctx context.Context, t RemoteTarget, script string) error
	// Output executes a raw shell script and captures its stdout.
	Output(ctx context.Context, t RemoteTarget, script string) (string, error)
	// RunStream executes a raw shell script with IO wired to opts.
	// A remote TTY is requested when opts.Stdin is non-nil.
	RunStream(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error
	// RunPipeline streams a script into the remote shell's stdin (sh -s)
	// instead of argv, so it may embed plaintext values. No TTY.
	RunPipeline(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error
	// OutputPipeline is RunPipeline with stdout captured.
	OutputPipeline(ctx context.Context, t RemoteTarget, script string) (string, error)
	// Put streams content into a remote 0600 file at path over the SSH
	// channel; argv holds only the quoted path.
	Put(ctx context.Context, t RemoteTarget, path string, content io.Reader) error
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

// buildSSHCommand wires an ssh invocation for the given script and stream
// opts, refusing a target that is unsafe to hand the ssh binary.
func (s *SSH) buildSSHCommand(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) (*exec.Cmd, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.sshBin(), append(s.connectionArgs(t, opts.Stdin != nil), script)...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd, nil
}

func (s *SSH) Run(ctx context.Context, t RemoteTarget, script string) error {
	cmd, err := s.buildSSHCommand(ctx, t, StreamOptions{}, script)
	if err != nil {
		return err
	}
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
	cmd, err := s.buildSSHCommand(ctx, t, StreamOptions{}, script)
	if err != nil {
		return "", err
	}
	return runCmd(cmd)
}

func (s *SSH) RunStream(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error {
	cmd, err := s.buildSSHCommand(ctx, t, opts, script)
	if err != nil {
		return err
	}
	return cmd.Run()
}

// buildPipelineCommand wires the fixed "sh -s" invocation: the script
// arrives as the remote shell's stdin, never as argv on either side.
func (s *SSH) buildPipelineCommand(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) (*exec.Cmd, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.sshBin(), append(s.connectionArgs(t, false), "sh", "-s")...)
	if !strings.HasSuffix(script, "\n") {
		script += "\n" // POSIX requires a terminated last line
	}
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd, nil
}

func (s *SSH) RunPipeline(ctx context.Context, t RemoteTarget, opts StreamOptions, script string) error {
	cmd, err := s.buildPipelineCommand(ctx, t, opts, script)
	if err != nil {
		return err
	}
	return cmd.Run()
}

func (s *SSH) OutputPipeline(ctx context.Context, t RemoteTarget, script string) (string, error) {
	cmd, err := s.buildPipelineCommand(ctx, t, StreamOptions{}, script)
	if err != nil {
		return "", err
	}
	return runCmd(cmd)
}

// putScript is Put's remote command: cat's stdin lands in the quoted path.
func putScript(path string) string {
	return "umask 077; cat > " + ShellQuote(path)
}

// Put streams content into a remote file: bytes ride stdin, argv holds the
// quoted path only, and umask 077 confines the file to its owner.
func (s *SSH) Put(ctx context.Context, t RemoteTarget, path string, content io.Reader) error {
	cmd, err := s.buildSSHCommand(ctx, t, StreamOptions{}, putScript(path))
	if err != nil {
		return err
	}
	cmd.Stdin = content
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return commandError(err, stderr.String())
	}
	return nil
}

func (s *SSH) RsyncTo(ctx context.Context, t RemoteTarget, opts StreamOptions, src, dstDir string, extra ...string) error {
	if err := t.Validate(); err != nil {
		return err
	}
	args := []string{"-avz", "--no-g"}
	args = append(args, extra...)
	// rsync word-splits -e, so the remote-shell string is built only from
	// the validated numeric port.
	remoteShell := "ssh"
	if t.Port != "" {
		remoteShell = "ssh -p " + t.Port
	}
	args = append(args, "-e", remoteShell)
	args = append(args, src, t.RsyncEndpoint(dstDir))

	cmd := exec.CommandContext(ctx, s.rsyncBin(), args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	return cmd.Run()
}

// RemoteCommand builds a shell-safe remote command string: an optional
// KEY='value' environment prefix followed by the command and quoted args.
// The result is ssh argv — world-readable in process listings — so it must
// carry no secret values; use SecretScript with RunPipeline for those.
func RemoteCommand(env map[string]string, name string, args ...string) string {
	var cmdParts []string
	for k, v := range env {
		// Quote each value to prevent shell interpretation of metacharacters
		cmdParts = append(cmdParts, fmt.Sprintf("%s=%s", k, ShellQuote(v)))
	}
	cmdParts = append(cmdParts, name)
	for _, a := range args {
		// Quote each argument to prevent shell injection
		cmdParts = append(cmdParts, ShellQuote(a))
	}
	return strings.Join(cmdParts, " ")
}

// ExportScript renders env as POSIX export statements, sorted by key,
// values quoted against shell interpretation.
func ExportScript(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		b.WriteString("export " + k + "=" + ShellQuote(env[k]) + "\n")
	}
	return b.String()
}

// SecretScript is RemoteCommand's secret-safe twin: export lines for env,
// then the quoted command as `exec name args...`, intended for delivery
// through RunPipeline/OutputPipeline stdin. No trailing newline — callers
// may append shell syntax; the builders terminate it.
func SecretScript(env map[string]string, name string, args ...string) string {
	b := strings.Builder{}
	b.WriteString(ExportScript(env))
	b.WriteString("exec " + name)
	for _, a := range args {
		b.WriteString(" " + ShellQuote(a))
	}
	return b.String()
}

// ShellQuote wraps s in single quotes so POSIX shells treat it as a literal.
// Unlike Go's %q, embedded newlines survive verbatim (required for multi-line
// values such as PEM keys); embedded single quotes are escaped POSIX-style.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
