package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

// HostFacts is what the environment's target machine answers when dials:
// whether ssh connects at all, and whether docker answers over that
// connection. Local environments answer true on both counts — this
// machine is the host and domus is already driving docker on it.
type HostFacts struct {
	SSH    bool
	Docker bool
}

// HostFacts dials the environment's machine with the two cheapest
// questions onboarding can ask, each answered by an exit code, never by
// parsing output. A failed dial IS the verdict (SSH/Docker false, nil
// error): unreachability is a fact, so the caller classifies instead of
// re-dialling. Only a spent context or missing ssh machinery is an error
// — "could not ask", not "no answer".
func (s *Service) HostFacts(ctx context.Context, envName string) (HostFacts, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return HostFacts{}, err
	}
	if !s.useRemote(cfg) {
		return HostFacts{SSH: true, Docker: true}, nil
	}
	t := s.target(cfg)

	// "true" can only fail when the connection itself does: auth, the
	// port, the host key, or no machine behind the name.
	if err := s.Remote.Run(ctx, t, "true"); err != nil {
		if ctx.Err() != nil {
			return HostFacts{}, fmt.Errorf("ssh dial to %s did not finish: %w", t, err)
		}
		// A dial that never even started (no ssh client on PATH) means
		// domus could not ask — no verdict, never a guessed one.
		var missing *exec.Error
		if errors.As(err, &missing) {
			return HostFacts{}, fmt.Errorf("cannot run the ssh dial to %s: %w", t, err)
		}
		return HostFacts{}, nil
	}
	facts := HostFacts{SSH: true}

	// The deploy user's own docker is the bar: every later remote verb
	// (compose up, exec, ps) reaches the daemon through this exact
	// channel, so root-only docker is not good enough to call done.
	if err := s.Remote.Run(ctx, t, "docker info >/dev/null 2>&1"); err != nil {
		if ctx.Err() != nil {
			return facts, fmt.Errorf("docker check on %s did not finish: %w", t, err)
		}
		var missing *exec.Error
		if errors.As(err, &missing) {
			return facts, fmt.Errorf("cannot run the docker check on %s: %w", t, err)
		}
		return facts, nil
	}
	facts.Docker = true
	return facts, nil
}
