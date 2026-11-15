package cli

import (
	"context"
	"errors"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// The wizard vocabulary — the abort sentinel, the presentation options,
// and the palette — lives in internal/forms, shared with the config
// wizard so both flows look and behave identically. These aliases let
// callers spell them wizard.Options / wizard.Palette; the sentinel is
// referred to as forms.ErrAborted, the one name every aborting flow
// shares (see internal/cli/config.go).
type (
	Options = forms.Options
	Palette = forms.Palette
)

// Result reports what init wrote so the CLI can render next steps.
type interviewResult struct {
	Path         string
	Environments []string
}

// runProjectInterview drives the init interview and writes project.yaml under paths.
// ctx cancels every prompt: Ctrl+C (SIGINT cancels the context in main)
// aborts mid-form, styled and accessible alike — nothing is ever written
// after a cancellation.
//
// An existing project.yaml (the shipped sample on a fresh clone) is an
// editable source of truth: every user-facing value loads into the answers
// model, while the generator rebuilds dev plus exactly one selected hosting
// environment from the resulting spec. Without an existing file the wizard
// starts from the built-in defaults (see project.DefaultBase), so init can create
// the template in any directory. cfg reads project.yaml — the CLI passes a
// *config.Manager.
func runProjectInterview(ctx context.Context, paths project.Paths, cfg project.ConfigLoader, opts forms.Options) (*interviewResult, error) {
	w := &projectInterview{Session: forms.New(ctx, opts)}

	existing, err := project.ExistingOrDefaults(cfg, paths)
	if err != nil {
		return nil, err
	}

	answers := project.NewAnswers(existing)
	if err := w.collectAnswers(answers, existing); err != nil {
		return nil, err
	}
	answers.Normalize()
	spec := answers.ToSpec(existing.Shared)
	if _, err := spec.YAML(); err != nil { // validate before asking anything else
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

	data, err := spec.YAML()
	if err != nil {
		return nil, err
	}
	proj, err := project.WriteSpec(cfg, paths, data)
	if err != nil {
		return nil, err
	}
	return &interviewResult{Path: paths.ProjectFile, Environments: proj.SortedEnvironmentNames()}, nil
}

// projectInterview binds the shared form session to the project prompts: every
// section builds groups through Session.Group, whose current values
// double as their defaults.
type projectInterview struct {
	*forms.Session
}

// slugInput is RequiredInput plus the tight project-slug contract (see
// projectSlugPattern): the value becomes the docker compose project name
// and the /opt/<slug> folder, so the wizard refuses on the spot anything
// the generator would later reject.
func (w *projectInterview) slugInput(title string, value *string) *huh.Input {
	return w.Input(title, value).Validate(func(v string) error {
		if strings.TrimSpace(v) == "" {
			if w.Accessible() && *value != "" {
				return nil
			}
			return errors.New("a value is required")
		}
		return project.ValidateSlug(v)
	})
}
