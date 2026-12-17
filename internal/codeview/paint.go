package codeview

import (
	"image/color"
	"math"
	"path"
	"strconv"
	"unicode/utf8"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/syntax"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

const (
	tabs    = 4    // columns
	longest = 2000 // bytes of a line that are shown, as a minified file may be one line
)

func rgba(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}
}

// The looks of the view that are its own. The rest are gunim's.
var (
	AddFill  = theme.Color("diff.add", rgba(0x2ea04326))
	DelFill  = theme.Color("diff.del", rgba(0xf8514926))
	AddWord  = theme.Color("diff.add.word", rgba(0x2ea0436b))
	DelWord  = theme.Color("diff.del.word", rgba(0xf851496b))
	AddInk   = theme.Foreground("diff.add.ink", rgba(0x56d364ff))
	DelInk   = theme.Foreground("diff.del.ink", rgba(0xff7b72ff))
	HeadFill = theme.Color("diff.head", rgba(0x222732ff))
	HeadEdge = theme.Color("diff.head.edge", rgba(0x343b4aff))
	GapFill  = theme.Color("diff.gap", rgba(0x2f6fe01c))
	FindFill = theme.Color("diff.find", rgba(0xe3b34138))
	FindHere = theme.Color("diff.find.here", rgba(0xe3b34178))
	CardFill = theme.Color("diff.card", rgba(0x1b1f29ff))
	HeadRoom = theme.Length("diff.head.room", 20) // what a heading takes over a line of code
)

// Light are the values for a light theme.
var Light = []theme.Entry{
	theme.Set(AddFill, rgba(0x2ea04322)), theme.Set(DelFill, rgba(0xf851491e)),
	theme.Set(AddWord, rgba(0x2ea04355)), theme.Set(DelWord, rgba(0xf8514948)),
	theme.Set(AddInk, rgba(0x1a7f37ff)), theme.Set(DelInk, rgba(0xcf222eff)),
	theme.Set(HeadFill, rgba(0xe9edf4ff)), theme.Set(HeadEdge, rgba(0xd0d7e2ff)),
	theme.Set(GapFill, rgba(0x2f6fe014)), theme.Set(CardFill, rgba(0xffffffff)),
}

// key names a line of a file, whatever row it is on.
type key struct {
	file int32
	line int32
	old  bool
}

type piece struct {
	x    float32
	from int // bytes of the line
	text string
	run  text.Run
	kind syntax.Kind
}

// line is a line laid out.
type line struct {
	pieces []piece
	width  float32
	marks  [2]float32 // the part that changed within it
	seen   uint32
}

// lay lays row i out, or finds it laid out.
func (v *View) lay(i int, face *text.Face, size float32) *line {
	r := v.rows[i]
	s, n := v.side(r)
	k := key{r.File, int32(n), r.Op == Del}
	if l, ok := v.laid[k]; ok {
		l.seen = v.frame
		return l
	}
	l := &line{seen: v.frame}
	code := s.Line(n)
	if len(code) > longest {
		to := longest
		for !utf8.RuneStart(code[to]) {
			to--
		}
		code = code[:to] + "…"
	}
	add := func(from, to int, kind syntax.Kind) {
		for from < to {
			if code[from] == '\t' {
				stop := v.col * tabs
				l.width += stop - float32(math.Mod(float64(l.width), float64(stop)))
				from++
				continue
			}
			end := from
			for end < to && code[end] != '\t' {
				end++
			}
			run := face.Shape(code[from:end], size)
			l.pieces = append(l.pieces, piece{l.width, from, code[from:end], run, kind})
			l.width += run.Advance
			from = end
		}
	}
	at := 0
	for _, t := range s.colours.line(n) {
		from, to := min(int(t.from), len(code)), min(int(t.from)+int(t.n), len(code))
		add(at, from, syntax.Plain)
		add(from, to, t.kind)
		at = max(at, to)
	}
	add(at, len(code), syntax.Plain)
	if o := i + int(r.Pair); r.Pair != 0 && o >= 0 && o < len(v.rows) {
		from, to, _ := changed(code, v.Line(o))
		l.marks = [2]float32{v.colX(l, from), v.colX(l, to)}
	}
	v.laid[k] = l
	return l
}

// colX is where byte col of a line laid out starts. Between the pieces stand tabs.
func (v *View) colX(l *line, col int) float32 {
	x, end := float32(0), 0
	tab := func(to float32, before int) float32 { return x + (to-x)*float32(col-end)/float32(max(1, before-end)) }
	for _, p := range l.pieces {
		if col < p.from {
			return tab(p.x, p.from)
		}
		if col <= p.from+len(p.text) {
			return p.x + p.run.CaretX(utf8.RuneCountInString(p.text[:col-p.from]))
		}
		x, end = p.x+p.run.Advance, p.from+len(p.text)
	}
	return min(l.width, x+float32(col-end)*v.col*tabs)
}

// colAt is the byte of the line at x.
func (v *View) colAt(l *line, x float32) int {
	end := 0
	for _, p := range l.pieces {
		if x < p.x {
			return p.from
		}
		if x < p.x+p.run.Advance {
			n := p.run.Index(x - p.x)
			at := 0
			for ; n > 0 && at < len(p.text); n-- {
				_, w := utf8.DecodeRuneInString(p.text[at:])
				at += w
			}
			return p.from + at
		}
		end = p.from + len(p.text)
	}
	return end
}

var inks = [...]theme.Token[color.NRGBA]{widget.Ink, widget.SyntaxKeyword, widget.SyntaxBuiltin, widget.SyntaxType, widget.SyntaxFunction,
	widget.SyntaxString, widget.SyntaxNumber, widget.SyntaxComment, widget.SyntaxOperator, widget.SyntaxVariable}

func faint(c color.NRGBA, by float32) color.NRGBA {
	c.A = uint8(float32(c.A) * max(0, min(by, 1)))
	return c
}

// Paint implements [gunim.Node].
func (v *View) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, _ gunim.Children) {
	th := f.Theme
	v.frame++
	face, size := widget.MonoFont.Get(th), widget.CodeSize.Get(th)
	all := geom.Rect{Max: box.Point()}
	p.RRect(all, 0, paint.Solid(widget.CodeEditorFill.Get(th)))
	defer p.Layer(paint.LayerOpts{Bounds: all, Opacity: 1, Clip: true})()
	if len(v.rows) == 0 {
		return
	}
	off, left := v.y.Value(), v.x.Value()
	first := v.rowAt(off)
	last := first
	for last < len(v.rows) && v.drawnY(last)-off < box.H {
		last++
	}
	v.paintBacks(p, th, face, size, first, last, off)
	v.paintCode(p, th, face, size, first, last, off, left)
	for i := first; i < last; i++ {
		if v.rows[i].Op == Head {
			v.paintHead(p, th, v.rows[i].File, v.drawnY(i)-off, box.W, false)
		}
	}
	// The heading of the file in view stays at the top, until the next one pushes it out.
	top := v.rows[first].File
	from, to := v.fileRows(int(top))
	if at := v.drawnY(from) - off; at < 0 {
		y := float32(0)
		if to < len(v.rows) {
			y = min(0, v.drawnY(to)-off-v.headH())
		}
		v.paintHead(p, th, top, y, box.W, true)
	}
	v.paintCard(p, th)
	if len(v.laid) > 1000 {
		for k, l := range v.laid {
			if l.seen+120 < v.frame {
				delete(v.laid, k)
			}
		}
	}
}

// clear is how clear row i is drawn: rows just let in come out of nothing.
func (v *View) clear(i int) float32 {
	if i >= v.fresh && i < v.after {
		return v.fade.Value()
	}
	return 1
}

// paintBacks draws what lies behind the code, and the line numbers, which don't move sideways.
func (v *View) paintBacks(p *paint.Painter, th *theme.Live, face *text.Face, size float32, first, last int, off float32) {
	w, lift := v.view.W, (v.line-v.glyph)/2
	number := func(n int32, right, y float32, c color.NRGBA) {
		run, ok := v.nums[n]
		if !ok {
			if len(v.nums) > 4000 {
				clear(v.nums)
			}
			run = face.Shape(strconv.Itoa(int(n)+1), size)
			v.nums[n] = run
		}
		run.Paint(p, geom.Pt(right-run.Advance, y), c)
	}
	quiet := widget.CodeGutterInk.Get(th)
	for i := first; i < last; i++ {
		r, y, full := v.rows[i], v.drawnY(i)-off, v.clear(i)
		sign, ink := "", quiet
		switch r.Op {
		case Add:
			p.RRect(geom.Rc(0, y, w, v.line), 0, paint.Solid(faint(AddFill.Get(th), full)))
			sign, ink = "+", AddInk.Get(th)
		case Del:
			p.RRect(geom.Rc(0, y, w, v.line), 0, paint.Solid(faint(DelFill.Get(th), full)))
			sign, ink = "−", DelInk.Get(th)
		case Gap:
			p.RRect(geom.Rc(0, y, w, v.line), 0, paint.Solid(faint(GapFill.Get(th), full)))
			words := "Show " + strconv.Itoa(int(r.N)) + " more lines"
			if r.N == 1 {
				words = "Show 1 more line"
			}
			c := quiet
			if v.over.Row == i && v.inside {
				c = widget.Ink.Get(th)
			}
			widget.PaintIcon(p, th, icon.UnfoldVertical, geom.Rc(v.gutter-v.col-v.glyph, y+lift, v.glyph, v.glyph), faint(c, full))
			widget.Font.Get(th).Shape(words, size).Paint(p, geom.Pt(v.gutter, y+lift), faint(c, full))
			continue
		case Note:
			widget.Font.Get(th).Shape(v.files[r.File].Note, size).Paint(p, geom.Pt(2*v.col, y+lift), faint(quiet, full))
			continue
		case Talk:
			v.paintTalk(p, th, v.files[r.File].Talk[r.N], y, size, full, i+1 < len(v.rows) && v.rows[i+1].Op == Talk)
			continue
		case Head:
			continue
		}
		if i == v.caret.Row && v.anchor == v.caret {
			p.RRect(geom.Rc(0, y, w, v.line), 0, paint.Solid(widget.CodeLineFill.Get(th)))
		}
		if r.Old >= 0 {
			number(r.Old, v.oldEnd(), y+lift, faint(quiet, full))
		}
		if r.New >= 0 {
			number(r.New, v.gutter-2*v.col, y+lift, faint(quiet, full))
		}
		if sign != "" {
			face.Shape(sign, size).Paint(p, geom.Pt(v.gutter-1.5*v.col, y+lift), faint(ink, full))
		}
	}
}

// paintTalk draws a line of a conversation, on a ground of its own with a bar at its left.
func (v *View) paintTalk(p *paint.Painter, th *theme.Live, s Said, y, size, full float32, more bool) {
	h := v.line
	if !more {
		h-- // a sliver of the code's ground parts two
	}
	p.RRect(geom.Rc(v.gutter, y, v.view.W-v.gutter, h), 0, paint.Solid(faint(CardFill.Get(th), full)))
	ink, bar := widget.Ink.Get(th), widget.Accent.Get(th)
	if s.Quiet {
		ink, bar = widget.Placeholder.Get(th), widget.Placeholder.Get(th)
	}
	p.RRect(geom.Rc(v.gutter, y, 3, h), 0, paint.Solid(faint(bar, full)))
	x, room := v.gutter+2*v.col, v.view.W-2*v.col
	if s.Who != "" {
		who := widget.MediumFont.Get(th).Fit(s.Who, size, room-x)
		who.Paint(p, geom.Pt(x, y+(v.line-who.Height())/2), faint(ink, full))
		x += who.Advance + v.col
		ink = widget.Placeholder.Get(th)
	}
	words := widget.Font.Get(th).Fit(s.Text, size, room-x)
	words.Paint(p, geom.Pt(x, y+(v.line-words.Height())/2), faint(ink, full))
}

// paintCode draws the code itself, clipped to its part of the view, as it scrolls sideways.
func (v *View) paintCode(p *paint.Painter, th *theme.Live, face *text.Face, size float32, first, last int, off, left float32) {
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rc(v.gutter, 0, v.view.W-v.gutter, v.view.H), Opacity: 1, Clip: true})()
	lift := (v.line - v.glyph) / 2
	var ink [len(inks)]color.NRGBA
	for k := range inks {
		ink[k] = inks[k].Get(th)
	}
	a, b := v.ordered()
	picked := widget.NewSelectionShape(p, th, widget.Selection.Get(th))
	laid := make([]*line, last-first)
	found := v.hitsFrom(first)
	for i := first; i < last; i++ {
		if v.rows[i].Op > Del {
			continue
		}
		l, y := v.lay(i, face, size), v.drawnY(i)-off
		laid[i-first] = l
		x := v.gutter - left
		if l.marks[1] > l.marks[0] {
			c := AddWord.Get(th)
			if v.rows[i].Op == Del {
				c = DelWord.Get(th)
			}
			p.RRect(geom.Rc(x+l.marks[0], y, l.marks[1]-l.marks[0], v.line), 3, paint.Solid(faint(c, v.clear(i))))
		}
		for ; found < len(v.hits) && v.hits[found].row <= i; found++ {
			if h := v.hits[found]; h.row == i {
				c := FindFill
				if found == v.hit {
					c = FindHere
				}
				x0, x1 := v.colX(l, h.from), v.colX(l, h.to)
				p.RRect(geom.Rc(x+x0, y, x1-x0, v.line), 3, paint.Solid(c.Get(th)))
			}
		}
		if a != b && i >= a.Row && i <= b.Row {
			x0, x1 := float32(0), l.width+v.col
			if i == a.Row {
				x0 = v.colX(l, a.Col)
			}
			if i == b.Row {
				x1 = v.colX(l, b.Col)
			}
			picked.Line(geom.Rc(x+x0, y, max(x1-x0, 0), v.line))
		}
	}
	picked.Done()
	for i := first; i < last; i++ {
		l, y, full := laid[i-first], v.drawnY(i)-off+lift, v.clear(i)
		if l == nil {
			continue
		}
		if i == v.link.row && v.link.to > 0 {
			v.paintLink(p, th, l, v.drawnY(i)-off)
		}
		tint := float32(1)
		if v.tinting[v.rows[i].File] {
			tint = v.tint.Value()
		}
		for _, s := range l.pieces {
			at := v.gutter - left + s.x
			if at > v.view.W || at+s.run.Advance < v.gutter {
				continue
			}
			c := ink[s.kind]
			if tint < 1 {
				c = anim.MixColor(ink[syntax.Plain], c, tint)
			}
			s.run.Paint(p, geom.Pt(at, y), faint(c, full))
		}
	}
}

// tickW is the width of the part of a heading that ticks the file.
func (v *View) tickW() float32 { return 12 * v.col }

// paintHead draws a file's heading at y: a chevron, the name, what it was called, and how many lines changed. The tick is at
// its end. A heading held at the top casts a line, as code passes under it.
func (v *View) paintHead(p *paint.Painter, th *theme.Live, file int32, y, w float32, held bool) {
	fl, h := &v.files[file], v.headH()
	p.RRect(geom.Rc(0, y, w, h), 0, paint.Solid(HeadFill.Get(th)))
	edge := paint.Solid(HeadEdge.Get(th))
	if !held {
		p.RRect(geom.Rc(0, y, w, 1), 0, edge)
	}
	p.RRect(geom.Rc(0, y+h-1, w, 1), 0, edge)
	face, bold, size := widget.Font.Get(th), widget.MediumFont.Get(th), widget.TextSize.Get(th)
	ink, quiet := widget.Ink.Get(th), widget.Placeholder.Get(th)
	s := widget.IconSize.Get(th)
	mid := y + h/2
	ic := icon.ChevronDown
	if fl.Folded {
		ic = icon.ChevronRight
	}
	if fl.Plain {
		ic = icon.File
	}
	widget.PaintIcon(p, th, ic, geom.Rc(8, mid-s/2, s, s), quiet)
	x, room := 14+s, w-v.tickW()-16
	put := func(f *text.Face, words string, c color.NRGBA) {
		if words == "" || x >= room {
			return
		}
		run := f.Fit(words, size, room-x)
		run.Paint(p, geom.Pt(x, mid-run.Height()/2), c)
		x += run.Advance
	}
	name := ink
	if fl.Ticked {
		name = quiet
	}
	if fl.From != "" {
		put(face, fl.From+"  →  ", quiet)
	}
	dir, base := path.Split(fl.Name)
	put(face, dir, quiet)
	put(bold, base, name)
	x += 14
	if fl.Added > 0 {
		put(face, "+"+strconv.Itoa(fl.Added), AddInk.Get(th))
		x += 8
	}
	if fl.Deleted > 0 {
		put(face, "−"+strconv.Itoa(fl.Deleted), DelInk.Get(th))
	}
	if fl.Plain {
		return
	}
	ic, c := icon.Square, quiet
	if fl.Ticked {
		ic, c = icon.SquareCheck, widget.Accent.Get(th)
	}
	x = w - v.tickW()
	room = w
	widget.PaintIcon(p, th, ic, geom.Rc(x, mid-s/2, s, s), c)
	x += s + 6
	put(face, "Viewed", quiet)
}
