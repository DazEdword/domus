package ui

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNoInput reports that a prompt had no interactive input at all
// (EOF, or a renderer built without an input stream). It is distinct
// from a declined answer: the caller must not act on a guess. The
// sequencer ends its walk on it, softly, after rendering the checklist.
var ErrNoInput = errors.New("no interactive input")

// Choice is one selectable answer of Choose. Key is the matched token
// (shown in the bracket prompt, case-insensitive on read); Default marks
// the answer an empty line (Enter) selects — exactly one should carry it.
// Meaning belongs in the prompt sentence, not the bracket: "[Y/n/s]"
// under "Open the editor for homelab?" is self-evident; "[open editor]"
// hides what to type.
type Choice struct {
	Key     string
	Default bool
}

// bracketPrompt renders "[Y/n/s]": keys only, the default capitalized —
// the same convention every yes/no prompt in this CLI already uses.
func bracketPrompt(choices []Choice) string {
	out := make([]string, 0, len(choices))
	for _, c := range choices {
		k := c.Key
		if c.Default {
			r, n := utf8.DecodeRuneInString(k)
			if n > 0 {
				k = string(unicode.ToUpper(r)) + k[n:]
			}
		}
		out = append(out, k)
	}
	return "[" + strings.Join(out, "/") + "]"
}

// pickChoice matches one input line: empty selects the Default choice,
// anything else matches Key case-insensitively. ok=false means no match.
func pickChoice(line string, choices []Choice) (Choice, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		for _, c := range choices {
			if c.Default {
				return c, true
			}
		}
		return Choice{}, false
	}
	lower := strings.ToLower(trimmed)
	for _, c := range choices {
		if lower == strings.ToLower(c.Key) {
			return c, true
		}
	}
	return Choice{}, false
}

// chooseLoop asks until an answer is valid, input dies (ErrNoInput), or
// the interrupt context cancels (ErrInterrupted). Re-asking on garbage
// is honest: no unrecognised keystroke silently picks something.
func chooseLine(lineReader func() (string, bool, error), echo func(string), choices []Choice) (Choice, error) {
	for {
		line, ok, err := lineReader()
		if err != nil {
			return Choice{}, err
		}
		if !ok {
			return Choice{}, ErrNoInput
		}
		if c, matched := pickChoice(line, choices); matched {
			return c, nil
		}
		echo("Unrecognised answer — choose " + bracketPrompt(choices) + ": ")
	}
}

// choose is shared by the styled and plain implementations: render
// prompts the line, awaitLine the read.
func (r *styled) Choose(prompt string, choices ...Choice) (Choice, error) {
	write(r.out, r.styles.Warn.Render(prompt)+" "+r.styles.Dim.Render(bracketPrompt(choices))+" ")
	return chooseLine(func() (string, bool, error) { return awaitLine(r.br, r.ctx) },
		func(s string) { write(r.out, r.styles.Dim.Render(s)) }, choices)
}

func (r *plain) Choose(prompt string, choices ...Choice) (Choice, error) {
	writeLine(r.out, fmt.Sprintf("%s %s ", prompt, bracketPrompt(choices)))
	return chooseLine(func() (string, bool, error) { return awaitLine(r.br, r.ctx) },
		func(s string) { writeLine(r.out, s) }, choices)
}
