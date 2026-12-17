package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/project"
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

	// Repo-owned image pins: which project.yaml images this build moves forward,
	// and which it leaves because the operator customized them. Diffed against
	// the last-sync baseline so untouched defaults bump and overrides stick.
	changes, preserved, err := planPinMoves(s, st)
	if err != nil {
		return err
	}

	if opts.Check {
		if st.AssetsVersion == "" {
			s.UI.Note("No scaffold baseline yet — run 'domus upgrade' to record one.")
		} else if stale {
			s.UI.Warn("Scaffold last synced by " + st.AssetsVersion + "; this CLI is " + s.Version)
		} else {
			s.UI.Success("Scaffold matches CLI version " + s.Version)
		}
		reportPins(s.UI, changes, preserved, true)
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

	// Bump the operator's pins BEFORE rendering so this same pass emits the new
	// images (and any version-coupled wiring) into deploy/. Surgical edit only —
	// comments and every other section are preserved.
	if err := project.WriteImagePins(s.Paths.ProjectFile, changes); err != nil {
		return err
	}

	firstRun := st.AssetsVersion == "" && len(st.Managed) == 0
	res, err := svc.GenerateAll(render.ApplyOptions{Force: opts.Force, Adopt: opts.AdoptAll})
	if err != nil {
		return err
	}

	// Record the converged defaults so the next upgrade can tell an untouched
	// pin from a deliberate override. Re-load: GenerateAll just rewrote the
	// managed hashes in this file.
	st, err = state.Load(s.Paths.StateFile)
	if err != nil {
		return err
	}
	st.Images = project.DefaultImages()
	if err := st.Save(s.Paths.StateFile); err != nil {
		return err
	}

	reportPins(s.UI, changes, preserved, false)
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

// planPinMoves loads the operator's current pins and diffs them against the
// recorded baseline and this build's repo-owned defaults.
func planPinMoves(s *Session, st *state.State) ([]project.PinChange, []string, error) {
	proj, err := s.ConfigService().Load(s.Paths.ProjectFile)
	if err != nil {
		return nil, nil, err
	}
	changes, preserved := project.PlanImagePins(
		project.ImagesMap(proj.Shared.Images), st.Images, project.DefaultImages())
	return changes, preserved, nil
}

func reportPins(ui UI, changes []project.PinChange, preserved []string, dry bool) {
	if len(changes) == 0 && len(preserved) == 0 {
		return
	}
	verb := "Updated"
	if dry {
		verb = "Would update"
	}
	for _, c := range changes {
		if c.NewlySet {
			ui.Success(fmt.Sprintf("%s image pin %s = %s (newly bundled service)", verb, c.Key, c.To))
			continue
		}
		ui.Success(fmt.Sprintf("%s image pin %s: %s -> %s", verb, c.Key, c.From, c.To))
	}
	if len(preserved) > 0 {
		ui.Note(fmt.Sprintf("Left %d customized image pin(s) at your value: %s", len(preserved), strings.Join(preserved, ", ")))
	}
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
