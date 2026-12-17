package forms

import (
	"context"
	"errors"

	"charm.land/huh/v2"
)

// Step is one stage of a multi-stage wizard: Fields builds its prompts,
// Skip hides it while true, Save runs forward-exit checks after its
// fields are answered.
//
// Styled runs render the steps as ONE huh form (per-stage groups, native
// back/forth via the footer-advertised keys, hides re-evaluated per
// keystroke); accessible runs prompt the visible steps linearly — line
// terminals can't scroll back, so plain mode has no undo and relies on
// pre-filled re-runs.
//
// Field-level derivations belong on SyncInput/SyncConfirm/SyncSelect, not
// Save: Save only runs at step boundaries.
type Step struct {
	Title  string
	Fields func() []huh.Field
	Skip   func() bool
	Save   func() error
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
	return s.wizardStyled(steps)
}

func (s *Session) wizardAccessible(steps []Step) error {
	for _, step := range steps {
		if skipped(step) || step.Fields == nil {
			continue
		}
		if fields := step.Fields(); len(fields) > 0 {
			if err := s.Group(step.Title, fields...); err != nil {
				return err
			}
			s.runSyncs(fields)
		}
		if err := saveStep(step); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) wizardStyled(steps []Step) error {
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
	return s.saveStyled(steps)
}

// styledForm builds the multi-group form. Split out so tests can pump
// messages through it without owning a terminal.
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
		if step.Skip != nil {
			group.WithHideFunc(step.Skip)
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return nil, false
	}
	return huh.NewForm(groups...).WithKeyMap(keyMap()).WithShowHelp(true).WithTheme(s.theme()), true
}

// saveStyled runs each still-visible step's Save after the form commits.
func (s *Session) saveStyled(steps []Step) error {
	for _, step := range steps {
		if skipped(step) {
			continue
		}
		if err := saveStep(step); err != nil {
			return err
		}
	}
	return nil
}

func skipped(step Step) bool {
	return step.Skip != nil && step.Skip()
}

func saveStep(step Step) error {
	if step.Save == nil {
		return nil
	}
	return step.Save()
}

// syncAccessor runs a derivation on every write. huh v2.0.3 removed
// OnChange, and Accessor.Set is the one write choke point both runners
// share — if upstream restores a mutation hook, retire this type. Syncs
// must be idempotent: huh re-Sets unchanged values.
type syncAccessor[T any] struct {
	inner huh.Accessor[T]
	sync  func()
}

func (a syncAccessor[T]) Get() T { return a.inner.Get() }

func (a *syncAccessor[T]) Set(value T) {
	a.inner.Set(value)
	a.sync()
}

// SyncInput runs sync on every edit in either mode; SyncConfirm is the
// same for yes/no. target is the pointer already passed to .Value — huh
// gives no way to read a field's bound pointer back.
func (s *Session) SyncInput(input *huh.Input, target *string, sync func()) *huh.Input {
	if sync == nil {
		return input
	}
	return input.Accessor(&syncAccessor[string]{inner: huh.NewPointerAccessor(target), sync: sync})
}

// SyncConfirm is SyncInput for a yes/no field.
func (s *Session) SyncConfirm(confirm *huh.Confirm, target *bool, sync func()) *huh.Confirm {
	if sync == nil {
		return confirm
	}
	return confirm.Accessor(&syncAccessor[bool]{inner: huh.NewPointerAccessor(target), sync: sync})
}

// SyncSelect is SyncInput for a select — a package function only because
// Go forbids generic methods.
//
// Accessible mode must NOT swap the accessor: Select.RunAccessible picks
// its default answer by type-switching on *huh.PointerAccessor, and a
// wrapper makes blank/EOF resolve to option index -1 — a real panic. The
// sync is parked on the session instead and fires at step end, not per
// keystroke: a select's derivation cannot feed other prompts of the same
// step in plain mode, so the wizards keep every select alone in its step.
func SyncSelect[T comparable](s *Session, sel *huh.Select[T], target *T, sync func()) *huh.Select[T] {
	if sync == nil {
		return sel
	}
	if s.opts.Accessible {
		s.registerSync(sel, sync)
		return sel
	}
	return sel.Accessor(&syncAccessor[T]{inner: huh.NewPointerAccessor(target), sync: sync})
}

// registerSync parks a deferred derivation for an untouchable accessor.
func (s *Session) registerSync(field huh.Field, sync func()) {
	if s.syncs == nil {
		s.syncs = map[huh.Field]func(){}
	}
	s.syncs[field] = sync
}

// runSyncs fires registered derivations after a step's prompts.
func (s *Session) runSyncs(fields []huh.Field) {
	for _, field := range fields {
		if sync := s.syncs[field]; sync != nil {
			sync()
		}
	}
}

// LiveNote seeds description for line prompts (which never refresh) and
// binds the live func for styled forms. Same seed-then-func pattern
// applies inline: .Title(seed).TitleFunc(fn, bindings).
func LiveNote(title, description string, descriptionFn func() string, bindings any) *huh.Note {
	return huh.NewNote().Title(title).Description(description).DescriptionFunc(descriptionFn, bindings)
}
