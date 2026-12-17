package probe

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// report prints each line as it comes. Until a step's line is there, live shows its name, how long it has taken and
// what it says about itself, so a slow step can be told from a stuck one.
type report struct {
	w, live io.Writer // live is nil when nobody is watching

	mu         sync.Mutex
	step, said string
	began      time.Time
}

// width is what the live line may take. A longer one than the console is wide couldn't be wiped.
const width = 78

// tick redraws the live line every second until stop is closed.
func (r *report) tick(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
			r.mu.Lock()
			r.draw()
			r.mu.Unlock()
		}
	}
}

func (r *report) draw() {
	if r.live == nil || r.step == "" {
		return
	}
	line := []rune(fmt.Sprintf("  ...   %s, %d s  %s", r.step, int(time.Since(r.began).Seconds()), r.said))
	_, _ = fmt.Fprintf(r.live, "\r%-*s", width, string(line[:min(len(line), width)]))
}

// doing names the step that begins now.
func (r *report) doing(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.step, r.said, r.began = step, "", time.Now()
	r.draw()
}

// progress is what the step says about itself.
func (r *report) progress(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.said = s
}

func (r *report) print(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live != nil && r.step != "" {
		_, _ = fmt.Fprintf(r.live, "\r%-*s\r", width, "")
	}
	r.step = ""
	_, _ = fmt.Fprintln(r.w, s)
}

func (r *report) head(s string) { r.print("\n" + s) }

func (r *report) line(what string, err error, format string, args ...any) bool {
	state, text := "ok  ", fmt.Sprintf(format, args...)
	if err != nil {
		state = "FAIL"
		text = strings.TrimSpace(text + " " + strings.Join(strings.Fields(err.Error()), " "))
	}
	r.print(fmt.Sprintf("  %s  %-34s %s", state, what, text))
	return err == nil
}
