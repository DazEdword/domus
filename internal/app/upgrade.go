package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/state"
)

// UpgradeOptions: Check reports without writing; Force/AdoptAll are the
// conflict policies; Yes skips the VCS warning.
type UpgradeOptions struct {
	Check    bool
	Force    bool
	AdoptAll bool
	Yes      bool
}

// Upgrade syncs the tree against this build's payload and records the new
// baseline. Hand edits surface as conflicts, never silent clobbers; the
// destructive path runs behind the version-control gate.
func Upgrade(ctx context.Context, s *Session, opts UpgradeOptions) error {
	if opts.Force && opts.AdoptAll {
		return errors.New("--force and --adopt-all are mutually exclusive: overwrite the edits or keep them, not both")
	}
	svc := s.RenderService()

	st, err := state.Load(s.Paths.StateFile)
	if err != nil {
		return err
	}
	stale := st.AssetsVersion != s.Version

	if opts.Check {
		if st.AssetsVersion == "" {
			s.UI.Note("No scaffold baseline yet — run 'domus upgrade' to record one.")
		} else if stale {
			s.UI.Warn("Scaffold last synced by " + st.AssetsVersion + "; this CLI is " + s.Version)
		} else {
			s.UI.Success("Scaffold matches CLI version " + s.Version)
		}
		drift, err := svc.Check(nil)
		for _, d := range drift {
			s.UI.Warn(d.Message())
		}
		if err != nil {
			return err
		}
		s.UI.Success("All managed files are up to date")
		return nil
	}

	// Baseline hashes catch accidents; git catches what they can't see.
	proceed, err := s.vcsGate(ctx, opts.Force || opts.Yes)
	if err != nil || !proceed {
		return err
	}

	firstRun := st.AssetsVersion == "" && len(st.Managed) == 0
	res, err := svc.GenerateAll(render.ApplyOptions{Force: opts.Force, Adopt: opts.AdoptAll})
	if err != nil {
		return err
	}

	s.UI.ShowUpgradeSummary(res)
	s.UI.ShowConflicts(res.Conflicts)
	if firstRun {
		s.UI.Note("Baseline recorded in .domus/state.json — commit it with the tree.")
	}
	if vcs := detectVCS(ctx, s.Paths.ProjectRoot); vcs.repo {
		s.UI.Note("Review the refreshed files with 'git diff' before committing.")
	}
	return nil
}

// WarnStaleScaffold is the upgrade gate's cheap, non-blocking cousin:
// deploy-time commands make drift visible before it fails mysteriously.
func WarnStaleScaffold(s *Session) {
	st, err := state.Load(s.Paths.StateFile)
	if err != nil {
		s.UI.Warn("Could not read scaffold state: " + err.Error())
		return
	}
	if st.AssetsVersion == "" || st.AssetsVersion == s.Version || s.Version == "" {
		return
	}
	s.UI.Warn("Scaffold last synced by " + st.AssetsVersion + ", this CLI is " + s.Version + " — run 'domus upgrade'.")
}

// vcsGate warns when an upgrade could not be reviewed or reverted (no
// repo, or a dirty tree). VCSAdvisory=false or force skips it; a decline
// prints "Cancelled" and returns false. Git detection is best effort.
func (s *Session) vcsGate(ctx context.Context, force bool) (bool, error) {
	if !s.VCSAdvisory || force {
		return true, nil
	}
	vcs := detectVCS(ctx, s.Paths.ProjectRoot)
	switch {
	case !vcs.repo:
		s.UI.Warn("This project is not under version control.")
		s.UI.Note("Upgrade overwrites tool-managed files and cannot undo hand edits.")
		s.UI.Note("Track it first: git init && git add -A && git commit")
	case vcs.dirty:
		s.UI.Warn("Uncommitted changes in this project (" + strconv.Itoa(vcs.dirtyCount) + " file(s)).")
		s.UI.Note("Commit them so you can review the upgrade diff and revert if needed.")
	default:
		return true, nil
	}
	ok, err := s.UI.ConfirmYesNo("Proceed anyway? [y/N] ")
	if err != nil {
		return false, err
	}
	if !ok {
		s.UI.Warn("Cancelled")
	}
	return ok, nil
}

// vcsStatus is the version-control picture for one project root.
type vcsStatus struct {
	repo       bool // .git present
	dirty      bool // tracked or untracked changes pending
	dirtyCount int
}

// detectVCS probes git, degrading quietly when it is missing.
func detectVCS(ctx context.Context, root string) vcsStatus {
	var st vcsStatus
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return st
	}
	st.repo = true
	out, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain").Output()
	if err != nil {
		return st // no git binary or unreadable repo: degrade quietly
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return st
	}
	st.dirty = true
	st.dirtyCount = len(lines)
	return st
}
