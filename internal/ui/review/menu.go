package review

import (
	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// prepare sets the menu's items for the place in the diff right-clicked: a file's heading, a comment, or the lines.
func (s *Diff) prepare(at geom.Point, u *gunim.UI) bool {
	in, ok := u.Convert(at, s.menu, s.view)
	if !ok {
		return false
	}
	i, _, ok := s.view.Menu(in, u)
	if !ok {
		return false
	}
	var m kit.Menu
	keys := func(e input.KeyPress, u *gunim.UI) bool { return s.keys(e, u) }
	r := s.view.RowsShown()[i]
	switch r.Op {
	case codeview.Head:
		file := int(r.File)
		f := s.change.Files[file]
		at := model.Spot{Path: f.New}
		if f.New == "" || f.Status == 'D' {
			at = model.Spot{Path: f.Old, Old: true}
		}
		viewed := widget.MenuItem{Label: "Mark as viewed", Icon: icon.CircleCheck, Hint: "V"}
		if s.files[file].Ticked {
			viewed.Label = "Mark as not viewed"
		}
		m.Add(viewed, func(u *gunim.UI) gunim.Intent { return s.tick(file, !s.files[file].Ticked, u) })
		m.Add(widget.MenuItem{Label: "Show the whole file", Icon: icon.UnfoldVertical, Hint: "X"}, func(u *gunim.UI) gunim.Intent { s.all(file, u); return nil })
		m.Add(widget.MenuItem{Label: "Open the file", Icon: icon.FileText, Hint: "O"}, func(u *gunim.UI) gunim.Intent { s.Open(at, u); return nil })
		m.Add(widget.MenuItem{Label: "Show the file's history", Icon: icon.History, Hint: "H"}, func(*gunim.UI) gunim.Intent { return kit.History{At: at} })
		m.Add(widget.MenuItem{Label: "Copy the file's path", Icon: icon.Copy}, func(u *gunim.UI) gunim.Intent { u.SetClipboard(at.Path); return nil })
	case codeview.Talk:
		m.Add(widget.MenuItem{Label: "Reply or resolve", Icon: icon.MessageSquare, Hint: "R"}, func(u *gunim.UI) gunim.Intent { s.answer(i, u); return nil })
	default:
		if r.Op > codeview.Del {
			return false
		}
		_, _, named := s.spot(s.view.Here())
		m.Named(named, func(u *gunim.UI) gunim.Intent { return s.view.OnName(s.view.Here(), u) }, keys)
		m.Lines(s.view.SelectedText, s.change.MR.Server != "", keys)
		m.Key(widget.MenuItem{Label: "Open the file", Icon: icon.FileText, Hint: "O", Break: true}, input.KeyO, 0, keys)
		m.Key(widget.MenuItem{Label: "Show the file's history", Icon: icon.History, Hint: "H"}, input.KeyH, 0, keys)
	}
	s.menu.SetItems(m.Items)
	s.acts = m.Acts
	return true
}
