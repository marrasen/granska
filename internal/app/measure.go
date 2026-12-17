package app

import (
	"context"
	"fmt"
	"runtime"
	"time"

	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
)

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// measured writes down the memory in use.
func (a *app) measured(what string) {
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	_, _ = fmt.Fprintf(a.o.Measure, "memory, %s: %d MB", what, proc.OwnMemory()>>20)
	if p := proc.OwnPrivate(); p > 0 {
		_, _ = fmt.Fprintf(a.o.Measure, ", %d MB of it shared with no other program", p>>20)
	}
	_, _ = fmt.Fprintf(a.o.Measure, ", %d MB of it Go's\n", (s.Sys-s.HeapReleased)>>20)
}

// measure scrolls through the change, and writes down what that and standing still take.
func (a *app) measure(ctx context.Context, c flow.Change) error {
	lines := 0
	for _, f := range c.Files {
		lines += f.Added + f.Deleted
	}
	_, _ = fmt.Fprintf(a.o.Measure, "%d files, %d changed lines\n", len(c.Files), lines)
	if err := pause(ctx, 2*time.Second); err != nil {
		return err
	}
	a.measured("the change open")
	for _, pace := range []struct {
		name string
		step float32
		wait time.Duration
	}{{"standing still", 0, time.Second}, {"slow scroll", -60, 16 * time.Millisecond}, {"fling", -2400, 50 * time.Millisecond}} {
		busy, frames, from := proc.CPUTime(), a.window.Stats().Frames, time.Now()
		for time.Since(from) < 4*time.Second {
			if pace.step != 0 {
				// It turns every half second, as a view that has reached the end draws no frames.
				step := pace.step
				if int(time.Since(from)/(500*time.Millisecond))%2 == 1 {
					step = -step
				}
				if err := a.client.Input(ctx, input.Scroll{Pos: geom.Pt(800, 500), Delta: geom.Pt(0, step)}); err != nil {
					return err
				}
			}
			if err := pause(ctx, pace.wait); err != nil {
				return err
			}
		}
		took := time.Since(from).Seconds()
		_, _ = fmt.Fprintf(a.o.Measure, "%s: %.1f%% of one core, %.0f frames a second\n", pace.name,
			100*(proc.CPUTime()-busy).Seconds()/took, float64(a.window.Stats().Frames-frames)/took)
	}
	a.measured("after scrolling")
	return nil
}
