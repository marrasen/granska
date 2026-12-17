package kit

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Progress is how far some work has come that the user waits for. The zero value is none.
type Progress struct {
	Title string  // what the work is for
	Doing string  // what is being done now
	Count string  // how much of that is done, in words
	Share float32 // and as a share, or below 0 if nobody knows
}

// Stop asks for the work that the user waits for to be given up.
type Stop struct{}

// soon is how long work takes before the user is told of it. What is over sooner would only flash by.
const soon = 200 * time.Millisecond

// waiting shows progress in a dialog over a page.
type waiting struct {
	now    Progress
	box    *widget.ProgressDialog
	forget func() // stops the wait for the dialog to be shown
	quit   bool   // the user has given the work up
}

// Wait shows how far the work has come that the user waits for, in a dialog over on, which is the page as it is in the window.
// With no progress the dialog goes away.
func (g *Page) Wait(on gunim.Node, p Progress, u *gunim.UI) {
	w := &g.wait
	was := w.now
	if w.now = p; u == nil {
		return
	}
	if p == (Progress{}) {
		if w.quit = false; w.forget != nil {
			w.forget()
			w.forget = nil
		}
		if w.box != nil {
			w.box.Close(u)
			w.box = nil
		}
		return
	}
	switch {
	case w.box != nil:
		w.show(u)
	case !w.quit && (w.forget == nil || was == (Progress{})):
		w.forget = u.After(soon, func(u *gunim.UI) {
			if !u.Holds(on) || u.Presence(on) == gunim.Exiting {
				return // another page has taken its place
			}
			w.box = widget.NewProgressDialog(w.now.Title)
			w.box.OnDismiss = func(*gunim.UI) gunim.Intent {
				w.box, w.quit = nil, true
				return Stop{}
			}
			w.show(nil)
			u.Insert(on, w.box)
		})
	}
}

func (w *waiting) show(u *gunim.UI) {
	w.box.Title = w.now.Title
	w.box.SetStatus(w.now.Doing, u)
	w.box.SetCount(w.now.Count, u)
	w.box.SetValue(w.now.Share, u)
}

// Doing says that something is being done: some words, and a bar that moves. It takes no room while nothing is.
type Doing struct {
	*widget.Fold
	words *widget.Label
}

// NewDoing makes one for a line of other things or, with below, one to stand in an empty pane.
func NewDoing(below bool) *Doing {
	d := &Doing{words: widget.NewLabel("")}
	d.words.Color, d.words.MaxLines = widget.Placeholder, 1
	bar := widget.NewProgressBar()
	bar.Indeterminate = true
	if below {
		all := widget.Column(d.words, widget.NewSized(bar, 140, 0))
		all.Gap, all.Cross = theme.Fixed[float32](10), widget.CrossCenter
		d.Fold = widget.NewFold(all, false)
		return d
	}
	all := widget.Row(widget.NewSized(bar, 56, 0), d.words)
	all.Gap = theme.Fixed[float32](10)
	d.Fold = widget.NewFold(all, false)
	d.Axis = widget.Horizontal
	return d
}

// Set says what is being done, or with no words that nothing is.
func (d *Doing) Set(words string, u *gunim.UI) {
	if words != "" {
		d.words.Text = words
	}
	d.SetOpen(words != "", u)
	if u != nil {
		u.Invalidate()
	}
}
