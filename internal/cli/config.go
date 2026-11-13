package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/forms"
	"github.com/spf13/cobra"
)

// configGroupLong explains how the user config works; the field reference
// appended to the group and init help below is generated from the Config
// struct, so this help can never drift from the schema the CLI reads.
const configGroupLong = `Manage the akalule CLI user configuration file
($XDG_CONFIG_HOME/akalule/config.yaml, overridable per-invocation with
--config). It is optional: every key has a flag and an AKALULE_* environment
variable, and precedence is flag > environment variable > file > built-in
default. init creates it with documented defaults, set edits it — the whole
file through a wizard shaped like 'akalule init', or one key with
'set <key> <value>' —, edit opens it in $VISUAL/$EDITOR and validates what
you saved, remove deletes it (a fresh 'init' brings it back). 'akalule init'
maintains it too; unknown keys are rejected by edit, and a file that fails
to parse breaks every command loudly rather than silently falling back to
defaults.`

func newConfigCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("config", "Manage the akalule CLI user configuration file")
	cmd.Long = configGroupLong + "\n\n" + config.HelpText()

	var initOverwrite bool
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Create the user config file with documented defaults",
		Long: "Writes $XDG_CONFIG_HOME/akalule/config.yaml with every supported\n" +
			"key, its default, and a comment explaining it — the file documents\n" +
			"itself. An existing file is never overwritten (exit stays clean);\n" +
			"use --force to trade your current settings for a fresh documented\n" +
			"file (workspaces.yaml beside it is not touched).\n\n" +
			config.HelpText(),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := root.userConfigPath()
			if err != nil {
				return err
			}
			return runConfigInit(root, path, initOverwrite)
		},
	}
	initCmd.Flags().BoolVar(&initOverwrite, "force", false, "replace an existing file with documented defaults (discards current settings)")

	set := &cobra.Command{
		Use:   "set [key] [value]",
		Short: "Edit the user config file, interactively (no arguments) or one key at a time",
		Long: "With no arguments, runs an interactive wizard over every key of the\n" +
			"user config file: existing values load into the forms,\n" +
			"unset keys (and a missing file) suggest the\n" +
			"documented defaults, and after one review the whole file is written\n" +
			"with its per-key comments. Ctrl+C cancels anytime — nothing is\n" +
			"written; without a terminal the command prints the non-interactive\n" +
			"paths instead of half-running the wizard.\n\n" +
			"With 'key value', edits just that one key and rewrites the file:\n" +
			"  akalule config set theme dark\n" +
			"  akalule config set plain true\n" +
			"Per-project environment memory is not a config key — 'akalule env\n" +
			"activate' maintains workspaces.yaml beside the file.\n\n" +
			config.HelpText(),
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := root.userConfigPath()
			if err != nil {
				return err
			}
			switch len(args) {
			case 2:
				return runConfigSetKey(root, path, args[0], args[1])
			case 1:
				return errors.New("config set takes both a key and a value " +
					"(or no arguments for the interactive wizard)")
			default:
				return runConfigSetWizard(cmd, root, path)
			}
		},
	}

	edit := &cobra.Command{
		Use:   "edit",
		Short: "Open the user config file in $VISUAL/$EDITOR",
		Long: "Opens the user config file in $VISUAL (then $EDITOR, falling back\n" +
			"to vi); when it is missing, documented defaults are created first.\n" +
			"On exit the file is validated against the schema below — a typo or\n" +
			"an unknown key fails the command loudly instead of leaving a config\n" +
			"that would break every later run.\n\n" +
			config.HelpText(),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := root.userConfigPath()
			if err != nil {
				return err
			}
			return runConfigEdit(cmd, root, path)
		},
	}

	var removeForce bool
	remove := &cobra.Command{
		Use:   "remove",
		Short: "Delete the user config file (asks first)",
		Long: "Deletes the user config file. The CLI keeps working without it:\n" +
			"flags, AKALULE_* environment variables and built-in defaults drive\n" +
			"everything again. Workspaces remembered in workspaces.yaml beside\n" +
			"the file are not touched. Removal asks for confirmation unless\n" +
			"--force (-y) is given.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := root.userConfigPath()
			if err != nil {
				return err
			}
			return runConfigRemove(root, path, removeForce)
		},
	}
	addForceFlag(remove, &removeForce, "skip the confirmation prompt")

	cmd.AddCommand(initCmd, set, edit, remove)
	return cmd
}

func runConfigInit(root *RootCommand, path string, force bool) error {
	if root.userCfg.Exists(path) && !force {
		root.render.Note("Config file already exists at " + path)
		root.render.Note("Left untouched. --force replaces it with documented defaults (current settings are lost).")
		return nil
	}
	if force && root.userCfg.Exists(path) {
		root.render.Warn("Overwriting " + path + " with documented defaults — previous settings are gone.")
	}
	if err := root.userCfg.Write(path, config.Defaults()); err != nil {
		return err
	}
	root.render.Success("Wrote " + path)
	root.render.Note("Every key is commented in the file; 'akalule config edit' opens it.")
	return nil
}

// runConfigSetKey edits a single field and rewrites the whole documented
// file: the value is validated against the schema before anything is
// stored, so a typo fails loudly and an unreadable config is never
// silently re-seeded over.
func runConfigSetKey(root *RootCommand, path, key, value string) error {
	_, stored, err := config.Set(root.userCfg, path, key, value)
	if err != nil {
		return err
	}
	root.render.Success(fmt.Sprintf("Set %s to %q", strings.ToLower(key), stored))
	root.render.Note("Wrote " + path)
	return nil
}

// runConfigSetWizard runs the interactive full-file flow. Like init it
// needs a human at the keyboard (see wizardAvailable) and otherwise points
// at the scripted paths instead of half-running the UI.
func runConfigSetWizard(cmd *cobra.Command, root *RootCommand, path string) error {
	opts := root.wizardOptions()
	if !root.wizardAvailable(opts) {
		root.render.Warn("config set needs an interactive terminal — nothing was written.")
		root.render.Note("Without one, set a single key:")
		root.render.Blank()
		root.render.Note("  akalule config set <key> <value>   # e.g. 'config set theme dark'")
		root.render.Note("  akalule config edit                # or edit the whole file")
		return nil
	}

	res, err := config.Run(cmd.Context(), root.userCfg, path, opts)
	if errors.Is(err, forms.ErrAborted) {
		// Declining the write or hitting Ctrl+C both mean "nothing
		// happened" — the setup is soft-aborted, never an ERROR.
		root.render.Warn("Setup aborted — nothing written.")
		return nil
	}
	if err != nil {
		return err
	}

	root.render.Blank()
	root.render.Success("Wrote " + res.Path)
	root.render.Note("Settings take effect on the next command run.")
	return nil
}

func runConfigEdit(cmd *cobra.Command, root *RootCommand, path string) error {
	if !root.userCfg.Exists(path) {
		if err := root.userCfg.Write(path, config.Defaults()); err != nil {
			return err
		}
		root.render.Note("Created " + path + " with documented defaults — opening it.")
	}

	editor := editorCommand()
	streams := root.streams()
	root.render.Step("Editing " + path)
	runner := &command.Manager{}
	if err := runner.RunStream(cmd.Context(), command.StreamOptions{
		Stdin:  streams.In(),
		Stdout: streams.Out(),
		Stderr: streams.Err(),
	}, editor[0], append(editor[1:], path)...); err != nil {
		return fmt.Errorf("failed to run editor %q: %w", editor[0], err)
	}

	if err := root.userCfg.Validate(path); err != nil {
		root.render.Warn("Saved config does not validate: " + err.Error())
		root.render.Note("Run 'akalule config edit' again to fix it, or 'akalule config remove' to start over.")
		return fmt.Errorf("config file %s is invalid: %w", path, err)
	}
	root.render.Success("Saved " + path)
	return nil
}

func runConfigRemove(root *RootCommand, path string, force bool) error {
	if !root.userCfg.Exists(path) {
		root.render.Note("No config file at " + path + " — nothing to remove.")
		return nil
	}
	root.render.Warn("Removing the config file discards your CLI settings (remembered workspaces in workspaces.yaml are untouched).")
	if !force {
		ok, err := root.render.ConfirmYesNo("Remove " + path + "? [y/N] ")
		if err != nil {
			return err
		}
		if !ok {
			root.render.Warn("Aborted.")
			return nil
		}
	}
	if err := root.userCfg.Remove(path); err != nil {
		return err
	}
	root.render.Success("Removed " + path)
	root.render.Note("Settings fall back to flags, AKALULE_* variables and defaults; 'akalule config init' recreates the file.")
	return nil
}

// editorCommand resolves the editor to launch: $VISUAL then $EDITOR (the
// universal convention, matching the fallback the secrets service hands to
// sops), split on whitespace so multi-word editors like "code -w" work.
func editorCommand() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return strings.Fields(v)
		}
	}
	return []string{"vi"}
}
