package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/dazedword/domus/internal/command"
)

// HostInfo is the probe result for an environment's deployment target.
type HostInfo struct {
	Remote bool
	SSH    bool
	Docker bool

	// Set only by the onboard provision probe via BootstrapAnswered:
	// root answers on port 22 while the deploy identity stays silent —
	// a never-provisioned VPS.
	BootstrapSSH bool

	// Remedy for why the deploy identity refused, parsed from ssh
	// stderr (host-key states a probe cannot fix non-interactively).
	// Empty on timeout, plain refusal, and success.
	SSHNote string
}

// HostInfo dials the target over ssh. A failed dial is the answer
// (false, nil); an error means domus could not ask at all. A local
// environment is this machine.
func (s *Service) HostInfo(ctx context.Context, envName string) (HostInfo, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return HostInfo{}, err
	}
	if !s.useRemote(cfg) {
		return HostInfo{SSH: true, Docker: true}, nil
	}
	t := s.target(cfg)
	info := HostInfo{Remote: true}

	if err := s.Remote.Run(ctx, t, "true"); err != nil {
		if cerr := couldNotAsk(ctx, fmt.Sprintf("the ssh dial to %s", t), err); cerr != nil {
			return info, cerr
		}
		info.SSHNote = sshFailureNote(t, err)
		return info, nil
	}
	info.SSH = true

	if err := s.Remote.Run(ctx, t, "docker info >/dev/null 2>&1"); err != nil {
		return info, couldNotAsk(ctx, fmt.Sprintf("the docker check on %s", t), err)
	}
	info.Docker = true
	return info, nil
}

// BootstrapAnswered dials the fresh-host identity — root on port 22 —
// that the bootstrap playbook consumes. A host that answers it but not
// the configured identity has never been provisioned. Failed dial is a
// fact (false, nil), same rule as HostInfo.
func (s *Service) BootstrapAnswered(ctx context.Context, envName string) (bool, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return false, err
	}
	if !s.useRemote(cfg) {
		return false, nil
	}
	t := command.RemoteTarget{User: "root", Host: cfg.RemoteHost, Port: "22"}
	if err := s.Remote.Run(ctx, t, "true"); err != nil {
		return false, couldNotAsk(ctx, fmt.Sprintf("the root ssh dial to %s", t), err)
	}
	return true, nil
}

// sshFailureNote extracts the user-actionable remedy from ssh's stderr
// for the host-key states only an interactive session can resolve.
func sshFailureNote(t command.RemoteTarget, err error) string {
	msg := err.Error()
	addr := "ssh"
	if t.Port != "" {
		addr += " -p " + t.Port
	}
	addr += " " + t.String()
	switch {
	case strings.Contains(msg, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return "the host key changed (reinstalled machine?) — clear the stale entry with 'ssh-keygen -R " + t.Host + "', then accept the new key once interactively"
	case strings.Contains(msg, "Host key verification failed"):
		return "the host key is not trusted yet — run '" + addr + "' once and verify the fingerprint, non-interactive probes cannot accept it themselves"
	default:
		return ""
	}
}

// couldNotAsk separates faults from facts: nil means the host refused
// or went silent past the probe deadline — both verdicts. Only a
// cancelled context or missing ssh binary errors.
func couldNotAsk(ctx context.Context, what string, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("%s did not finish: %w", what, err)
	}
	var missing *exec.Error
	if errors.As(err, &missing) {
		return fmt.Errorf("cannot run %s: %w", what, err)
	}
	return nil
}
