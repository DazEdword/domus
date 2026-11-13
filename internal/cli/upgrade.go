package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/render"
	"github.com/dazedword/akalule-cloud/internal/state"
	"github.com/spf13/cobra"
)

// newUpgradeCommand builds `akalule upgrade`: the payload in the running
// binary is the newest version of every managed deploy file, so upgrading a
// project is just re-applying the full plan (render + copy) through the sync
// protocol. Hand-edited managed files are never clobbered silently — they
// surface as conflicts with the new content staged beside them.
func newUpgradeCommand(root *RootCommand) *cobra.Command {
	var (
		check    bool
		force    bool
		adoptAll bool
		yes      bool
	)

	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Refresh tool-managed deploy files",
		Long: "Sync the project tree against the embedded payload of this CLI build:\n" +
			"re-render every environment, re-copy the static assets, retire files the\n" +
			"payload dropped, and record the new baseline in .akalule/state.json.\n" +
			"Templates and payload files ship with the binary, so upgrading the CLI\n" +
			"and upgrading the project are the same act — run this after installing\n" +
			"a new release.\n" +
			"Managed files you hand-edited are KEPT: the incoming version is staged\n" +
			"as <file>.akalule-new for diffing, and nothing else on disk moves.\n" +
			"--adopt-all records your edits as the baseline (you own those files\n" +
			"now); --force overwrites them with the payload (pair it with a git\n" +
			"commit — see the version-control warning, settable off via the\n" +
			"warnings.vcs user-config key).\n" +
			"--check reports staleness and drift without writing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			if force && adoptAll {
				return errors.New("--force and --adopt-all are mutually exclusive: overwrite the edits or keep them, not both")
			}
			svc := render.NewService(paths, root.progress())
			svc.Version = root.version.Version

			st, err := state.Load(paths.StateFile)
			if err != nil {
				return err
			}
			stale := st.AssetsVersion != root.version.Version

			if check {
				if st.AssetsVersion == "" {
					root.render.Note("No scaffold baseline yet — run 'akalule upgrade' to record one.")
				} else if stale {
					root.render.Warn("Scaffold last synced by " + st.AssetsVersion + "; this CLI is " + root.version.Version)
				} else {
					root.render.Success("Scaffold matches CLI version " + root.version.Version)
				}
				drift, err := svc.Check(nil)
				for _, d := range drift {
					root.render.Warn(d.Message())
				}
				if err != nil {
					return err
				}
				root.render.Success("All managed files are up to date")
				return nil
			}

			// The destructive step gets the version-control gate: baseline
			// hashes protect against accidents, git protects against the
			// accidents the baselines can't see.
			proceed, err := root.vcsGate(cmd.Context(), paths, force || yes)
			if err != nil || !proceed {
				return err
			}

			firstRun := st.AssetsVersion == "" && len(st.Managed) == 0
			opts := render.ApplyOptions{Force: force, Adopt: adoptAll}
			res, err := svc.GenerateAll(opts)
			if err != nil {
				return err
			}

			root.render.Blank()
			root.render.Success("Upgrade complete: " + summarizeApply(res))
			reportConflicts(root, res.Conflicts)
			if firstRun {
				root.render.Note("Baseline recorded in .akalule/state.json — commit it with the tree.")
			}
			if vcs := detectVCS(cmd.Context(), paths.ProjectRoot); vcs.repo {
				root.render.Note("Review the refreshed files with 'git diff' before committing.")
			}
			return nil
		},
	}
	addForceFlag(cmd, &force, "overwrite local edits to managed files instead of keeping them as conflicts")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the version-control warning without overwriting edits")
	cmd.Flags().BoolVar(&check, "check", false, "report scaffold staleness and drift without writing")
	cmd.Flags().BoolVar(&adoptAll, "adopt-all", false, "keep local edits to managed files as the new baseline")
	return cmd
}

// summarizeApply renders one sync pass as a single line.
func summarizeApply(res *render.ApplyResult) string {
	parts := []string{
		strconv.Itoa(len(res.Written)) + " written",
		strconv.Itoa(len(res.Unchanged)) + " unchanged",
	}
	if len(res.Adopted) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Adopted))+" adopted")
	}
	if len(res.Conflicts) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Conflicts))+" conflicted")
	}
	if len(res.Deleted) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Deleted))+" retired")
	}
	if len(res.Unmanaged) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Unmanaged))+" left unmanaged")
	}
	return strings.Join(parts, ", ")
}

// reportConflicts surfaces preserved local edits: the managed file is
// untouched, the incoming payload version is staged beside it.
func reportConflicts(root *RootCommand, conflicts []render.Conflict) {
	if len(conflicts) == 0 {
		return
	}
	for _, cf := range conflicts {
		root.render.Warn("Kept your edits: " + cf.Path)
		root.render.Note("  incoming version staged at " + cf.NewFile)
	}
	root.render.Note("Diff each pair, delete the .akalule-new files when done — or rerun with --force/--adopt-all.")
}

// vcsAdvisory reports whether the version-control gate is active (user
// config warnings.vcs: off suppresses it for byoth operators and CI).
func (c *RootCommand) vcsAdvisory() bool {
	return c.cfg.GetString("warnings.vcs") != "off"
}

// vcsGate warns before an overwrite-y operation: no git repo at all, or a
// dirty tree, means an upgrade cannot be reviewed or reverted. force (or
// warnings.vcs: off) skips the gate entirely; a decline prints "Cancelled"
// and returns proceed=false. Detection is best effort: without a usable git
// binary the gate degrades to the repo-presence warning instead of failing
// the upgrade.
func (c *RootCommand) vcsGate(ctx context.Context, paths project.Paths, force bool) (bool, error) {
	if !c.vcsAdvisory() || force {
		return true, nil
	}
	vcs := detectVCS(ctx, paths.ProjectRoot)
	switch {
	case !vcs.repo:
		c.render.Warn("This project is not under version control.")
		c.render.Note("Upgrade overwrites tool-managed files and cannot undo hand edits.")
		c.render.Note("Track it first: git init && git add -A && git commit")
	case vcs.dirty:
		c.render.Warn("Uncommitted changes in this project (" + strconv.Itoa(vcs.dirtyCount) + " file(s)).")
		c.render.Note("Commit them so you can review the upgrade diff and revert if needed.")
	default:
		return true, nil
	}
	ok, err := c.render.ConfirmYesNo("Proceed anyway? [y/N] ")
	if err != nil {
		return false, err
	}
	if !ok {
		c.render.Warn("Cancelled")
	}
	return ok, nil
}

// vcsStatus is the version-control picture for one project root.
type vcsStatus struct {
	repo       bool // .git present
	dirty      bool // tracked or untracked changes pending
	dirtyCount int
}

// detectVCS probes git without failing the command when git is missing.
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

// warnStaleScaffold is the cheap, non-blocking cousin of the upgrade gate:
// deploy-time commands compare the recorded baseline against the running
// binary so drift is visible before a deployment starts failing mysteriously.
func (c *RootCommand) warnStaleScaffold(paths project.Paths) {
	st, err := state.Load(paths.StateFile)
	if err != nil {
		c.render.Warn("Could not read scaffold state: " + err.Error())
		return
	}
	if st.AssetsVersion == "" || st.AssetsVersion == c.version.Version || c.version.Version == "" {
		return
	}
	c.render.Warn("Scaffold last synced by " + st.AssetsVersion + ", this CLI is " + c.version.Version + " — run 'akalule upgrade'.")
}
