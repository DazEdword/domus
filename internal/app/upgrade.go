package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/secrets"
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
// baseline. Hand edits surface as conflicts, never silent clobbers.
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

	proceed, err := s.vcsGate(ctx, opts.Force || opts.Yes)
	if err != nil || !proceed {
		return err
	}

	// Bump pins BEFORE rendering so this pass emits the new images; the edit
	// is surgical — comments and every other section survive.
	if err := project.WriteImagePins(s.Paths.ProjectFile, changes); err != nil {
		return err
	}

	firstRun := st.AssetsVersion == "" && len(st.Managed) == 0
	res, err := svc.GenerateAll(render.ApplyOptions{Force: opts.Force, Adopt: opts.AdoptAll})
	if err != nil {
		return err
	}

	// Record the converged defaults (re-load: GenerateAll rewrote this file).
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

	// A service bundled since setup arrives with secrets its vault never heard
	// of and steps nobody has run. Ask before writing.
	offerPostUpgrade(ctx, s, s.SecretsService(), st, opts.Yes)

	if firstRun {
		s.UI.Note("Baseline recorded in .domus/state.json — commit it with the tree.")
	}
	if vcs := detectVCS(ctx, s.Paths.ProjectRoot); vcs.repo {
		s.UI.Note("Review the refreshed files with 'git diff' before committing.")
	}
	return nil
}

// offerPostUpgrade closes what this build may have opened: secrets the
// existing vault never heard of (offered and confirmed per env; autoYes
// accepts) and first-startup steps nobody has verified. Both sides are
// config-vs-state diffs — nothing probes the live stack.
func offerPostUpgrade(ctx context.Context, s *Session, svc *secrets.Service, st *state.State, autoYes bool) {
	proj, err := s.ConfigService().Load(s.Paths.ProjectFile)
	if err != nil {
		return // the upgrade already succeeded; a re-load cannot change that
	}

	for _, name := range proj.SortedEnvironmentNames() {
		plan, err := svc.PlanFill(ctx, name)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// No vault here yet: 'deploy setup' will seed one whole.
			continue
		case err != nil:
			s.UI.Warn("secrets fill unavailable for " + name + ": " + err.Error())
			continue
		}
		if len(plan.Sealed) == 0 {
			continue
		}
		proceed := autoYes
		if !proceed {
			ok, err := s.UI.ConfirmYesNo(fmt.Sprintf("Seal %d missing secret(s) for %s (%s)? [y/N] ",
				len(plan.Sealed), name, strings.Join(plan.Sealed, ", ")))
			if err != nil {
				return
			}
			proceed = ok
		}
		if !proceed {
			s.UI.Note("Skipped secrets for " + name + " — complete later with: domus secrets fill -e " + name)
			continue
		}
		if err := svc.ApplyFill(ctx, plan); err != nil {
			s.UI.Warn("secrets fill failed for " + name + ": " + err.Error())
			continue
		}
		reportFill(s, plan)
	}

	for _, name := range proj.SortedEnvironmentNames() {
		depl, ok := proj.Environments[name]
		if !ok {
			continue
		}
		recorded := st.BootstrapSteps[name]
		var open []string
		for _, step := range deploy.Steps(&depl) {
			if !slices.Contains(recorded, step.ID) {
				open = append(open, step.ID)
			}
		}
		if len(open) == 0 {
			continue
		}
		if recorded == nil {
			s.UI.Note(fmt.Sprintf("No first-startup verification recorded for %s yet (%d steps) — confirm: domus deploy bootstrap --check -e %s",
				name, len(open), name))
			continue
		}
		s.UI.Note(fmt.Sprintf("%d new first-startup step(s) for %s (%s) — run: domus deploy bootstrap -e %s",
			len(open), name, strings.Join(open, ", "), name))
	}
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

// WarnStaleScaffold is the non-blocking upgrade warning deploy-time commands
// show before drift fails mysteriously.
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

// vcsGate asks before an upgrade that could not be reviewed or reverted
// (no repo, dirty tree); advisory-off or force skips it.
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
