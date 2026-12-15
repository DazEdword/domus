package ui

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/lipgloss"
)

var spinDim = lipgloss.NewStyle().Faint(true)

// Spin runs fn while animating a clockwise MiniDot spinner on one
// self-overwriting line, then clears the line, so nothing interleaves
// with following output. (MiniDot on purpose: charm's stock Dot spins
// counter-clockwise, which reads as running backwards.) fn's step func
// relabels the live line on the next tick; an empty label is silence,
// not a blank line. fn must not write to w — the spinner owns that line.
// Plain streams must not call Spin: plain output promises no animation.
func Spin(w io.Writer, text string, fn func(step func(string))) {
	if w == nil || text == "" {
		fn(func(string) {})
		return
	}

	var label atomic.Pointer[string]
	label.Store(&text)
	step := func(next string) {
		if next != "" {
			label.Store(&next)
		}
	}

	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
		render := func() {
			_, _ = fmt.Fprintf(w, "\r\033[2K%s %s", sp.View(), spinDim.Render(*label.Load()))
		}
		render() // first frame now, not one tick from now
		tick := time.NewTicker(sp.Spinner.FPS)
		defer tick.Stop()
		for {
			select {
			case <-done:
				_, _ = fmt.Fprint(w, "\r\033[2K")
				return
			case <-tick.C:
				sp, _ = sp.Update(sp.Tick())
				render()
			}
		}
	}()

	fn(step)
	close(done) // exactly once: fn cannot stop the spinner itself
	<-stopped
}
