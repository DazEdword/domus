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
	stop := Spin(&out, "Deriving onboarding state…")

	var frames []string
	require.Eventually(t, func() bool {
		frames = observedFrames(out.String())
		return len(frames) >= 3
	}, time.Second, 10*time.Millisecond, "the bubbles model advances on our ticks")

	for i := 1; i < len(frames); i++ {
		want := (frameIndex(frames[i-1]) + 1) % len(spinner.MiniDot.Frames)
		assert.Equal(t, want, frameIndex(frames[i]), "frames must march forward through the cycle, never backwards")
	}

	stop()
	got := out.String()
	assert.Contains(t, got, "Deriving onboarding state")
	assert.True(t, strings.HasSuffix(got, "\r\033[2K"), "stop leaves no residue")

	stop() // safe to call twice
}

func TestSpinWithoutStreamOrText(t *testing.T) {
	Spin(nil, "text")()
	var out syncBuf
	Spin(&out, "")()
	assert.Empty(t, out.String())
}
