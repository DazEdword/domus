package ui

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
)

var spinDim = lipgloss.NewStyle().Faint(true)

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
