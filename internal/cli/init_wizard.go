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

// runProjectWizard drives the init wizard and writes project.yaml.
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

	// flow.run rendered exactly the bytes the review confirmed; writing
	// what was never rendered is not a thing that gets this far.
	if _, err := project.WriteSpec(cfg, paths, flow.rendered); err != nil {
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

// suggestionInput is a prompt whose blank answer accepts the generated
// suggestion: the placeholder shows it live (huh re-evaluates the func
// whenever the bound struct changes) and project.Answers.Resolve takes it
// at the phase boundary. A typed value must satisfy check, when one is
// given; a pre-filled answer from the file survives a blank Enter.
func (w *projectWizard) suggestionInput(title string, value *string, suggest func() string, bindings any, check func(string) error) *huh.Input {
	in := w.Input(title, value).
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
