package window

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/proc"
)

// clocked times how long each frame under it takes to lay out and paint, and how far apart the frames come.
type clocked struct {
	gunim.Node
	mu          sync.Mutex
	began, last time.Time
	work, apart []time.Duration
	first       chan time.Time
}

func (c *clocked) Children() []gunim.Node { return []gunim.Node{c.Node} }

func (c *clocked) Layout(in gunim.Constraints, _ gunim.Frame, k gunim.Children) geom.Size {
	c.began = time.Now()
	k.At(0).Layout(gunim.Tight(in.Max))
	k.At(0).Place(geom.Point{})
	return in.Max
}

func (c *clocked) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, k gunim.Children) {
	k.At(0).Paint(p)
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.work = append(c.work, now.Sub(c.began))
	if !c.last.IsZero() {
		c.apart = append(c.apart, now.Sub(c.last))
	}
	c.last = now
	select {
	case c.first <- now:
	default:
	}
}

// take returns the times since the last take.
func (c *clocked) take() (work, apart []time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	work, apart = c.work, c.apart
	c.work, c.apart, c.last = nil, nil, time.Time{}
	return work, apart
}

func spread(ds []time.Duration) string {
	if len(ds) == 0 {
		return "no frames"
	}
	slices.Sort(ds)
	var sum time.Duration
	for _, d := range ds {
		sum += d
	}
	at := func(q float64) float64 { return float64(ds[int(q*float64(len(ds)-1))].Microseconds()) / 1000 }
	return fmt.Sprintf("average %.2f ms, 99%% under %.2f ms, worst %.2f ms, %d frames",
		float64(sum.Microseconds())/1000/float64(len(ds)), at(0.99), at(1), len(ds))
}

func megabytes() string {
	s := fmt.Sprintf("%d MB", proc.OwnMemory()>>20)
	if p := proc.OwnPrivate(); p > 0 {
		s += fmt.Sprintf(", %d MB of it shared with no other program", p>>20)
	}
	return s
}

// Run shows a large diff made from the code below root for some seconds and prints what it measured. It must run on the
// program's first goroutine. With shot it also saves a picture there.
func Run(root, shot string, began time.Time) error {
	debug.SetGCPercent(50)
	return gunim.Main(context.Background(), func(a *gunim.App) error {
		ctx := context.Background()
		m, finding, reading, err := Generate(root, 300, 20000, 30000)
		if err != nil {
			return err
		}
		made := time.Now()
		fmt.Printf("making the diff: %d ms: %d finding the files, %d reading them\n", made.Sub(began).Milliseconds(), finding.Milliseconds(), reading.Milliseconds())
		fmt.Printf("memory, before the window: %s\n", megabytes())
		c := &clocked{Node: New(m), first: make(chan time.Time, 1)}
		w, err := a.NewWindow(gunim.WindowOptions{Title: "granska is measuring this window, it closes by itself", Size: geom.Sz(1500, 950), Root: c, Theme: widget.Dark()})
		if err != nil {
			return err
		}
		defer w.Close()
		fmt.Printf("%d files, %d rows, first paint %d ms after the diff was made\n",
			len(m.Files), len(m.Rows), (<-c.first).Sub(made).Milliseconds())
		time.Sleep(1500 * time.Millisecond)
		fmt.Printf("memory, opened: %s\n", megabytes())
		c.take()
		busy, from := proc.CPUTime(), time.Now()
		time.Sleep(3 * time.Second)
		fmt.Printf("idle: %.2f%% of one core\n", 100*(proc.CPUTime()-busy).Seconds()/time.Since(from).Seconds())
		for _, pace := range []struct {
			name string
			step float32
			wait time.Duration
		}{{"slow scroll", -60, 16 * time.Millisecond}, {"fling", -2400, 50 * time.Millisecond}} {
			c.take()
			busy, from = proc.CPUTime(), time.Now()
			for time.Since(from) < 4*time.Second {
				if err := w.Client().Input(ctx, input.Scroll{Pos: geom.Pt(500, 500), Delta: geom.Pt(0, pace.step)}); err != nil {
					return err // the user closed the window
				}
				time.Sleep(pace.wait)
			}
			work, apart := c.take()
			fmt.Printf("%s, layout and paint: %s\n", pace.name, spread(work))
			fmt.Printf("%s, from frame to frame: %s\n", pace.name, spread(apart))
			fmt.Printf("%s: %.0f%% of one core\n", pace.name, 100*(proc.CPUTime()-busy).Seconds()/time.Since(from).Seconds())
		}
		fmt.Printf("memory, after scrolling: %s\n", megabytes())
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		fmt.Printf("memory, Go's share: %d MB, %d MB in use\n", (s.Sys-s.HeapReleased)>>20, s.HeapInuse>>20)
		if shot == "" {
			return nil
		}
		img, err := w.Client().Shot(ctx)
		if err != nil {
			return err
		}
		f, err := os.Create(shot)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return png.Encode(f, img)
	})
}
