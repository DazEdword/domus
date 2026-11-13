// `akalule config set`: the interactive wizard that collects every key of
// the CLI user configuration file — existing values pre-filled, the
// documented defaults suggested for anything unset, the whole file written
// after one review — plus the single-key edit path. Per-project state
// (workspaces.yaml) is deliberately not part of it: 'env activate' owns
// that file. Presentation is delegated to internal/forms, shared with the
// init wizard, so the two flows are functionally and aesthetically
// identical: same huh groups, same palette, same Enter advances, same
// accessible line prompts, same review-before-write gate.

package config

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/akalule-cloud/internal/forms"
)

// Result reports what the wizard wrote so the CLI can render next steps.
type Result struct {
	Path string
}

// themeKey names the one string field with an enumerated contract: the
// exact values ui.resolvePalette switches on.
const themeKey = "theme"

// Set merges one key into the config file at path and rewrites the whole
// documented file (other keys keep their stored values; unset ones land on
// their documented defaults, and a missing file is bootstrapped the same
// way). It returns the resulting config plus the value as stored —
// trimmed, and lower-cased for the theme — so the caller can report what
// actually went into the file.
func Set(store *Store, path, key, value string) (Config, string, error) {
	cfg, err := store.Read(path)
	if err != nil {
		return Config{}, "", err
	}
	field, ok := lookupKey(key)
	if !ok {
		return Config{}, "", fmt.Errorf("unknown config key %q (known keys: %s — see 'akalule config --help')",
			key, strings.Join(schemaKeys(), ", "))
	}
	stored, err := parseValue(field, reflect.ValueOf(&cfg).Elem().FieldByName(field.Name), value)
	if err != nil {
		return Config{}, "", err
	}
	if err := store.Write(path, cfg); err != nil {
		return Config{}, "", err
	}
	return cfg, stored, nil
}

// lookupKey resolves a user-typed key onto the schema: case-insensitive,
// whitespace-tolerant, keyed by the file names (yaml tags) — the same
// reflection that generates the file comments and the help table.
func lookupKey(key string) (Field, bool) {
	want := strings.ToLower(strings.TrimSpace(key))
	for _, f := range Schema() {
		if f.Key == want {
			return f, true
		}
	}
	return Field{}, false
}

func schemaKeys() []string {
	fields := Schema()
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		keys = append(keys, f.Key)
	}
	return keys
}

// parseValue validates and stores one raw `set` argument according to the
// field's schema type, returning the value as written. Lists are the
// wizard's and 'env activate”s business; a scalar argument cannot
// express them, so they are refused with guidance instead of guessed at.
func parseValue(field Field, target reflect.Value, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	switch field.Type.Kind() {
	case reflect.String:
		if value == "" {
			return "", fmt.Errorf("%s: a value is required (an empty string does not unset the key)", field.Key)
		}
		if field.Key == themeKey {
			value = strings.ToLower(value)
			if !slices.Contains(Themes, value) {
				return "", fmt.Errorf("theme must be one of %s", strings.Join(Themes, ", "))
			}
		}
		target.SetString(value)
		return value, nil
	case reflect.Bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return "", fmt.Errorf("%s must be true or false", field.Key)
		}
		target.SetBool(b)
		return strconv.FormatBool(b), nil
	default:
		return "", fmt.Errorf("%s cannot be set from one argument — edit it with the interactive 'akalule config set'; "+
			"a scalar argument cannot express it", field.Key)
	}
}

// Run drives the interactive config wizard. ctx cancels every prompt:
// Ctrl+C aborts mid-form, styled and accessible alike — nothing is ever
// written after a cancellation. forms.ErrAborted means the user declined
// the review or cancelled: not an error, but nothing was written.
func Run(ctx context.Context, store *Store, path string, opts forms.Options) (*Result, error) {
	s := forms.New(ctx, opts)

	// The stored file, or the documented defaults where a key is unset:
	// every prompt starts from what the CLI would actually do today, so
	// re-running means review, not re-typing (same contract as init).
	cfg, err := store.Read(path)
	if err != nil {
		return nil, err
	}
	existed := store.Exists(path)

	if err := scalarKeys(s, &cfg); err != nil {
		return nil, err
	}

	// Validate before asking anything final: whatever the review
	// confirms, the store must be able to write.
	if err := review(s, path, cfg, existed); err != nil {
		return nil, err
	}

	if err := store.Write(path, cfg); err != nil {
		return nil, err
	}
	return &Result{Path: path}, nil
}

// scalarKeys collects env, theme and plain — every non-list Config field —
// as one form group. Each prompt carries the field's `desc` tag, the very
// text that becomes the file comment and the help row, so the wizard can
// never explain a key differently from the file.
func scalarKeys(s *forms.Session, cfg *Config) error {
	themeOptions := make([]huh.Option[string], 0, len(Themes))
	for _, t := range Themes {
		themeOptions = append(themeOptions, huh.NewOption(t, t).Selected(t == cfg.Theme))
	}
	return s.Group("CLI defaults",
		s.RequiredInput("Default environment", &cfg.Env).Description(describe("Env")),
		huh.NewSelect[string]().Title("Color theme").Description(describe("Theme")).
			Options(themeOptions...).Value(&cfg.Theme),
		huh.NewConfirm().Title("Plain ANSI-free output").Description(describe("Plain")).Value(&cfg.Plain),
	)
}

// review shows the whole file as it will be written and asks once. A
// decline is the declared soft-abort: ErrAborted, nothing written.
func review(s *forms.Session, path string, cfg Config, existed bool) error {
	write := true
	if err := s.Group("Ready to write",
		huh.NewNote().Title("Review CLI configuration").Description(Summary(cfg, existed, path)),
		huh.NewConfirm().Title("Write config file?").Affirmative("Write").Negative("Cancel").Value(&write),
	); err != nil {
		return err
	}
	if !write {
		return forms.ErrAborted
	}
	return nil
}

// Summary renders the review block: what the answers were based on, then
// every key exactly as the file will carry it.
func Summary(cfg Config, existed bool, path string) string {
	source := "built-in defaults (no config file)"
	if existed {
		source = "the existing " + filepath.Base(path)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  based on:   %s\n", source)
	fmt.Fprintf(&b, "  env:        %s\n", cfg.Env)
	fmt.Fprintf(&b, "  theme:      %s\n", cfg.Theme)
	fmt.Fprintf(&b, "  plain:      %t\n", cfg.Plain)
	b.WriteString("  (per-project state lives beside it in workspaces.yaml,\n" +
		"   maintained by 'akalule env activate')")
	return b.String()
}

// describe pulls a field's `desc` tag from the schema so prompts explain
// each key with the same words as the generated file and the help table.
func describe(field string) string {
	for _, f := range Schema() {
		if f.Name == field {
			return f.Desc
		}
	}
	return ""
}
