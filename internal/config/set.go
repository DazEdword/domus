// The `domus config set` store operations: merge one key into the user
// config file through the schema, and validate raw arguments per field
// type. The interactive collection of those keys is an interview and lives
// at the CLI edge (internal/cli/config_interview.go); this file knows only
// the file and its schema.

package config

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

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
		return Config{}, "", fmt.Errorf("unknown config key %q (known keys: %s — see 'domus config --help')",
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
		return "", fmt.Errorf("%s cannot be set from one argument — edit it with the interactive 'domus config set'; "+
			"a scalar argument cannot express it", field.Key)
	}
}
