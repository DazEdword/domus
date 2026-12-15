package config

import (
	"reflect"
	"regexp"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEveryConfiguredFieldIsDeclared(t *testing.T) {
	cases := []struct {
		name      string
		prototype any
		s         schema
	}{
		{"shared", &Shared{}, sharedSchema},
		{"environment", &Deployment{}, deploymentSchema},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := fieldPaths(tc.prototype)
			require.NotEmpty(t, paths, "the walk found no strings to check — that is the bug, not the test")

			var unshaped, undocumented []string
			for _, p := range paths {
				_, shaped := tc.s.values[p]
				_, exempt := tc.s.inert[p]
				_, keyRule := tc.s.keys[p]
				switch {
				case shaped && exempt:
					t.Errorf("%q is both shaped and exempt: delete one", p)
				case keyRule && exempt:
					t.Errorf("%q has a key rule and an exemption: delete one", p)
				case shaped:
				case exempt, keyRule:
				default:
					unshaped = append(unshaped, p)
				}
			}

			// A rule whose path matches no field is a rename that silently
			// stopped checking anything.
			for _, p := range sortedKeys(tc.s.values) {
				if !contains(paths, p) {
					undocumented = append(undocumented, p)
				}
			}

			assert.Empty(t, unshaped,
				"fields reaching a template or a command with no shape rule (add validate.X, or an inert reason if it truly renders nowhere): %v", unshaped)
			assert.Empty(t, undocumented,
				"rules naming a path that no longer exists: %v", undocumented)
		})
	}
}

func TestInertReasonsAreStated(t *testing.T) {
	for _, s := range []schema{sharedSchema, deploymentSchema} {
		for path, reason := range s.inert {
			assert.GreaterOrEqual(t, len([]rune(reason)), 15,
				"%s: the exemption reason has to say why, not just that", path)
		}
	}
}

func TestSchemaPathsMatchYAMLTags(t *testing.T) {
	paths := fieldPaths(&Deployment{})
	sharedPaths := fieldPaths(&Shared{})

	all := map[string]bool{}
	for _, p := range append(paths, sharedPaths...) {
		all[p] = true
	}

	// A representative set, chosen because each names a field an operator is
	// likely to hand-edit and a message they should be able to grep for.
	for _, want := range []string{
		"branding.project_slug",
		"images.immich_ml",
		"subdomains.*",
		"remote_dir",
		"backup.daily_schedule",
		"compose.resources.*.cpus",
		"external_services.*.upstream",
		"authelia.notifier.smtp_address",
		"access_urls.*",
		"lldap.users.*.id",
	} {
		assert.True(t, all[want], "no field walks out under %q — the rule text would name a path project.yaml does not use", want)
	}
}

func TestDeclaredPathsAreComplete(t *testing.T) {
	literal := regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)*$`)
	for _, s := range []schema{sharedSchema, deploymentSchema} {
		for p := range s.values {
			if literal.MatchString(p) {
				continue
			}
			assert.Contains(t, p, "*",
				"%q mixes a concrete key into a wildcarded path; the rule will match nothing", p)
		}
	}
}

func fieldPaths(prototype any) []string {
	var out []string
	var walk func(t reflect.Type, path string)
	walk = func(t reflect.Type, path string) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch t.Kind() {
		case reflect.Struct:
			for i := range t.NumField() {
				f := t.Field(i)
				if f.PkgPath != "" {
					continue
				}
				name := yamlName(f)
				if name == "" || name == "-" {
					continue
				}
				walk(f.Type, join(path, name))
			}
		case reflect.Map:
			// The key is a checkable value (schema.keys); the element lives
			// under one `*` per key (schema.values).
			out = append(out, path)
			walk(t.Elem(), join(path, star))
		case reflect.Slice, reflect.Array:
			walk(t.Elem(), join(path, star))
		case reflect.String:
			out = append(out, path)
		}
	}
	walk(reflect.TypeOf(prototype), "")
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(hay []string, needle string) bool {
	for _, h := range hay {
		if h == needle {
			return true
		}
	}
	return false
}
