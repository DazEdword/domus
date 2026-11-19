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
}
