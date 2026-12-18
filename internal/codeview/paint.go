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
	NoneFill = theme.Color("diff.none", rgba(0xffffff0a)) // where one side has no line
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
	theme.Set(GapFill, rgba(0x2f6fe014)), theme.Set(NoneFill, rgba(0x0000000b)),
	theme.Set(CardFill, rgba(0xffffffff)),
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
	code   string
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
	l := v.layLine(k, s, face, size)
	if o := i + int(r.Pair); r.Pair != 0 && o >= 0 && o < len(v.rows) {
		from, to, _ := changed(l.code, v.Line(o))
		l.marks = [2]float32{v.colX(l, from), v.colX(l, to)}
	}
	return l
}

// layLine lays a line of a source out, or finds it laid out.
func (v *View) layLine(k key, s *Source, face *text.Face, size float32) *line {
	if l, ok := v.laid[k]; ok {
		l.seen = v.frame
		return l
	}
	l, n := &line{seen: v.frame}, int(k.line)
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
	l.code = code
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
	v.setGutter() // the margin may be on its way
	face, size := widget.MonoFont.Get(th), widget.CodeSize.Get(th)
	all := geom.Rect{Max: box.Point()}
	p.RRect(all, 0, paint.Solid(widget.CodeEditorFill.Get(th)))
	defer p.Layer(paint.LayerOpts{Bounds: all, Opacity: 1, Clip: true})()
	if len(v.rows) == 0 {
		return
	}
	off := v.y.Value()
	first, cells := v.rowAt(off), v.cells(off)
	v.paintBacks(p, th, face, size, cells)
	if v.split {
		x, w := v.half(true)
		v.paintCode(p, th, face, size, cells, x, w, func(c cell) bool { return c.left })
		x, w = v.half(false)
		v.paintCode(p, th, face, size, cells, x, w, func(c cell) bool { return !c.left && !v.whole(c.row) })
		v.paintEdge(p, th, cells)
	}
	v.paintCode(p, th, face, size, cells, 0, box.W, func(c cell) bool { return v.whole(c.row) })
	for _, c := range cells {
		if c.row >= 0 && v.rows[c.row].Op == Head {
			v.paintHead(p, th, v.rows[c.row].File, c.y, box.W, false)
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
	if l := v.place(i); l >= v.fresh && l < v.after {
		return v.fade.Value()
	}
	return 1
}

// paintBacks draws what lies behind the code, and the line numbers, which don't move sideways.
func (v *View) paintBacks(p *paint.Painter, th *theme.Live, face *text.Face, size float32, cells []cell) {
	lift := (v.line - v.glyph) / 2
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
	for _, at := range cells {
		i, y := at.row, at.y
		if i < 0 {
			x, w := v.half(at.left)
			p.RRect(geom.Rc(x, y, w, v.line), 0, paint.Solid(NoneFill.Get(th)))
			continue
		}
		r, full := v.rows[i], v.clear(i)
		x, w := v.room(i, at.left)
		sign, ink := "", quiet
		switch r.Op {
		case Add:
			p.RRect(geom.Rc(x, y, w, v.line), 0, paint.Solid(faint(AddFill.Get(th), full)))
			sign, ink = "+", AddInk.Get(th)
		case Del:
			p.RRect(geom.Rc(x, y, w, v.line), 0, paint.Solid(faint(DelFill.Get(th), full)))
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
			v.paintTalk(p, th, v.files[r.File].Talk[r.N], y, size, full, v.over.Row == i && v.inside)
			continue
		case Declared:
			v.paintPeek(p, th, face, size, i, y, full, v.over.Row == i && v.inside)
			continue
		case Head:
			continue
		}
		if i == v.caret.Row && v.anchor == v.caret && (v.whole(i) || at.left == v.onLeft()) {
			p.RRect(geom.Rc(x, y, w, v.line), 0, paint.Solid(widget.CodeLineFill.Get(th)))
		}
		if in := v.marginIn.Value(); in > 0 && v.plain() {
			if n := int(max(r.Old, r.New)); n >= 0 && n < len(v.margin) && v.margin[n] != "" {
				if n > 0 {
					p.RRect(geom.Rc(x, y, marginCols*v.col*in, 1), 0, paint.Solid(faint(HeadEdge.Get(th), full*in)))
				}
				face.Fit(v.margin[n], size, (marginCols-2)*v.col*in).Paint(p, geom.Pt(x+v.col, y+lift), faint(quiet, full*in))
			}
		}
		end := x + v.gutter - 2*v.col
		switch {
		case (v.split || v.plain()) && (at.left || r.New < 0):
			number(r.Old, end, y+lift, faint(quiet, full))
		case v.split || v.plain():
			number(r.New, end, y+lift, faint(quiet, full))
		default:
			if r.Old >= 0 {
				number(r.Old, v.digits*v.col+v.col, y+lift, faint(quiet, full))
			}
			if r.New >= 0 {
				number(r.New, end, y+lift, faint(quiet, full))
			}
		}
		if sign != "" {
			face.Shape(sign, size).Paint(p, geom.Pt(x+v.gutter-1.5*v.col, y+lift), faint(ink, full))
		}
		if v.OnComment != nil && v.inside && !v.held && v.over.Row == i && (v.whole(i) || at.left == (v.over.Col == 1)) {
			b, s, full := v.addW(), v.glyph, full*v.hint.Value()
			box := geom.Rc(x+v.col/2, y+(v.line-b)/2, b, b)
			p.RRect(box, 4, paint.Solid(faint(widget.Accent.Get(th), full)))
			widget.PaintIcon(p, th, icon.MessageSquarePlus, geom.Rc(box.Min.X+(b-s)/2, box.Min.Y+(b-s)/2, s, s), faint(widget.ButtonPrimaryInk.Get(th), full))
		}
	}
}

// addW is the width of the button that comments on a line.
func (v *View) addW() float32 { return min(v.line-2, v.glyph+6) }

// paintEdge draws the line between the sides, where there is code on them.
func (v *View) paintEdge(p *paint.Painter, th *theme.Live, cells []cell) {
	x, _ := v.half(false)
	for _, c := range cells {
		if !c.left && (c.row < 0 || !v.whole(c.row)) {
			p.RRect(geom.Rc(x, c.y, 1, v.line), 0, paint.Solid(HeadEdge.Get(th)))
		}
	}
}

// paintTalk draws a line of a conversation, on a ground of its own with a bar at its left.
func (v *View) paintTalk(p *paint.Painter, th *theme.Live, s Said, y, size, full float32, over bool) {
	h := v.line
	if s.End {
		h-- // a sliver of the code's ground parts two
	}
	p.RRect(geom.Rc(v.gutter, y, v.view.W-v.gutter, h), 0, paint.Solid(faint(CardFill.Get(th), full)))
	ink, bar := widget.Ink.Get(th), widget.Accent.Get(th)
	if s.Quiet {
		ink, bar = widget.Placeholder.Get(th), widget.Placeholder.Get(th)
	}
	p.RRect(geom.Rc(v.gutter, y, 3, h), 0, paint.Solid(faint(bar, full)))
	x, room := v.gutter+2*v.col, v.view.W-2*v.col
	if s.End && v.OnTalk != nil {
		c := widget.Placeholder.Get(th)
		if over {
			c = widget.LinkInk.Get(th)
		}
		words := widget.Font.Get(th).Shape("Answer", size)
		room -= words.Advance
		words.Paint(p, geom.Pt(room, y+(v.line-words.Height())/2), faint(c, full))
		room -= v.col
	}
	if s.Who != "" {
		who := widget.MediumFont.Get(th).Fit(s.Who, size, room-x)
		who.Paint(p, geom.Pt(x, y+(v.line-who.Height())/2), faint(ink, full))
		x += who.Advance + v.col
		ink = widget.Placeholder.Get(th)
	}
	words := widget.Font.Get(th).Fit(s.Text, size, room-x)
	words.Paint(p, geom.Pt(x, y+(v.line-words.Height())/2), faint(ink, full))
}

// paintCode draws the code of the rows that are in a part of the view, from start and w wide, clipped as it scrolls sideways.
func (v *View) paintCode(p *paint.Painter, th *theme.Live, face *text.Face, size float32, cells []cell, start, w float32, in func(cell) bool) {
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rc(start+v.gutter, 0, w-v.gutter, v.view.H), Opacity: 1, Clip: true})()
	x := start + v.gutter - v.x.Value()
	lift := (v.line - v.glyph) / 2
	var ink [len(inks)]color.NRGBA
	for k := range inks {
		ink[k] = inks[k].Get(th)
	}
	a, b := v.ordered()
	picked := widget.NewSelectionShape(p, th, widget.Selection.Get(th))
	laid := make([]*line, len(cells))
	for k, at := range cells {
		i, y := at.row, at.y
		if i < 0 || v.rows[i].Op > Del || !in(at) {
			continue
		}
		l := v.lay(i, face, size)
		laid[k] = l
		if l.marks[1] > l.marks[0] {
			c := AddWord.Get(th)
			if v.rows[i].Op == Del {
				c = DelWord.Get(th)
			}
			p.RRect(geom.Rc(x+l.marks[0], y, l.marks[1]-l.marks[0], v.line), 3, paint.Solid(faint(c, v.clear(i))))
		}
		for n := v.hitsFrom(i); n < len(v.hits) && v.hits[n].row == i && v.hits[n].from < longest; n++ {
			c := FindFill
			if n == v.hit {
				c = FindHere
			}
			x0, x1 := v.colX(l, v.hits[n].from), v.colX(l, v.hits[n].to)
			p.RRect(geom.Rc(x+x0, y, x1-x0, v.line), 3, paint.Solid(c.Get(th)))
		}
		if a != b && i >= a.Row && i <= b.Row && v.picks(v.rows[i]) && (v.whole(i) || at.left == v.onLeft()) {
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
	for k, cell := range cells {
		i, l, y := cell.row, laid[k], cell.y+lift
		if l == nil {
			continue
		}
		full := v.clear(i)
		if i == v.link.row && v.link.to > 0 && v.link.left == cell.left {
			v.paintLink(p, th, l, cell.y)
		}
		tint := float32(1)
		if v.tinting[v.rows[i].File] {
			tint = v.tint.Value()
		}
		for _, s := range l.pieces {
			at := x + s.x
			if at > start+w || at+s.run.Advance < start+v.gutter {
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

// tickW is the width of the part of a heading that ticks the file, and openW of the part before it that opens it.
func (v *View) tickW() float32 { return 12 * v.col }
func (v *View) openW() float32 {
	if v.OnOpen == nil {
		return 0
	}
	return 9 * v.col
}

// paintHead draws a file's heading at y: a chevron, the name, what it was called, and how many lines changed. The tick is at
// its end. A heading held at the top casts a line, as code passes under it.
func (v *View) paintHead(p *paint.Painter, th *theme.Live, file int32, y, w float32, held bool) {
	fl, h := &v.files[file], v.headH()
	p.RRect(geom.Rc(0, y, w, h), 0, paint.Solid(HeadFill.Get(th)))
	if int(file) == v.top && len(v.files) > 1 { // the file the keys act on
		lit := widget.Accent.Get(th)
		tint := lit
		tint.A, lit.A = uint8(0x1c*v.lit.Value()), uint8(float32(lit.A)*v.lit.Value())
		p.RRect(geom.Rc(0, y, w, h), 0, paint.Solid(tint))
		p.RRect(geom.Rc(0, y, 3, h), 0, paint.Solid(lit))
	}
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
	x, room := 14+s, w-v.tickW()-v.openW()-16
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
	if v.OnOpen != nil {
		x, room = w-v.tickW()-v.openW(), w-v.tickW()
		widget.PaintIcon(p, th, icon.FileText, geom.Rc(x, mid-s/2, s, s), quiet)
		x += s + 6
		put(face, "Open", quiet)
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
