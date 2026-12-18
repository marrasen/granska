package change

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"

	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/proc"
)

// Pause waits for d, or for ctx to end.
func Pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// measured writes down the memory in use.
func (w *Window) measured(what string) { Measured(w.o.Measure, what) }

// Measured writes down the memory in use to out.
func Measured(out io.Writer, what string) {
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	_, _ = fmt.Fprintf(out, "memory, %s: %d MB", what, proc.OwnMemory()>>20)
	if p := proc.OwnPrivate(); p > 0 {
		_, _ = fmt.Fprintf(out, ", %d MB of it shared with no other program", p>>20)
	}
	_, _ = fmt.Fprintf(out, ", %d MB of it Go's\n", (s.Sys-s.HeapReleased)>>20)
}

// measure scrolls through the change, and writes down what that and standing still take.
func (w *Window) measure(ctx context.Context, c flow.Change) error {
	lines := 0
	for _, f := range c.Files {
		lines += f.Added + f.Deleted
	}
	_, _ = fmt.Fprintf(w.o.Measure, "%d files, %d changed lines\n", len(c.Files), lines)
	if err := Pause(ctx, 2*time.Second); err != nil {
		return err
	}
	w.measured("the change open")
	for _, pace := range []struct {
		name string
		step float32
		wait time.Duration
	}{{"standing still", 0, time.Second}, {"slow scroll", -60, 16 * time.Millisecond}, {"fling", -2400, 50 * time.Millisecond}} {
		busy, frames, from := proc.CPUTime(), w.window.Stats().Frames, time.Now()
		for time.Since(from) < 4*time.Second {
			if pace.step != 0 {
				// It turns every half second, as a view that has reached the end draws no frames.
				step := pace.step
				if int(time.Since(from)/(500*time.Millisecond))%2 == 1 {
					step = -step
				}
				if err := w.client.Input(ctx, input.Scroll{Pos: geom.Pt(800, 500), Delta: geom.Pt(0, step)}); err != nil {
					return err
				}
			}
			if err := Pause(ctx, pace.wait); err != nil {
				return err
			}
		}
		took := time.Since(from).Seconds()
		_, _ = fmt.Fprintf(w.o.Measure, "%s: %.1f%% of one core, %.0f frames a second\n", pace.name,
			100*(proc.CPUTime()-busy).Seconds()/took, float64(w.window.Stats().Frames-frames)/took)
	}
	w.measured("after scrolling")
	return nil
}
