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

// runConfigSetWizard is `domus config set` with no arguments: terminal
// gate, wizard, receipt.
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
		// Declining the write or Ctrl+C both mean nothing happened:
		// soft-abort, never an error.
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

// configWizardResult feeds the command's receipt.
type configWizardResult struct {
	Path string
}

// runConfigWizard collects every key of the user config file — existing
// values pre-filled, unset ones suggesting the documented defaults — and
// writes the whole file after one review. workspaces.yaml is not part of
// it: 'env activate' owns that file. The conversation shares
// internal/forms with init, so both wizards look and behave alike.
func runConfigWizard(ctx context.Context, store *config.Store, path string, opts forms.Options) (*configWizardResult, error) {
	s := forms.New(ctx, opts)

	cfg, err := store.Read(path)
	if err != nil {
		return nil, err
	}
	existed := store.Exists(path)

	write := true
	if err := s.Wizard(configSteps(s, &cfg, existed, path, &write)...); err != nil {
		return nil, err
	}
	if !write {
		return nil, forms.ErrAborted
	}

	if err := store.Write(path, cfg); err != nil {
		return nil, err
	}
	return &configWizardResult{Path: path}, nil
}

// configSteps collects the non-list Config fields as one navigable stage,
// then the review. Prompts carry each field's `desc` tag — the very text
// that becomes the file comment and the help row — so the wizard can
// never explain a key differently from the file.
func configSteps(s *forms.Session, cfg *config.Config, existed bool, path string, write *bool) []forms.Step {
	themeOptions := make([]huh.Option[string], 0, len(config.Themes))
	for _, t := range config.Themes {
		themeOptions = append(themeOptions, huh.NewOption(t, t).Selected(t == cfg.Theme))
	}
	return []forms.Step{
		{
			Title: "CLI defaults",
			Fields: func() []huh.Field {
				return []huh.Field{
					s.RequiredInput("Default environment", &cfg.Env).Description(configDescribe("Env")),
					huh.NewSelect[string]().Title("Color theme").Description(configDescribe("Theme")).
						Options(themeOptions...).Value(&cfg.Theme),
					huh.NewConfirm().Title("Plain ANSI-free output").Description(configDescribe("Plain")).Value(&cfg.Plain),
				}
			},
		},
		{
			Title: "Ready to write",
			Fields: func() []huh.Field {
				summary := configSummary(*cfg, existed, path)
				return []huh.Field{
					forms.LiveNote("Review CLI configuration", summary,
						func() string { return configSummary(*cfg, existed, path) }, cfg),
					huh.NewConfirm().Title("Write config file?").Affirmative("Write").Negative("Cancel").Value(write),
				}
			},
		},
	}
}

// configSummary renders the review block: what seeded the answers, then
// every key as the file will carry it. Rows iterate config.Schema(), so a
// new Config field appears here without touching this function.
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
	b.WriteString(`  (per-project state lives beside it in workspaces.yaml,
    maintained by 'domus env activate')`)
	return b.String()
}

// configDescribe pulls a field's `desc` tag from the schema.
func configDescribe(field string) string {
	for _, f := range config.Schema() {
		if f.Name == field {
			return f.Desc
		}
	}
	return ""
}
