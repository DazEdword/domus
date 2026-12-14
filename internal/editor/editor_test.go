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
		{"VS Code gets --wait", "", "code", []string{"code", "--wait"}},
		{"VS Code by absolute path gets --wait", "", "/usr/bin/code", []string{"/usr/bin/code", "--wait"}},
		{"VSCodium gets --wait", "", "codium", []string{"codium", "--wait"}},
		{"Sublime gets --wait", "", "subl", []string{"subl", "--wait"}},
		{"existing short wait flag is respected", "", "code -w", []string{"code", "-w"}},
		{"existing long wait flag is respected", "", "code --wait", []string{"code", "--wait"}},
		{"wait flag among other args is respected", "", "code --goto -w", []string{"code", "--goto", "-w"}},
		{"terminal editors are untouched", "", "nvim -d", []string{"nvim", "-d"}},
		{"VISUAL gets normalized too", "gedit", "nano", []string{"gedit", "--wait"}},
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

	// What sops sees for a plain GUI editor: the wait flag is already there,
	// so `domus secrets edit` blocks until the file is closed.
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code")
	assert.Equal(t, "code --wait", Value())
}
