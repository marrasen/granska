package codeview

import (
	"fmt"
	"strconv"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Finder is a bar to find words in a view with. It is shut until Ctrl+F opens it.
type Finder struct {
	*widget.Fold
	field *widget.TextField
	found *widget.Label
	view  *View
}

// NewFinder makes a finder for a view.
func NewFinder(v *View) *Finder {
	f := &Finder{field: widget.NewTextField(), found: widget.NewLabel(""), view: v}
	f.field.Placeholder, f.field.Icon = "Find in the lines shown", icon.Search
	f.field.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		v.Find(text, u)
		f.Show(u)
		return nil
	}
	f.found.Color = widget.Placeholder
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI)) gunim.Node {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus = true
		b.OnClick = func(u *gunim.UI) gunim.Intent { do(u); return nil }
		return b
	}
	row := widget.Row(f.field, f.found,
		button(icon.ChevronUp, "The one before (Shift+Enter)", func(u *gunim.UI) { f.Next(false, u) }),
		button(icon.ChevronDown, "The next (Enter)", func(u *gunim.UI) { f.Next(true, u) }),
		button(icon.X, "Close (Esc)", f.shut))
	row.Grow(f.field, 1)
	row.Gap = theme.Fixed[float32](6)
	box := widget.NewBox(row)
	box.Padding = theme.Fixed(geom.Insets{Left: 8, Right: 8, Top: 6, Bottom: 6})
	box.Fill = widget.PanelFill
	f.Fold = widget.NewFold(box, false)
	return f
}

func (f *Finder) shut(u *gunim.UI) {
	f.field.SetText("", u)
	f.view.Find("", u)
	f.Show(u)
	u.Focus(f.view)
	f.SetOpen(false, u)
}

// Show says anew how many places are found.
func (f *Finder) Show(u *gunim.UI) {
	f.found.Text = ""
	if f.field.Text() != "" {
		f.found.Text = "Nothing found"
		if at, of := f.view.Found(); of > 0 {
			f.found.Text = strconv.Itoa(of) + " found"
			if at > 0 {
				f.found.Text = fmt.Sprintf("%d of %d", at, of)
			}
		}
	}
	u.Invalidate()
}

// Next goes to the next place found, or the one before.
func (f *Finder) Next(forward bool, u *gunim.UI) {
	f.view.FindNext(forward, u)
	f.Show(u)
}

// Key takes the keys that find: Ctrl+F anywhere, F3 and Shift+F3, and Enter and Escape in the field. A pane offers it every
// key before its own. typing says that the key is the field's, so the screen must leave it alone.
func (f *Finder) Key(e input.KeyPress, u *gunim.UI) (taken, typing bool) {
	shift := e.Mods.Has(input.ModShift)
	if e.Key == input.KeyF && e.Mods.Has(input.ModControl) && !e.Mods.Has(input.ModAlt) {
		f.SetOpen(true, u)
		u.Focus(f.field)
		f.field.Select(0, len(f.field.Text()))
		return true, false
	}
	in := u.HasFocus(f.field)
	switch {
	case e.Key == input.KeyF3 && f.Open(), in && e.Key == input.KeyEnter:
		f.Next(!shift, u)
		return true, in
	case in && e.Key == input.KeyEscape:
		f.shut(u)
		return true, true
	}
	return false, in
}
