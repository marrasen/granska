package kit

import (
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// Menu is a menu being put together: its items, and what each does.
type Menu struct {
	Items []widget.MenuItem
	Acts  []func(u *gunim.UI) gunim.Intent
}

// Add adds an item.
func (m *Menu) Add(it widget.MenuItem, do func(u *gunim.UI) gunim.Intent) {
	m.Items, m.Acts = append(m.Items, it), append(m.Acts, do)
}

// Key adds an item that does what a key does.
func (m *Menu) Key(it widget.MenuItem, k input.Key, mods input.Mods, keys func(input.KeyPress, *gunim.UI) bool) {
	m.Add(it, func(u *gunim.UI) gunim.Intent {
		keys(input.KeyPress{Key: k, Mods: mods}, u)
		return nil
	})
}

// Named adds what a menu offers on a name in the code: to go to its declaration, peek at it and find its uses.
func (m *Menu) Named(on bool, follow func(u *gunim.UI) gunim.Intent, keys func(input.KeyPress, *gunim.UI) bool) {
	if !on {
		return
	}
	m.Add(widget.MenuItem{Label: "Go to declaration", Icon: icon.ArrowRight, Hint: "Ctrl+click"}, follow)
	m.Key(widget.MenuItem{Label: "Peek declaration", Icon: icon.Eye, Hint: "P"}, input.KeyP, 0, keys)
	m.Key(widget.MenuItem{Label: "Find usages", Icon: icon.ListTree, Hint: "U"}, input.KeyU, 0, keys)
	m.Key(widget.MenuItem{Label: "Find callers", Icon: icon.ListTree, Hint: "Shift+U"}, input.KeyU, input.ModShift, keys)
	m.Key(widget.MenuItem{Label: "Find implementations", Icon: icon.ListTree, Hint: "I"}, input.KeyI, 0, keys)
}

// Lines adds what a menu offers on the lines selected: to copy them or a reference to them, comment on them in GitLab if
// it can, and ask about them.
func (m *Menu) Lines(text func() string, comments bool, keys func(input.KeyPress, *gunim.UI) bool) {
	brk := len(m.Items) > 0
	m.Add(widget.MenuItem{Label: "Copy", Icon: icon.Copy, Hint: "Ctrl+C", Break: brk}, func(u *gunim.UI) gunim.Intent {
		if t := text(); t != "" {
			u.SetClipboard(t)
		}
		return nil
	})
	m.Key(widget.MenuItem{Label: "Copy reference", Icon: icon.Link, Hint: "Y"}, input.KeyY, 0, keys)
	if comments {
		m.Key(widget.MenuItem{Label: "Comment in GitLab", Icon: icon.MessageSquarePlus, Hint: "C"}, input.KeyC, 0, keys)
	}
	m.Key(widget.MenuItem{Label: "Ask Claude", Icon: icon.MessageSquare, Hint: "A"}, input.KeyA, 0, keys)
}

// Commit adds an item that shows what a commit changed.
func (m *Menu) Commit(c model.Commit) {
	if c.SHA == "" {
		return
	}
	short := c.SHA[:min(8, len(c.SHA))]
	m.Add(widget.MenuItem{Label: "Show what " + short + " changed", Icon: icon.GitCompare}, func(*gunim.UI) gunim.Intent {
		return Compare{From: c.SHA + "^", To: c.SHA, Title: short + "  " + c.Title}
	})
}
