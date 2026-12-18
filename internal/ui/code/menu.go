package code

import (
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// prepare sets the menu's items for the place right-clicked.
func (p *Pane) prepare(at geom.Point, u *gunim.UI) bool {
	if p.file == nil {
		return false
	}
	in, ok := u.Convert(at, p.menu, p.view)
	if !ok {
		return false
	}
	i, gutter, ok := p.view.Menu(in, u)
	if !ok {
		return false
	}
	var m kit.Menu
	if gutter {
		m.Commit(p.blamed(i))
	} else {
		_, _, named := p.spot(p.view.Here())
		m.Named(named, func(u *gunim.UI) gunim.Intent { return p.view.OnName(p.view.Here(), u) }, p.keys)
	}
	m.Lines(p.view.SelectedText, true, p.keys)
	blame := widget.MenuItem{Label: "Show blame", Icon: icon.User, Hint: "B", Break: true}
	if p.view.Margin() {
		blame.Label = "Hide blame"
	}
	m.Key(blame, input.KeyB, 0, p.keys)
	m.Key(widget.MenuItem{Label: "Show the file's history", Icon: icon.History, Hint: "H"}, input.KeyH, 0, p.keys)
	m.Key(widget.MenuItem{Label: "Show in the diff", Icon: icon.FileDiff, Hint: "O"}, input.KeyO, 0, p.keys)
	p.menu.SetItems(m.Items)
	p.acts = m.Acts
	return true
}

// blamed is the commit that last changed the line of a row, if blame shows.
func (p *Pane) blamed(i int) model.Commit {
	rows := p.view.RowsShown()
	if i < 0 || i >= len(rows) {
		return model.Commit{}
	}
	line := int(rows[i].New)
	if line < 0 {
		line = int(rows[i].Old)
	}
	if line < 0 || line >= len(p.blame.Of) || p.blame.Of[line] < 0 || p.blame.Of[line] >= len(p.blame.Commits) {
		return model.Commit{}
	}
	return p.blame.Commits[p.blame.Of[line]]
}
