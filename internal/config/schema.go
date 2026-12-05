// Reflection over the Config schema — the single source of truth driving
// three outputs from the same struct tags: the documented YAML renderer
// (what Store writes), the Field schema (what `config set` key matching and
// the interactive wizard build on), and the help table (`domus config
// --help`). A new Config field appears in all of them without touching a
// renderer, so none of them can go stale.

package config

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// fileHeader is the preamble above the generated keys. The per-key comments
// come from the desc tags; this block explains the file itself.
const fileHeader = `# Domus CLI user configuration.
#
# Every setting is optional and resolves in this order:
#   command-line flag > DOMUS_* environment variable > this file > default.
# Create it with 'domus config init', edit it with 'domus config set'
# (the whole file as a wizard) or 'domus config set <key> <value>' (one
# key), open it in your editor with 'domus config edit', delete it with
# 'domus config remove' - or hand-edit it right now, the comments explain
# every key. Per-project memory (activated environments) lives beside this
# file in workspaces.yaml, maintained by 'domus env activate'; the
# reference of all keys also prints in 'domus config --help'.

`

// render builds the documented YAML for cfg: header block, then one
// comment-wrapped desc + key line per struct field, values via yaml.v3 so
// quoting stays correct. Driven by reflection, so a new Config field appears
// in the file and in the help without touching either renderer.
func render(cfg Config) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(fileHeader)

	t := reflect.TypeOf(cfg)
	v := reflect.ValueOf(cfg)
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		key := yamlKey(field)
		writeComments(&b, field.Tag.Get("desc"))

		value := v.Field(i)
		if field.Type.Kind() == reflect.Slice {
			if value.Len() == 0 {
				b.WriteString(key)
				b.WriteString(": []\n")
				continue
			}
			b.WriteString(key)
			b.WriteString(":\n")
			seq, err := yaml.Marshal(value.Interface())
			if err != nil {
				return nil, fmt.Errorf("failed to render config file: %w", err)
			}
			// Re-indent to the layout the node encoder produces (yaml.v3
			// indents sequences under a key), so every list field renders
			// one and the same file shape whether init or a later merge
			// writes it.
			for _, line := range strings.Split(strings.TrimRight(string(seq), "\n"), "\n") {
				b.WriteString("  ")
				b.WriteString(line)
				b.WriteByte('\n')
			}
			continue
		}

		scalar, err := yaml.Marshal(value.Interface())
		if err != nil {
			return nil, fmt.Errorf("failed to render config file: %w", err)
		}
		b.WriteString(key)
		b.WriteString(": ")
		b.WriteString(strings.TrimRight(string(scalar), "\n"))
		b.WriteByte('\n')
	}
	return b.Bytes(), nil
}

// Field is one top-level key of the Config schema: the Go field name to
// reach it reflectively, its file key, its type, and its `desc` tag.
type Field struct {
	Name string
	Key  string
	Type reflect.Type
	Desc string
}

// Schema lists every Config key in file order, generated from the same
// struct tags as the file comments and the help text — so reflective
// drivers (`config set` key matching, the interactive wizard's prompts)
// can never drift from what the CLI actually reads.
func Schema() []Field {
	t := reflect.TypeOf(Config{})
	out := make([]Field, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		out = append(out, Field{Name: f.Name, Key: yamlKey(f), Type: f.Type, Desc: f.Tag.Get("desc")})
	}
	return out
}

// HelpText is the field reference printed by `domus config --help` and
// `domus config init --help`: every key, its type and default, and the
// same description the generated file carries. Reflection over Config is
// the whole implementation — the help cannot go stale.
func HelpText() string {
	defaults := reflect.ValueOf(Defaults())
	t := reflect.TypeOf(Config{})

	width := 0
	for i := 0; i < t.NumField(); i++ {
		if n := len(yamlKey(t.Field(i))); n > width {
			width = n
		}
	}

	var b strings.Builder
	b.WriteString("USER CONFIG FILE KEYS\n")
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		writeHelpRow(&b, "", field, defaults.Field(i), width)

		if elem := sequenceElement(field.Type); elem != nil {
			for j := 0; j < elem.NumField(); j++ {
				writeHelpRow(&b, "  ", elem.Field(j), reflect.Value{}, width)
			}
		}
	}
	return b.String()
}

func writeHelpRow(b *strings.Builder, indent string, field reflect.StructField, value reflect.Value, width int) {
	key := indent + yamlKey(field)
	def := ""
	if value.IsValid() {
		def = " (default: " + defaultValueText(value) + ")"
	}
	fmt.Fprintf(b, "\n  %-*s  %s%s\n", width+2, key, fieldTypeName(field.Type), def)
	for _, line := range strings.Split(wrapComment(field.Tag.Get("desc")), "\n") {
		fmt.Fprintf(b, "      %s\n", line)
	}
}

// fieldTypeName names a field for the help table: string, bool, list of
// <entry>, nested struct.
func fieldTypeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Slice:
		if elem := sequenceElement(t); elem != nil && elem.Kind() == reflect.Struct {
			return "list of entries"
		}
		return "list"
	default:
		return t.Kind().String()
	}
}

func defaultValueText(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		if s := v.String(); s != "" {
			return s
		}
		return "empty"
	case reflect.Bool:
		return fmt.Sprintf("%t", v.Bool())
	default:
		return fmt.Sprintf("%v", v.Interface())
	}
}

// sequenceElement returns the struct element type of a slice of structs,
// or nil for anything else (HelpText lists entry keys under their list).
func sequenceElement(t reflect.Type) reflect.Type {
	if t.Kind() != reflect.Slice {
		return nil
	}
	if elem := t.Elem(); elem.Kind() == reflect.Struct {
		return elem
	}
	return nil
}

// yamlKey is the file key for a field: the yaml tag minus options, falling
// back to the lowercased Go name.
func yamlKey(field reflect.StructField) string {
	tag := field.Tag.Get("yaml")
	if tag == "" || tag == "-" {
		return strings.ToLower(field.Name)
	}
	return strings.Split(tag, ",")[0]
}

// writeComments emits a desc as a wrapped "# ..." comment block above a key.
func writeComments(b *bytes.Buffer, desc string) {
	for _, line := range strings.Split(wrapComment(desc), "\n") {
		b.WriteString("# ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

// wrapComment folds text to comment width, preserving explicit line breaks.
func wrapComment(text string) string {
	const width = 72
	var out []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			out = append(out, "")
			continue
		}
		line := strings.Builder{}
		for _, word := range strings.Fields(para) {
			if line.Len() > 0 && line.Len()+1+len(word) > width {
				out = append(out, line.String())
				line.Reset()
			}
			if line.Len() > 0 {
				line.WriteByte(' ')
			}
			line.WriteString(word)
		}
		out = append(out, line.String())
	}
	return strings.Join(out, "\n")
}
