package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"charm.land/huh/v2"
	"github.com/spf13/cobra"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
)

// runConfigSetWizard is `domus config set` with no arguments: the whole
// interactive full-file flow, from the terminal gate to the receipt, in
// one place. Like init it needs a human at the keyboard (see
// wizardAvailable) and otherwise points at the scripted paths instead of
// half-running the UI.
func runConfigSetWizard(cmd *cobra.Command, root *RootCommand, path string) error {
	opts := root.wizardOptions()
	if !root.wizardAvailable(opts) {
		root.render.Warn("config set needs an interactive terminal — nothing was written.")
		root.render.Note("Without one, set a single key:")
		root.render.Blank()
		root.render.Note("  domus config set <key> <value>   # e.g. 'config set theme dark'")
		root.render.Note("  domus config edit                # or edit the whole file")
		return nil
	}

	res, err := runConfigWizard(cmd.Context(), root.userCfg, path, opts)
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

// configWizardResult reports what the wizard wrote so the command
// can render the receipt.
type configWizardResult struct {
	Path string
}

// runConfigWizard drives `domus config set`: collects every key of the
// CLI user configuration file — existing values pre-filled, the documented
// defaults suggested for anything unset — and writes the whole documented
// file after one review. Per-project state (workspaces.yaml) is
// deliberately not part of it: 'env activate' owns that file. The store
// half (schema, merge, validation) is internal/config; this is the
// conversation, sharing internal/forms with the init wizard so the two
// flows are functionally and aesthetically identical: same huh groups,
// same palette, same Enter advances, same accessible line prompts, same
// review-before-write gate.
//
// ctx cancels every prompt: Ctrl+C aborts mid-form, styled and accessible
// alike — nothing is ever written after a cancellation. forms.ErrAborted
// means the user declined the review or cancelled: not an error, but
// nothing was written.
func runConfigWizard(ctx context.Context, store *config.Store, path string, opts forms.Options) (*configWizardResult, error) {
	s := forms.New(ctx, opts)

	// The stored file, or the documented defaults where a key is unset:
	// every prompt starts from what the CLI would actually do today, so
	// re-running means review, not re-typing (same contract as init).
	cfg, err := store.Read(path)
	if err != nil {
		return nil, err
	}
	existed := store.Exists(path)

	if err := configScalarKeys(s, &cfg); err != nil {
		return nil, err
	}

	// Validate before asking anything final: whatever the review
	// confirms, the store must be able to write.
	if err := configReview(s, path, cfg, existed); err != nil {
		return nil, err
	}

	if err := store.Write(path, cfg); err != nil {
		return nil, err
	}
	return &configWizardResult{Path: path}, nil
}

// configScalarKeys collects env, theme and plain — every non-list Config
// field — as one form group. Each prompt carries the field's `desc` tag,
// the very text that becomes the file comment and the help row, so the
// wizard can never explain a key differently from the file.
func configScalarKeys(s *forms.Session, cfg *config.Config) error {
	themeOptions := make([]huh.Option[string], 0, len(config.Themes))
	for _, t := range config.Themes {
		themeOptions = append(themeOptions, huh.NewOption(t, t).Selected(t == cfg.Theme))
	}
	return s.Group("CLI defaults",
		s.RequiredInput("Default environment", &cfg.Env).Description(configDescribe("Env")),
		huh.NewSelect[string]().Title("Color theme").Description(configDescribe("Theme")).
			Options(themeOptions...).Value(&cfg.Theme),
		huh.NewConfirm().Title("Plain ANSI-free output").Description(configDescribe("Plain")).Value(&cfg.Plain),
	)
}

// configReview shows the whole file as it will be written and asks once.
// A decline is the declared soft-abort: ErrAborted, nothing written.
func configReview(s *forms.Session, path string, cfg config.Config, existed bool) error {
	write := true
	if err := s.Group("Ready to write",
		huh.NewNote().Title("Review CLI configuration").Description(configSummary(cfg, existed, path)),
		huh.NewConfirm().Title("Write config file?").Affirmative("Write").Negative("Cancel").Value(&write),
	); err != nil {
		return err
	}
	if !write {
		return forms.ErrAborted
	}
	return nil
}

// configSummary renders the review block: what the answers were based on,
// then every key exactly as the file will carry it. The rows iterate
// config.Schema() reflectively — a new Config field appears in the review
// without touching this function, the same driver the file renderer and
// the help table use.
func configSummary(cfg config.Config, existed bool, path string) string {
	source := "built-in defaults (no config file)"
	if existed {
		source = "the existing " + filepath.Base(path)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  based on:   %s\n", source)
	v := reflect.ValueOf(cfg)
	for _, f := range config.Schema() {
		fmt.Fprintf(&b, "  %-12s%v\n", f.Key+":", v.FieldByName(f.Name))
	}
	b.WriteString("  (per-project state lives beside it in workspaces.yaml,\n" +
		"   maintained by 'domus env activate')")
	return b.String()
}

// configDescribe pulls a field's `desc` tag from the schema so prompts
// explain each key with the same words as the generated file and the help
// table.
func configDescribe(field string) string {
	for _, f := range config.Schema() {
		if f.Name == field {
			return f.Desc
		}
	}
	return ""
}
