package shell

import (
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Loading is what a window shows while its merge request opens, or why it didn't.
type Loading struct {
	Progress kit.Progress
	Failed   string
}

// What the loading screen asks of the application.
type (
	// Retry asks to open the merge request again.
	Retry struct{}
	// CloseWindow asks for the window to close.
	CloseWindow struct{}
)

// Opening shows how far the opening has come, in the middle of the window.
type Opening struct {
	kit.Page
	title, doing, failed *widget.Label
	bar                  *widget.ProgressBar
	buttons              *widget.Fold
}

// NewOpening makes the screen.
func NewOpening(Loading) *Opening {
	o := &Opening{title: widget.NewLabel(""), doing: widget.NewLabel(""), failed: widget.NewLabel(""), bar: widget.NewProgressBar()}
	o.title.Face = widget.MediumFont
	o.doing.Color = widget.Placeholder
	o.failed.Color, o.failed.Selectable = widget.FieldError, true
	retry, closing := widget.NewButton("Retry"), widget.NewButton("Close window")
	retry.Kind, retry.OnClick = widget.ButtonPrimary, widget.Sends(Retry{})
	closing.OnClick = widget.Sends(CloseWindow{})
	o.buttons = widget.NewFold(widget.Row(retry, closing), false)
	all := widget.Column(o.title, o.doing, o.bar, o.failed, o.buttons)
	all.Gap, all.Cross = theme.Fixed[float32](12), widget.CrossStretch
	middle := widget.NewBox(widget.NewSized(all, 520, 0))
	middle.Align = widget.AlignAt(0.5, 0.4)
	middle.Padding = theme.Fixed(geom.Uniform(24))
	o.Page = kit.NewPage(middle)
	return o
}

// Set shows how things stand now.
func (o *Opening) Set(l Loading, u *gunim.UI) {
	if l.Progress.Title != "" {
		o.title.Text = l.Progress.Title
		u.SetTitle(l.Progress.Title)
	}
	o.doing.Text = l.Progress.Doing
	if l.Progress.Count != "" {
		o.doing.Text += "  " + l.Progress.Count
	}
	o.bar.Indeterminate = l.Progress.Share < 0
	o.bar.SetValue(max(l.Progress.Share, 0), u)
	o.failed.Text = l.Failed
	o.buttons.SetOpen(l.Failed != "", u)
	u.Invalidate()
}

// RegisterOpening has the window know the loading screen, as "opening".
func RegisterOpening(w *gunim.Window) {
	gunim.RegisterView(w, "opening", NewOpening, func(o *Opening, l Loading, u *gunim.UI) { o.Set(l, u) })
}
