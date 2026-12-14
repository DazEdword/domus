package editor

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommandPrecedence(t *testing.T) {
	cases := []struct {
		name   string
		visual string
		edit   string
		want   []string
	}{
		{"VISUAL wins over EDITOR", "code -w", "nano", []string{"code", "-w"}},
		{"EDITOR when VISUAL is unset", "", "nano", []string{"nano"}},
		{"blank VISUAL falls through", "   ", "nano", []string{"nano"}},
		{"vi when neither is set", "", "", []string{"vi"}},
		{"multi-word EDITOR is split", "", "emacs -nw", []string{"emacs", "-nw"}},
		{"user-chosen wait flag passes through verbatim", "", "code --wait", []string{"code", "--wait"}},
		{"arguments are never rewritten", "", "/usr/bin/code -n", []string{"/usr/bin/code", "-n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VISUAL", tc.visual)
			t.Setenv("EDITOR", tc.edit)
			assert.Equal(t, tc.want, Command())
		})
	}
}

func TestValueJoinsForSubprocesses(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code -w")
	assert.Equal(t, "code -w", Value())

	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	assert.Equal(t, "vi", Value())

	// A GUI editor configured with its wait flag (see package docs) reaches
	// the subprocess intact — domus neither adds nor strips arguments.
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code --wait")
	assert.Equal(t, "code --wait", Value())
}
