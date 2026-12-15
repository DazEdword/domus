package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/spinner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// syncBuf lets the test read while the animation goroutine writes.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// observedFrames returns the spinner glyphs in the order they were
// written, so a reversal or stutter shows up as a broken cycle.
func observedFrames(s string) []string {
	var seen []string
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		for _, f := range spinner.MiniDot.Frames {
			if f == string(r) {
				seen = append(seen, f)
			}
		}
	}
	return seen
}

func frameIndex(f string) int {
	for i, candidate := range spinner.MiniDot.Frames {
		if candidate == f {
			return i
		}
	}
	return -1
}

func TestSpinAdvancesFramesAndClears(t *testing.T) {
	var out syncBuf
	Spin(&out, "Checking project status…", func(step func(string)) {
		require.Eventually(t, func() bool {
			return len(observedFrames(out.String())) >= 3
		}, time.Second, 10*time.Millisecond, "the bubbles model advances on our ticks")
	})

	frames := observedFrames(out.String())
	for i := 1; i < len(frames); i++ {
		want := (frameIndex(frames[i-1]) + 1) % len(spinner.MiniDot.Frames)
		assert.Equal(t, want, frameIndex(frames[i]), "frames must march forward through the cycle, never backwards")
	}

	got := out.String()
	assert.Contains(t, got, "Checking project status")
	assert.True(t, strings.HasSuffix(got, "\r\033[2K"), "the line is cleared before Spin returns")
}

func TestSpinRunsFnWithoutStreamOrText(t *testing.T) {
	ran := 0
	Spin(nil, "text", func(step func(string)) { ran++ })
	var out syncBuf
	Spin(&out, "", func(step func(string)) { ran++ })
	assert.Equal(t, 2, ran, "without a spinner there is only the work")
	assert.Empty(t, out.String())
}

// A step call relabels the live line on the next tick, so a slow
// derivation can name the phase it is in; an empty label is silence, not
// a blanked line.
func TestSpinStepRelabelsTheLiveLine(t *testing.T) {
	var out syncBuf
	Spin(&out, "Checking project status…", func(step func(string)) {
		step("Checking deployment prod…")
		require.Eventually(t, func() bool {
			return strings.Contains(out.String(), "Checking deployment prod…")
		}, time.Second, 5*time.Millisecond, "the next tick renders the new label")

		step("")
		before := len(observedFrames(out.String()))
		require.Eventually(t, func() bool {
			return len(observedFrames(out.String())) > before
		}, time.Second, 5*time.Millisecond, "frames keep advancing…")
		assert.Contains(t, out.String(), "Checking deployment prod…",
			"…and the empty step left the label standing")
	})
}
