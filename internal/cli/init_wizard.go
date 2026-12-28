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

// wizardResult reports where the wizard wrote project.yaml.
type wizardResult struct {
	Path string
}

// runProjectWizard runs the wizard and writes project.yaml.
func runProjectWizard(ctx context.Context, paths project.Paths, cfg project.ConfigLoader, opts forms.Options) (*wizardResult, error) {
	w := &projectWizard{Session: forms.New(ctx, opts)}

	existing, err := project.ExistingOrDefaults(cfg, paths)
	if err != nil {
		return nil, err
	}

	answers := project.NewAnswers(existing)
	seedTimezone(answers, existing)
	flow := newProjectFlow(w, answers, existing)
	if err := flow.run(); err != nil {
		return nil, err
	}
	if !flow.write {
		return nil, forms.ErrAborted
	}
	if _, err := project.WriteSpec(cfg, paths, flow.rendered); err != nil {
		return nil, err
	}
	return &wizardResult{Path: paths.ProjectFile}, nil
}

// detectTimezone is a test seam for zone detection.
var detectTimezone = project.DetectTimezone

// seedTimezone pre-fills from the machine unless the file sets app_timezone.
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

// guardedInput requires a valid answer unless an accessible blank keeps the pre-fill.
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

// suggestionInput prompts a derive-from-blank answer; blank defers to project.Answers.Resolve.
func (w *projectWizard) suggestionInput(title string, value *string, suggest func() string, bindings any, check func(string) error) *huh.Input {
	shown := strings.TrimSpace(*value)
	if shown == "" {
		shown = strings.TrimSpace(suggest())
	}
	in := huh.NewInput().
		Title(w.PlainHint(title, shown)).
		Value(value).
		Placeholder(suggest()).PlaceholderFunc(suggest, bindings)
	if check == nil {
		return in
	}
	return in.Validate(func(v string) error {
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return check(v)
	})
}
