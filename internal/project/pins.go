package project

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/dazedword/domus/internal/config"
)

func DefaultImages() map[string]string { return ImagesMap(DefaultBase().Images) }

// ImagesMap reflects a config.Images into its project.yaml key -> ref form, so
// the reconciler keys on exactly the names the manifest uses.
func ImagesMap(imgs config.Images) map[string]string {
	out := make(map[string]string)
	v, t := reflect.ValueOf(imgs), reflect.TypeOf(imgs)
	for i := 0; i < t.NumField(); i++ {
		key := t.Field(i).Tag.Get("yaml")
		if key == "" || key == "-" {
			continue
		}
		out[key] = v.Field(i).String()
	}
	return out
}

// PinChange is one manifest pin upgrade moves to the repo default.
type PinChange struct {
	Key      string
	From     string
	To       string
	NewlySet bool
}

func PlanImagePins(current, baseline, defaults map[string]string) (changes []PinChange, preserved []string) {
	for key, def := range defaults {
		cur, present := current[key]
		_, wasTracked := baseline[key]
		switch {
		case !present:
			if wasTracked { // removed by operator
				continue
			}
			changes = append(changes, PinChange{Key: key, To: def, NewlySet: true})
		case cur == def:
			// already at the repo default
		case wasTracked && cur == baseline[key]:
			changes = append(changes, PinChange{Key: key, From: cur, To: def}) // untouched default
		case wasTracked:
			preserved = append(preserved, key) // customized
		default: // legacy: no baseline recorded
			if imageRepo(cur) == imageRepo(def) {
				changes = append(changes, PinChange{Key: key, From: cur, To: def})
			} else {
				preserved = append(preserved, key)
			}
		}
	}
	slices.SortFunc(changes, func(a, b PinChange) int { return strings.Compare(a.Key, b.Key) })
	slices.Sort(preserved)
	return changes, preserved
}

func imageRepo(ref string) string {
	if i := strings.IndexByte(ref, '@'); i >= 0 {
		return ref[:i]
	}
	if j := strings.LastIndexByte(ref, ':'); j > strings.LastIndexByte(ref, '/') {
		return ref[:j]
	}
	return ref
}

func WriteImagePins(path string, changes []PinChange) error {
	if len(changes) == 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read project.yaml: %w", err)
	}
	updates := make(map[string]string, len(changes))
	for _, c := range changes {
		updates[c.Key] = c.To
	}

	text := string(data)
	nl := ""
	if strings.HasSuffix(text, "\n") {
		nl = "\n"
		text = strings.TrimSuffix(text, "\n")
	}
	out, ok := rewriteImages(strings.Split(text, "\n"), updates)
	if !ok {
		return fmt.Errorf("project.yaml has no shared.images mapping to update")
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")+nl), 0o644); err != nil {
		return fmt.Errorf("failed to write project.yaml: %w", err)
	}
	return nil
}

func rewriteImages(lines []string, updates map[string]string) (newLines []string, ok bool) {
	sharedLine := indexOfTopKey(lines, "shared")
	if sharedLine < 0 {
		return lines, false
	}
	rel := indexOfChildKey(lines[sharedLine+1:], "images")
	if rel < 0 {
		return lines, false
	}
	imgLine := sharedLine + 1 + rel
	imgIndent := indentOf(lines[imgLine])
	childIndent := -1
	lastChild := imgLine

	for j := imgLine + 1; j < len(lines); j++ {
		ln := lines[j]
		if isBlankOrComment(ln) {
			continue
		}
		ind := indentOf(ln)
		if ind <= imgIndent {
			break // left the images mapping
		}
		if childIndent == -1 {
			childIndent = ind
		}
		if ind != childIndent {
			continue // nested value (none expected under images), skip
		}
		lastChild = j
		key := mapKey(ln)
		if v, hit := updates[key]; hit {
			lines[j] = replaceValue(ln, v)
			delete(updates, key)
		}
	}
	if childIndent == -1 {
		childIndent = imgIndent + 2 // empty images block: invent a child indent
		lastChild = imgLine
	}

	// Append keys the block never had (newly bundled services), sorted for a
	// stable diff.
	if len(updates) > 0 {
		pad := strings.Repeat(" ", childIndent)
		add := make([]string, 0, len(updates))
		for _, k := range slices.Sorted(maps.Keys(updates)) {
			add = append(add, pad+k+": "+updates[k])
		}
		lines = slices.Insert(lines, lastChild+1, add...)
	}
	return lines, true
}

// indexOfTopKey returns the line index of a top-level mapping key ("shared:").
func indexOfTopKey(lines []string, key string) int {
	for i, ln := range lines {
		if !isBlankOrComment(ln) && indentOf(ln) == 0 && mapKey(ln) == key {
			return i
		}
	}
	return -1
}

// indexOfChildKey finds the first mapping key at indent > 0 within the remaining
// lines, stopping at the first dedent to column 0 (a new top-level key).
func indexOfChildKey(lines []string, key string) int {
	for i, ln := range lines {
		if isBlankOrComment(ln) {
			continue
		}
		if indentOf(ln) == 0 {
			return -1 // left the parent block before finding the key
		}
		if mapKey(ln) == key {
			return i
		}
	}
	return -1
}

func isBlankOrComment(ln string) bool {
	t := strings.TrimLeft(ln, " \t")
	return t == "" || strings.HasPrefix(t, "#")
}

func indentOf(ln string) int {
	return len(ln) - len(strings.TrimLeft(ln, " "))
}

// mapKey extracts a mapping key: the text before the first ": " or a trailing
// ":" (for a parent key). Returns "" when the line isn't a mapping entry.
func mapKey(ln string) string {
	s := strings.TrimLeft(ln, " \t")
	if before, _, ok := strings.Cut(s, ": "); ok {
		return before
	}
	if before, ok := strings.CutSuffix(s, ":"); ok {
		return before
	}
	return ""
}

// replaceValue swaps the scalar after "<indent><key>: " while preserving the
// indent, the key, and any trailing " # comment".
func replaceValue(line, val string) string {
	idx := strings.Index(line, ": ")
	if idx < 0 {
		return line
	}
	prefix, rest := line[:idx+2], line[idx+2:]
	comment := ""
	if ci := strings.Index(rest, " #"); ci >= 0 {
		comment = rest[ci:]
	}
	return prefix + val + comment
}
