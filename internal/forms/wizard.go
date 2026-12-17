package forms

import (
	"context"
	"errors"

	"charm.land/huh/v2"
)

// Step is one wizard stage. Styled runs render every stage as ONE huh form
// (per-stage groups, native back/forth, hides re-evaluated per keystroke);
// accessible prompts the visible stages linearly. There is no field-change
// hook and no stage Save: reactive display rides on huh's live funcs bound
// to the answers, and consequences settle in plain Go between Wizard calls.
type Step struct {
	Title  string
	Fields func() []huh.Field
	Hide   func() bool
}

// Wizard runs the steps. Cancellation and user aborts surface as
// ErrAborted; the caller owns any commit.
func (s *Session) Wizard(steps ...Step) error {
	if err := s.ctx.Err(); err != nil {
		return ErrAborted
	}
	if s.opts.Accessible {
		return s.wizardAccessible(steps)
	}
	form, ok := s.styledForm(steps)
	if !ok {
		return nil
	}
	if err := form.RunWithContext(s.ctx); err != nil {
		if errors.Is(err, huh.ErrUserAborted) || errors.Is(err, context.Canceled) {
			return ErrAborted
		}
		return err
	}
	return nil
}

func (s *Session) wizardAccessible(steps []Step) error {
	for _, step := range steps {
		if hidden(step) || step.Fields == nil {
			continue
		}
		if fields := step.Fields(); len(fields) > 0 {
			if err := s.Group(step.Title, fields...); err != nil {
				return err
			}
		}
	}
	return nil
}

// styledForm builds the multi-group form; split out so driver tests can
// run the form without owning a terminal.
func (s *Session) styledForm(steps []Step) (*huh.Form, bool) {
	groups := make([]*huh.Group, 0, len(steps))
	for _, step := range steps {
		if step.Fields == nil {
			continue
		}
		fields := step.Fields()
		if len(fields) == 0 {
			continue
		}
		group := huh.NewGroup(fields...)
		if step.Title != "" {
			group.Title(step.Title)
		}
		if step.Hide != nil {
			group.WithHideFunc(step.Hide)
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return nil, false
	}
	return huh.NewForm(groups...).WithKeyMap(keyMap()).WithShowHelp(true).WithTheme(s.theme()), true
}

func hidden(step Step) bool {
	return step.Hide != nil && step.Hide()
}

// LiveNote seeds description for line prompts (which never refresh) and
// binds the live func for styled forms.
func LiveNote(title, description string, descriptionFn func() string, bindings any) *huh.Note {
	return huh.NewNote().Title(title).Description(description).DescriptionFunc(descriptionFn, bindings)
}
