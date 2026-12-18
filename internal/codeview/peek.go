package codeview

import (
	"fmt"
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Peek is a declaration shown between the lines, under the one that its name is on.
type Peek struct {
	Name        string // of its file
	Source      *Source
	First, Last int                         // its lines, from 0
	Open        func(line int, u *gunim.UI) // runs when one of its lines is clicked

	of     string // the name
	row    int    // the row it is under
	before []Row  // the rows without it
}

// peekMost is how many lines of a declaration are shown.
const peekMost = 20

// rows are how many rows it takes: one for where it is, its lines, and one for how many more there are.
func (k *Peek) rows() int { return 2 + min(k.Last-k.First+1, peekMost) }

// ShowPeek puts a declaration under the row of the name at a place, instead of another that is shown.
func (v *View) ShowPeek(at Pos, k Peek, u *gunim.UI) {
	name := v.nameOn(at)
	if at.Row < 0 || at.Row >= len(v.rows) || name.row < 0 {
		return
	}
	rows := v.rows
	if v.peek != nil {
		if rows = v.peek.before; v.peek.row < at.Row {
			at.Row -= v.peek.rows()
		}
	}
	k.of, k.row, k.before = v.Line(name.row)[name.from:name.to], at.Row, rows
	r := rows[at.Row]
	r.Op, r.Pair = Declared, 0
	in := make([]Row, k.rows())
	for i := range in {
		r.N = int32(i)
		in[i] = r
	}
	all := slices.Concat(rows[:at.Row+1], in, rows[at.Row+1:])
	for i, r := range rows { // lines that replaced each other may stand further apart now
		switch to := i + int(r.Pair); {
		case i <= at.Row && to > at.Row:
			all[i].Pair += int16(len(in))
		case i > at.Row && to <= at.Row:
			all[i+len(in)].Pair -= int16(len(in))
		}
	}
	v.forgetPeek()
	v.peek = &k
	v.set(v.files, all, v.split, name.row, u)
	// Bring its end into sight, but not its line out of it.
	top, end := v.rowY(at.Row)-v.headH()-v.line, v.rowY(at.Row+len(in))+2*v.line-v.view.H
	if to := min(top, end); to > v.y.Target() {
		v.scrollTo(to, u)
	}
}

// Unpeek takes the declaration shown away, if it is that of the name at a place.
func (v *View) Unpeek(at Pos, u *gunim.UI) bool {
	name := v.nameOn(at)
	if v.peek == nil || name.row != v.peek.row || v.Line(name.row)[name.from:name.to] != v.peek.of {
		return false
	}
	v.endPeek(u)
	return true
}

func (v *View) endPeek(u *gunim.UI) {
	rows, keep := v.peek.before, v.peek.row
	v.forgetPeek()
	v.set(v.files, rows, v.split, keep, u)
}

func (v *View) forgetPeek() {
	v.peek = nil
	for k := range v.laid {
		if k.file < 0 {
			delete(v.laid, k)
		}
	}
}

// paintPeek draws row n of the declaration at y.
func (v *View) paintPeek(p *paint.Painter, th *theme.Live, face *text.Face, size float32, i int, y, full float32, over bool) {
	n, k := int(v.rows[i].N), v.peek
	if k == nil {
		return
	}
	quiet, bar, lift := widget.CodeGutterInk.Get(th), widget.Accent.Get(th), (v.line-v.glyph)/2
	p.RRect(geom.Rc(v.gutter, y, v.view.W-v.gutter, v.line), 0, paint.Solid(faint(CardFill.Get(th), full)))
	if over {
		p.RRect(geom.Rc(v.gutter, y, v.view.W-v.gutter, v.line), 0, paint.Solid(faint(widget.CodeLineFill.Get(th), full)))
	}
	p.RRect(geom.Rc(v.gutter, y, 3, v.line), 0, paint.Solid(faint(bar, full)))
	x := v.gutter + 2*v.col
	if n == 0 || n == k.rows()-1 {
		words := fmt.Sprintf("%s:%d", k.Name, k.First+1)
		if n > 0 {
			words = "Click to go to the declaration, or press Esc to close"
			if more := k.Last - k.First + 1 - (k.rows() - 2); more > 0 {
				words = fmt.Sprintf("%d more lines. %s", more, words)
			}
		}
		run := widget.Font.Get(th).Fit(words, size, v.view.W-x-v.col)
		run.Paint(p, geom.Pt(x, y+(v.line-run.Height())/2), faint(widget.Placeholder.Get(th), full))
		return
	}
	at := k.First + n - 1
	number := face.Shape(fmt.Sprint(at+1), size)
	number.Paint(p, geom.Pt(x+v.digits*v.col-number.Advance, y+lift), faint(quiet, full))
	x += (v.digits + 2) * v.col
	for _, s := range v.layLine(key{-1, int32(at), false}, k.Source, face, size).pieces {
		if x+s.x < v.view.W {
			s.run.Paint(p, geom.Pt(x+s.x, y+lift), faint(inks[s.kind].Get(th), full))
		}
	}
}

// pressPeek goes to the line of the declaration that row i shows.
func (v *View) pressPeek(i int, u *gunim.UI) {
	if k := v.peek; k != nil && k.Open != nil {
		line := k.First + int(v.rows[i].N) - 1
		if v.rows[i].N == 0 || int(v.rows[i].N) == k.rows()-1 {
			line = k.First
		}
		k.Open(line, u)
	}
}
