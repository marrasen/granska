package codeview

import (
	"fmt"
	"strconv"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// Finder is a field to find words in a view with, and a label that says how many there are.
type Finder struct {
	Field *widget.TextField
	Found *widget.Label
	view  *View
}

// NewFinder makes a finder for a view.
func NewFinder(v *View) *Finder {
	f := &Finder{Field: widget.NewTextField(), Found: widget.NewLabel(""), view: v}
	f.Field.Placeholder, f.Field.Icon, f.Field.KeyHint, f.Field.Clearable = "Find in the lines shown", icon.Search, "Ctrl F", true
	f.Field.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		v.Find(text, u)
		f.Show(u)
		return nil
	}
	f.Found.Color = widget.Placeholder
	return f
}

// Show says anew how many places are found.
func (f *Finder) Show(u *gunim.UI) {
	f.Found.Text = ""
	if f.Field.Text() != "" {
		f.Found.Text = "Nothing found"
		if at, of := f.view.Found(); of > 0 {
			f.Found.Text = strconv.Itoa(of) + " found"
			if at > 0 {
				f.Found.Text = fmt.Sprintf("%d of %d", at, of)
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

// Key takes the keys that find: Ctrl+F anywhere, F3 and Shift+F3, and Enter and Escape in the field. A screen offers it every
// key before its own. typing says that the key is the field's, so the screen must leave it alone.
func (f *Finder) Key(e input.KeyPress, u *gunim.UI) (taken, typing bool) {
	shift := e.Mods.Has(input.ModShift)
	if e.Key == input.KeyF && e.Mods.Has(input.ModControl) && !e.Mods.Has(input.ModAlt) {
		u.Focus(f.Field)
		return true, false
	}
	in := u.HasFocus(f.Field)
	switch {
	case e.Key == input.KeyF3, in && e.Key == input.KeyEnter:
		f.Next(!shift, u)
		return true, in
	case in && e.Key == input.KeyEscape:
		f.Field.SetText("", u)
		f.view.Find("", u)
		f.Show(u)
		u.Focus(f.view)
		return true, true
	}
	return false, in
}
