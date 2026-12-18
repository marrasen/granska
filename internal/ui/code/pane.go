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
	// Peeked answers [kit.Peek] about a spot in the pane In: the text of the file of the spot To, up to the line Last.
	Peeked struct {
		In       string
		From, To model.Spot
		Text     string
		Last     int
		Colours  *codeview.Colours
	}
	// Blame asks who last changed each line of the file in the pane In. It is answered with [Blamed].
	Blame struct {
		In string
		At model.Spot
	}
	// Blamed answers [Blame].
	Blamed struct {
		In     string
		Blame  model.Blame
		Failed string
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
	// Preview shows the file as it reads, if it is Markdown.
	Preview func(u *gunim.UI)

	id    string
	want  model.Spot // where to be once the file is here
	asked bool
	file  *browse.File
	view  *codeview.View
	find  *codeview.Finder
	words *widget.Label // why there is no file to show
	doing *kit.Doing    // while it is on its way
	blame model.Blame   // what shows beside the lines, if anything
	menu  *widget.ContextMenu
	acts  []func(u *gunim.UI) gunim.Intent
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
	p.menu = widget.NewContextMenu(widget.NewScrollBars(p.view), nil)
	p.menu.Prepare = p.prepare
	p.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(p.acts) {
			return p.acts[i](u)
		}
		return nil
	}
	body := widget.NewOverlay(p.menu)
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
			p.doing.Set("Loading file", u)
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
		p.view.Select(codeview.Pos{Row: p.row(at.Line), Col: at.Col}, at.Len, u)
	}
}

// Where is the spot the reader is at.
func (p *Pane) Where() model.Spot {
	if p.file == nil {
		return p.want
	}
	at, m := p.view.Reading(), p.file.At
	m.Line, m.Col, m.Len = 0, at.Col, 0
	if all := p.view.RowsShown(); at.Row < len(all) {
		m.Line = int(max(0, all[at.Row].Old, all[at.Row].New))
	}
	return m
}

// Peek shows a declaration under the line that its name was asked for on.
func (p *Pane) Peek(from model.Spot, k codeview.Peek, u *gunim.UI) {
	if row := p.row(from.Line); row >= 0 {
		p.view.ShowPeek(codeview.Pos{Row: row, Col: from.Col}, k, u)
	}
}

// Show is what a view is to show of it. A click on one of its lines goes there.
func (k Peeked) Show(open func(model.Spot, *gunim.UI)) codeview.Peek {
	src := codeview.NewSource(k.Text)
	src.Paint(k.Colours)
	return codeview.Peek{Name: Name(k.To), Source: src, First: k.To.Line, Last: k.Last, Open: func(line int, u *gunim.UI) {
		at := k.To
		if line != at.Line {
			at.Line, at.Col, at.Len = line, 0, 0
		}
		open(at, u)
	}}
}

// row is the row of a line of the file, or -1.
func (p *Pane) row(line int) int {
	for i, r := range p.view.RowsShown() {
		if r.Op <= codeview.Del && int(max(r.Old, r.New)) == line {
			return i
		}
	}
	return -1
}

// About shows what a name is, if the pointer is still on it.
func (p *Pane) About(a About, u *gunim.UI) {
	p.view.ShowCard(codeview.Pos{Row: p.row(a.At.Line), Col: a.At.Col}, a.Code, a.Doc, a.Colours, u)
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
		p.Tell(kit.Told{Title: "Place the cursor on a name first", Kind: widget.ToastInfo}, u)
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
	case input.KeyU, input.KeyI:
		if in := p.named(p.view.Here(), u, kit.OnName(e)); in != nil {
			u.Send(p, in)
		}
	case input.KeyP:
		if !p.view.Unpeek(p.view.Here(), u) {
			if in := p.named(p.view.Here(), u, func(m model.Spot, name string) gunim.Intent { return kit.Peek{In: p.id, At: m, Name: name} }); in != nil {
				u.Send(p, in)
			}
		}
	case input.KeyJ, input.KeyK:
		p.Step(e.Key == input.KeyJ, u)
	case input.KeyB:
		if p.view.Margin() {
			p.view.SetMargin(nil, u)
			p.blame = model.Blame{}
		} else {
			u.Send(p, Blame{p.id, p.file.At})
		}
	case input.KeyH:
		u.Send(p, kit.History{At: p.file.At})
	case input.KeyM:
		p.Preview(u)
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
	p.Tell(kit.Told{Title: "Reference copied", Body: kit.Lines(first, last) + " of " + path.Base(filepath.ToSlash(at.Path)), Kind: widget.ToastSuccess}, u)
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

// SetBlame shows who last changed each line, beside it.
func (p *Pane) SetBlame(b Blamed, u *gunim.UI) {
	if b.Failed != "" {
		p.Tell(kit.Told{Title: "Couldn't load blame", Body: b.Failed, Kind: widget.ToastWarning}, u)
		return
	}
	words := make([]string, len(b.Blame.Of))
	for i, c := range b.Blame.Of {
		if c >= 0 && (i == 0 || c != b.Blame.Of[i-1]) {
			by := b.Blame.Commits[c]
			words[i] = by.At.Format(time.DateOnly) + "  " + by.Author + "  " + by.Title
		}
	}
	p.blame = b.Blame
	p.view.SetMargin(words, u)
}
