package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

// HostInfo is what an environment's deployment target answers when dials:
// whether it is a separate machine (Remote), whether ssh connects (SSH),
// and whether docker answers over that dial (Docker). A local environment
// IS this machine: Remote false, SSH and Docker true.
type HostInfo struct {
	Remote bool
	SSH    bool
	Docker bool
}

// HostInfo dials the environment's target over ssh. A failed dial IS the
// verdict — false with a nil error: unreachability is a fact the caller
// classifies, not a fault. Only a spent context or missing ssh machinery
// means domus could not ask.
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
		return info, couldNotAsk(ctx, fmt.Sprintf("the ssh dial to %s", t), err)
	}
	info.SSH = true

	// The deploy user's docker over this exact channel is the bar: every
	// later remote verb (compose up, exec, ps) reaches the daemon this way.
	if err := s.Remote.Run(ctx, t, "docker info >/dev/null 2>&1"); err != nil {
		return info, couldNotAsk(ctx, fmt.Sprintf("the docker check on %s", t), err)
	}
	info.Docker = true
	return info, nil
}

// couldNotAsk classifies a failed dial: nil means the host answered
// "no" — a fact to report — while a spent context or a missing ssh
// binary means no verdict could be asked for at all.
func couldNotAsk(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s did not finish: %w", what, err)
	}
	var missing *exec.Error
	if errors.As(err, &missing) {
		return fmt.Errorf("cannot run %s: %w", what, err)
	}
	return nil
}
