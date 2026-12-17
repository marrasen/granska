package codeview

import (
	"image/color"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/syntax"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// span is a name on a row: its first byte and the one after its last. The zero span is no name.
type span struct {
	row, from, to int
	left          bool // it is the one drawn on the old side
}

func (s span) in(p Pos) bool {
	return s.to > s.from && p.Row == s.row && p.Col >= s.from && p.Col <= s.to
}

// nameOn is the name at a place in the code, with row -1 for none.
func (v *View) nameOn(p Pos) span {
	l := v.Line(p.Row)
	from, to := word(l, p.Col)
	if from == to || l[from] >= '0' && l[from] <= '9' {
		return span{row: -1}
	}
	return span{row: p.Row, from: from, to: to}
}

// nameAt is the name drawn at p.
func (v *View) nameAt(p geom.Point) span {
	none := span{row: -1}
	i, ok := v.hitRow(p)
	left := v.leftAt(p.X)
	if !ok || v.rows[i].Op > Del {
		return none
	}
	if start, _ := v.room(i, left); p.X < start+v.gutter {
		return none
	}
	s, n := v.side(v.rows[i])
	l, ok := v.laid[key{v.rows[i].File, int32(n), v.rows[i].Op == Del}]
	if x := p.X - v.codeX(i, left); !ok || x > v.colX(l, len(s.Line(n))) {
		return none
	}
	at := v.nameOn(v.posAt(p, left))
	at.left = left && at.row >= 0 && !v.whole(i)
	return at
}

// Name is the name at a place, and where it starts: its file, whether it is on its old side, its line from 0 and its byte.
// The name is empty where there is none.
func (v *View) Name(at Pos) (name string, file int, old bool, line, col int) {
	s := v.nameOn(at)
	if at.Row < 0 || at.Row >= len(v.rows) || s.row < 0 {
		return "", 0, false, 0, 0
	}
	r := v.rows[at.Row]
	_, n := v.side(r)
	return v.Line(at.Row)[s.from:s.to], int(r.File), r.Op == Del, n, s.from
}

// Here is the place the keys are on: the caret, or the start of what is selected.
func (v *View) Here() Pos {
	a, b := v.ordered()
	if a == b && !v.inSight(a.Row) {
		return v.firstInSight()
	}
	return a
}

// restFor is how long the pointer rests on a name before it is asked what the name is.
const restFor = 350 * time.Millisecond

// look works out what the pointer is on: a link while Ctrl is held, and a name that it may come to rest on if it
// moved there itself, and not the code under it.
func (v *View) look(mods input.Mods, moved bool, u *gunim.UI) {
	at := span{row: -1}
	if v.inside && !v.held {
		at = v.nameAt(v.pointer)
	}
	link := span{}
	if v.OnName != nil && at.row >= 0 && (mods.Has(input.ModControl) || mods.Has(input.ModSuper)) {
		link = at
	}
	if link != v.link {
		v.link = link
		u.Invalidate()
	}
	if at == v.resting || !moved && at.row >= 0 {
		return
	}
	v.drop(u)
	v.resting = at
	if at.row >= 0 && v.OnRest != nil {
		v.unrest = u.After(restFor, func(u *gunim.UI) { run(v, v.OnRest, Pos{at.row, at.from}, u) })
	}
}

// drop takes the card away, and asks for no other until the pointer moves to another name.
func (v *View) drop(u *gunim.UI) {
	if v.unrest != nil {
		v.unrest()
		v.unrest = nil
	}
	v.resting = span{row: -1}
	if v.card.in.Target() != 0 {
		v.card.in.Animate(0, widget.Quick.Get(u.Theme()))
		u.Invalidate()
	}
}

// card tells what a name is, beside it.
type card struct {
	at        span
	code, doc string
	colours   *Colours
	in        *anim.Float
}

// The card's looks, beside those of gunim's tooltip.
const (
	cardWide  = 640
	cardLines = 16
)

// ShowCard tells what the name at a place is, if the pointer still rests there. The colours are code's, and may be nil.
func (v *View) ShowCard(at Pos, code, doc string, colours *Colours, u *gunim.UI) {
	if at.Row < 0 || v.resting.row != at.Row || v.resting.from != at.Col || code == "" && doc == "" {
		return
	}
	if lines := strings.Split(code, "\n"); len(lines) > cardLines {
		code = strings.Join(append(lines[:cardLines], "…"), "\n")
	}
	if cut, rest, more := strings.Cut(doc, "\n\n"); more && len(cut) > 80 && rest != "" {
		doc = cut // the first part says what it is
	}
	v.card.at, v.card.code, v.card.doc, v.card.colours = v.resting, strings.ReplaceAll(code, "\t", "    "), doc, nil
	if !strings.Contains(code, "\t") {
		v.card.colours = colours
	}
	v.card.in.Animate(1, widget.Quick.Get(u.Theme()))
	u.Invalidate()
}

// paintLink underlines the name that a click would follow.
func (v *View) paintLink(p *paint.Painter, th *theme.Live, l *line, y float32) {
	x0, x1 := v.colX(l, v.link.from), v.colX(l, v.link.to)
	p.RRect(geom.Rc(v.codeX(v.link.row, v.link.left)+x0, y+v.line-3, x1-x0, 1.5), 0, paint.Solid(widget.Accent.Get(th)))
}

// paintCard draws the card under its name, or over it where there is more room.
func (v *View) paintCard(p *paint.Painter, th *theme.Live) {
	in := v.card.in.Value()
	if in <= 0 || v.card.at.row >= len(v.rows) || v.rows[v.card.at.row].Op > Del {
		return
	}
	s, n := v.side(v.rows[v.card.at.row])
	l, ok := v.laid[key{v.rows[v.card.at.row].File, int32(n), v.rows[v.card.at.row].Op == Del}]
	if !ok || s == nil {
		return
	}
	const pad = 12
	mono, face, size := widget.MonoFont.Get(th), widget.Font.Get(th), widget.CodeSize.Get(th)
	room := min(cardWide, v.view.W-40) - 2*pad
	var code []text.Run
	w, h := float32(0), float32(pad)
	lines := strings.Split(v.card.code, "\n")
	if v.card.code == "" {
		lines = nil
	}
	for _, t := range lines {
		r := mono.Fit(t, size, room)
		code = append(code, r)
		w = max(w, r.Advance)
		h += v.line
	}
	doc := face.Layout(v.card.doc, text.Style{Size: widget.TextSize.Get(th)}, room)
	if v.card.doc != "" {
		if len(code) > 0 {
			h += pad / 2
		}
		w = max(w, doc.Size.W)
		h += doc.Size.H
	}
	w, h = w+2*pad, h+pad
	x := max(8, min(v.codeX(v.card.at.row, v.card.at.left)+v.colX(l, v.card.at.from)-pad, v.view.W-w-8))
	top := v.drawnY(v.card.at.row) - v.y.Value()
	y := top + v.line + 4
	if y+h > v.view.H && top > v.view.H-top {
		y = top - h - 4
	}
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: v.view.Point()}, Opacity: max(0, min(in, 1)), Clip: true})()
	box := geom.Rc(x, y, w, h)
	p.RRect(geom.Rc(x-1, y-1, w+2, h+2), 7, paint.Solid(HeadEdge.Get(th)))
	p.RRect(box, 6, paint.Solid(CardFill.Get(th)))
	at := y + pad
	for i, r := range code {
		v.paintColoured(p, th, r, lines[i], v.card.colours.line(i), mono, size, geom.Pt(x+pad, at+(v.line-v.glyph)/2))
		at += v.line
	}
	if v.card.doc != "" {
		if len(code) > 0 {
			at += pad / 2
		}
		doc.Paint(p, geom.Pt(x+pad, at), widget.Ink.Get(th))
	}
}

// paintColoured draws one line of code in its colours. It is in one fixed-width face, so each part's place is its column's.
func (v *View) paintColoured(p *paint.Painter, th *theme.Live, whole text.Run, l string, tokens []token, face *text.Face, size float32, at geom.Point) {
	if len(tokens) == 0 || whole.Advance < face.Shape(l, size).Advance {
		whole.Paint(p, at, widget.Ink.Get(th))
		return
	}
	end := 0
	part := func(from, to int, c color.NRGBA) {
		if from < to {
			r := face.Shape(l[from:to], size)
			r.Paint(p, at, c)
			at.X += r.Advance
		}
	}
	for _, t := range tokens {
		from := min(int(t.from), len(l))
		to := min(from+int(t.n), len(l))
		part(end, from, inks[syntax.Plain].Get(th))
		part(from, to, inks[t.kind].Get(th))
		end = max(end, to)
	}
	part(end, len(l), inks[syntax.Plain].Get(th))
}
