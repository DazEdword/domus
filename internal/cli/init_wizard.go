package cli

import (
	"context"
	"errors"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// wizardResult names the file the CLI reports in its receipt.
type wizardResult struct {
	Path string
}

// runProjectWizard drives the init wizard and writes project.yaml under
// paths. An existing project.yaml seeds the answers; without one the
// wizard starts from project.DefaultBase. A cancelled ctx aborts
// mid-form with nothing written.
func runProjectWizard(ctx context.Context, paths project.Paths, cfg project.ConfigLoader, opts forms.Options) (*wizardResult, error) {
	w := &projectWizard{Session: forms.New(ctx, opts)}

	existing, err := project.ExistingOrDefaults(cfg, paths)
	if err != nil {
		return nil, err
	}

	answers := project.NewAnswers(existing)
	seedTimezone(answers, existing)
	if err := w.collectAnswers(answers, existing); err != nil {
		return nil, err
	}
	answers.Normalize()
	spec := answers.ToSpec(existing.Shared)
	data, err := spec.YAML()
	if err != nil {
		// Render before the review: confirming can only approve what the
		// writer can produce.
		return nil, err
	}

	write := true
	if err := w.Group("Ready to write",
		huh.NewNote().Title("Review project configuration").Description(answers.Summary()),
		huh.NewConfirm().Title("Write project.yaml?").Affirmative("Write").Negative("Cancel").Value(&write),
	); err != nil {
		return nil, err
	}
	if !write {
		return nil, forms.ErrAborted
	}

	if _, err := project.WriteSpec(cfg, paths, data); err != nil {
		return nil, err
	}
	return &wizardResult{Path: paths.ProjectFile}, nil
}

// detectTimezone is a seam so tests never depend on the runner's zone.
var detectTimezone = project.DetectTimezone

// seedTimezone pre-fills a zone-less project's prompt from the machine;
// nothing detected opens the prompt empty, forcing a real answer. A file
// that carries app_timezone keeps its word.
func seedTimezone(a *project.Answers, existing *config.Project) {
	if existing.Shared.AppTimezone != "" {
		return
	}
	a.Timezone = ""
	if zone, ok := detectTimezone(); ok {
		a.Timezone = zone
	}
}

// projectWizard binds the shared form session to the project prompts.
type projectWizard struct {
	*forms.Session
}

// guardedInput requires an answer that satisfies check — the same guard
// the generator applies. In accessible mode a blank keeps the (hidden)
// pre-fill.
func (w *projectWizard) guardedInput(title string, value *string, check func(string) error) *huh.Input {
	return w.Input(title, value).Validate(func(v string) error {
		if strings.TrimSpace(v) == "" {
			if w.Accessible() && *value != "" {
				return nil
			}
			return errors.New("a value is required")
		}
		return check(v)
	})
}

// slugInput guards the project slug: compose project name, /opt/<slug>,
// volume prefix.
func (w *projectWizard) slugInput(title string, value *string) *huh.Input {
	return w.guardedInput(title, value, project.ValidateSlug)
}
