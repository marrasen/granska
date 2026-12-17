// Package code has the panes that show any file of the project or its libraries, and where a name is used.
package code

import (
	"fmt"
	"path"
	"path/filepath"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/reference"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

type (
	// Load asks for the text of the file at a spot, for the pane In. It is answered with [Loaded].
	Load struct {
		In string
		At model.Spot
	}
	// Loaded is a file for the pane In, or why there is none.
	Loaded struct {
		In string
		browse.File
		Colours *codeview.Colours
		Failed  string
	}
	// About answers [kit.Rest] about a spot in the pane In.
	About struct {
		In        string
		At        model.Spot
		Code, Doc string
		Colours   *codeview.Colours
	}
)

// Name is a file's name for a reader.
func Name(s model.Spot) string { return browse.Name(s) }

// Pane shows one file. Its keys are in [kit.Key]'s list.
type Pane struct {
	*kit.Pane
	// Tell shows a notice, Step goes to the next usage listed or the one before, and Other shows a spot in the change.
	Tell  func(kit.Told, *gunim.UI)
	Step  func(forward bool, u *gunim.UI)
	Other func(at model.Spot, u *gunim.UI)
	// Comment has the user write about some lines, from the place at on.
	Comment func(at model.Spot, last int, u *gunim.UI)
	// Question hears that the user wants to ask about some lines.
	Question func(about *model.Quote, u *gunim.UI)

	id    string
	want  model.Spot // where to be once the file is here
	asked bool
	file  *browse.File
	view  *codeview.View
	find  *codeview.Finder
	words *widget.Label // why there is no file to show
	doing *kit.Doing    // while it is on its way
}

// slow is how long a file takes before the pane says that it is on its way.
const slow = 300 * time.Millisecond

// NewPane makes a pane of a name for the file at a spot. It is empty until [Pane.Ask] has been answered.
func NewPane(id string, at model.Spot) *Pane {
	p := &Pane{id: id, want: at, view: codeview.New(), words: label("", true), doing: kit.NewDoing(true)}
	p.words.MaxLines = 4
	p.find = codeview.NewFinder(p.view)
	p.view.OnName = func(at codeview.Pos, u *gunim.UI) gunim.Intent {
		return p.named(at, u, func(m model.Spot, name string) gunim.Intent { return kit.Follow{At: m, Name: name} })
	}
	p.view.OnRest = func(at codeview.Pos, _ *gunim.UI) gunim.Intent {
		m, _, ok := p.spot(at)
		if !ok {
			return nil
		}
		return kit.Rest{In: p.id, At: m}
	}
	body := widget.NewOverlay(widget.NewScrollBars(p.view))
	body.Add(p.words, widget.AtCenter, geom.Point{})
	body.Add(p.doing, widget.AtCenter, geom.Point{})
	p.Pane = kit.NewPane(body, p.find, p.keys)
	return p
}

// Ask asks for the file, the first time only, in the name of a node that is in the window.
func (p *Pane) Ask(from gunim.Node, u *gunim.UI) {
	if p.asked {
		return
	}
	p.asked = true
	u.Send(from, Load{p.id, p.want})
	u.After(slow, func(u *gunim.UI) {
		if p.file == nil && p.words.Text == "" {
			p.doing.Set("Reading the file", u)
		}
	})
}

// Set shows the file.
func (p *Pane) Set(l Loaded, u *gunim.UI) {
	p.doing.Set("", u)
	if p.words.Text = l.Failed; l.Failed != "" {
		u.Invalidate()
		return
	}
	p.file = &l.File
	src := codeview.NewSource(l.Text)
	p.view.Open(codeview.File{Name: Name(l.At), Old: src, New: src, Plain: true}, rows(src.Lines(), l.Changed, l.At.Old),
		codeview.Pos{Row: p.want.Line + 1, Col: p.want.Col}, p.want.Len, u)
	p.view.SetColours(0, l.Colours, l.Colours, u)
	p.find.Show(u)
}

// Go goes to a spot in the file.
func (p *Pane) Go(at model.Spot, u *gunim.UI) {
	if p.want = at; p.file != nil {
		p.view.Select(codeview.Pos{Row: at.Line + 1, Col: at.Col}, at.Len, u)
	}
}

// Where is the spot the reader is at.
func (p *Pane) Where() model.Spot {
	if p.file == nil {
		return p.want
	}
	at, m := p.view.Reading(), p.file.At
	m.Line, m.Col, m.Len = max(0, at.Row-1), at.Col, 0
	return m
}

// About shows what a name is, if the pointer is still on it.
func (p *Pane) About(a About, u *gunim.UI) {
	p.view.ShowCard(codeview.Pos{Row: a.At.Line + 1, Col: a.At.Col}, a.Code, a.Doc, a.Colours, u)
}

// rows are a whole file's: its heading, and each line, marked if the change touched it.
func rows(lines int, changed [][2]int, old bool) []codeview.Row {
	out := make([]codeview.Row, 0, lines+1)
	out = append(out, codeview.Row{Old: -1, New: -1, Op: codeview.Head})
	for i := range int32(lines) {
		r := codeview.Row{Old: -1, New: i, Op: codeview.Same}
		for len(changed) > 0 && int(i) >= changed[0][1] {
			changed = changed[1:]
		}
		if len(changed) > 0 && int(i) >= changed[0][0] {
			if r.Op = codeview.Add; old {
				r = codeview.Row{Old: i, New: -1, Op: codeview.Del}
			}
		}
		out = append(out, r)
	}
	return out
}

// spot is the name at a place in the view, as the application knows it.
func (p *Pane) spot(at codeview.Pos) (m model.Spot, name string, ok bool) {
	if p.file == nil {
		return m, "", false
	}
	name, _, _, line, col := p.view.Name(at)
	m = p.file.At
	m.Line, m.Col, m.Len = line, col, len(name)
	return m, name, name != ""
}

func (p *Pane) named(at codeview.Pos, u *gunim.UI, ask func(model.Spot, string) gunim.Intent) gunim.Intent {
	m, name, ok := p.spot(at)
	if !ok {
		p.Tell(kit.Told{Title: "Click a name first", Kind: widget.ToastInfo}, u)
		return nil
	}
	return ask(m, name)
}

func (p *Pane) keys(e input.KeyPress, u *gunim.UI) bool {
	if taken, typing := p.find.Key(e, u); taken || typing {
		return taken
	}
	if e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModAlt) || u.FocusTakesText() || p.file == nil {
		return false
	}
	switch e.Key {
	case input.KeyU:
		if in := p.named(p.view.Here(), u, func(m model.Spot, name string) gunim.Intent { return kit.Usages{At: m, Name: name} }); in != nil {
			u.Send(p, in)
		}
	case input.KeyJ, input.KeyK:
		p.Step(e.Key == input.KeyJ, u)
	case input.KeyN:
		p.view.NextChange(!e.Mods.Has(input.ModShift), u)
	case input.KeyO:
		p.Other(p.Where(), u)
	case input.KeyY:
		p.copy(u)
	case input.KeyC:
		if _, _, first, last, ok := p.view.Selected(); ok {
			at := p.file.At
			at.Line = first
			p.Comment(at, last, u)
		}
	case input.KeyA:
		if _, _, first, last, ok := p.view.Selected(); ok && p.file != nil {
			src, at := codeview.NewSource(p.file.Text), p.file.At
			at.Line, at.Col, at.Len = first, 0, 0
			p.Question(kit.NewQuote(at, src.Line, src.Lines(), first, last), u)
		}
	default:
		return false
	}
	return true
}

// copy puts a reference to the lines selected on the clipboard.
func (p *Pane) copy(u *gunim.UI) {
	_, _, first, last, ok := p.view.Selected()
	if !ok {
		return
	}
	at := p.file.At
	to := model.Place{Commit: p.file.MR.Head, Path: at.Path, First: first + 1, Last: last + 1, Code: codeview.NewSource(p.file.Text).Text(first, last)}
	if at.Old {
		to.Commit = p.file.MR.Base
	}
	if at.Outside {
		to.Commit, to.Path, to.Library = "", Name(at), true
	}
	u.SetClipboard(reference.Text(p.file.MR, to))
	p.Tell(kit.Told{Title: "Copied a reference", Body: kit.Lines(first, last) + " of " + path.Base(filepath.ToSlash(at.Path)), Kind: widget.ToastSuccess}, u)
}

func count(n int, of string) string {
	if n == 1 {
		return "1 " + of
	}
	return fmt.Sprintf("%d %ss", n, of)
}

func label(words string, quiet bool) *widget.Label {
	l := widget.NewLabel(words)
	if l.MaxLines = 1; quiet {
		l.Color = widget.Placeholder
	}
	return l
}
