package ui

import (
	"fmt"
	"io"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/lipgloss"
)

var spinDim = lipgloss.NewStyle().Faint(true)

// Spin animates a clockwise spinner on one self-overwriting line while a
// blocking step runs — the checklist derivation dialing remote daemons,
// typically. MiniDot on purpose: charm's stock Dot spins counter-clockwise
// (its gap travels down the left side, which reads as running backwards).
// stop clears the line and waits for the animation goroutine, so nothing
// interleaves with following output; safe to call twice. Plain streams
// must not call Spin — plain output promises no animation.
func Spin(w io.Writer, text string) (stop func()) {
	if w == nil || text == "" {
		return func() {}
	}
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	done := make(chan struct{})
	stopped := make(chan struct{})
	var once sync.Once

	go func() {
		defer close(stopped)
		render := func() {
			_, _ = fmt.Fprintf(w, "\r\033[2K%s %s", sp.View(), spinDim.Render(text))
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

	return func() {
		once.Do(func() { close(done) })
		<-stopped
	}
}
