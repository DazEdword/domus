package project

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/distribution/reference"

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

// pinDeclared is the images twin of config.ServiceDeclared: the single home
// of "empty means unset". A manifest that predates a key (or whose value was
// blanked) declares nothing; only a non-empty ref is the operator's. Making
// the question explicit is what keeps upgrade from reading a reflected-empty
// pin as a customization and rendering `image: `.
func pinDeclared(v string) bool { return v != "" }

// WithDefaultPins resolves every undeclared pin to the repo default, leaving
// declared ones alone — the render-time twin of PlanImagePins' NewlySet.
func WithDefaultPins(imgs config.Images) config.Images {
	v := reflect.ValueOf(&imgs).Elem()
	def := reflect.ValueOf(DefaultBase().Images)
	for i := 0; i < v.NumField(); i++ {
		if !pinDeclared(v.Field(i).String()) {
			v.Field(i).SetString(def.Field(i).String())
		}
	}
	return imgs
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
		cur := current[key]
		_, wasTracked := baseline[key]
		switch {
		case !pinDeclared(cur):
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
	slices.SortFunc(changes, func(a, b PinChange) int { return cmp.Compare(a.Key, b.Key) })
	slices.Sort(preserved)
	return changes, preserved
}

func imageRepo(ref string) string {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	return named.Name()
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
	out := rewriteImages(strings.Split(text, "\n"), updates)
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")+nl), 0o644); err != nil {
		return fmt.Errorf("failed to write project.yaml: %w", err)
	}
	return nil
}

// rewriteImages applies updates inside the shared.images mapping, appending
// keys the block never had. A manifest that predates the mapping entirely
// (a hand-written shared block, or none at all) gets one created — every
// empty pin is an unset pin, and refusing to write them would strand such a
// project below 'domus upgrade' forever.
func rewriteImages(lines []string, updates map[string]string) []string {
	sharedLine := findKey(lines, "shared", 0, 0)
	if sharedLine < 0 {
		// No shared block: open one (after the header comments) with a full
		// images mapping.
		at := 0
		for at < len(lines) && isBlankOrComment(lines[at]) {
			at++
		}
		block := append([]string{"shared:", "  images:"}, pinLines(updates, 4)...)
		return slices.Insert(lines, at, block...)
	}
	rel := findKey(lines[sharedLine+1:], "images", 1, math.MaxInt)
	if rel < 0 {
		// shared has no images mapping: append an empty-block one at its tail.
		indent := indentOf(lines[sharedLine]) + 2
		block := append([]string{strings.Repeat(" ", indent) + "images:"}, pinLines(updates, indent+2)...)
		return slices.Insert(lines, sharedBlockEnd(lines, sharedLine), block...)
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
		lines = slices.Insert(lines, lastChild+1, pinLines(updates, childIndent)...)
	}
	return lines
}

// pinLines renders remaining updates as "<indent>key: ref" lines, sorted for
// a stable diff.
func pinLines(updates map[string]string, indent int) []string {
	pad := strings.Repeat(" ", indent)
	out := make([]string, 0, len(updates))
	for _, k := range slices.Sorted(maps.Keys(updates)) {
		out = append(out, pad+k+": "+updates[k])
	}
	return out
}

// sharedBlockEnd returns the line after the shared mapping's last child.
func sharedBlockEnd(lines []string, sharedLine int) int {
	end := sharedLine + 1
	for j := sharedLine + 1; j < len(lines); j++ {
		if isBlankOrComment(lines[j]) {
			continue
		}
		if indentOf(lines[j]) <= indentOf(lines[sharedLine]) {
			break
		}
		end = j + 1
	}
	return end
}

func findKey(lines []string, key string, minIndent, maxIndent int) int {
	for i, ln := range lines {
		if isBlankOrComment(ln) {
			continue
		}
		ind := indentOf(ln)
		if ind < minIndent {
			return -1 // dedented out of the block we were searching
		}
		if ind <= maxIndent && mapKey(ln) == key {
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
