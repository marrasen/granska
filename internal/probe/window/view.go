package window

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// Note is a node between two lines, as a thread of comments: After is the row it follows.
type Note struct {
	After int
	Node  gunim.Node
	h     float32
	grow  *anim.Float
}

type Pos struct{ Row, Col int } // Col counts runes

type View struct {
	anim.Group
	M     *Model
	Split bool // side by side
	Notes []*Note
	// OnToken runs with the word under the pointer on Ctrl+click.
	OnToken func(row int, word string, u *gunim.UI)

	scroll      *anim.Float
	moves       anim.Moves
	line, glyph float32
	colW        float32
	gutter      float32
	view        geom.Size
	cache       map[int32]*laid // laid out rows, by row
	frame       uint32
	nums        map[int32]text.Run
	anchor, car Pos
	held        bool
	hot         Pos
	hotWord     [2]int
	ctrl        bool
	scratch     []span
	laidOnce    bool
}

type seg struct {
	x   float32
	run text.Run
	k   syntax.Kind
}
type laid struct {
	segs   []seg
	mx, mw float32 // the part that changed within the line
	seen   uint32
}

func New(m *Model) *View {
	v := &View{M: m, scroll: anim.NewFloat(0), cache: map[int32]*laid{}, nums: map[int32]text.Run{}, hot: Pos{-1, 0}}
	v.Add(v.scroll)
	return v
}

func (v *View) AddNote(n *Note) {
	n.grow = anim.NewFloat(1)
	v.Add(n.grow)
	v.Notes = append(v.Notes, n)
}

func (v *View) Children() []gunim.Node {
	out := make([]gunim.Node, len(v.Notes))
	for i, n := range v.Notes {
		out[i] = n.Node
	}
	return out
}

func (v *View) Step(dt time.Duration) bool { return v.moves.Note(v.Group.Step(dt)) }

// top is the y of row i in the content: the rows before it and the notes between them. The notes are few, in order.
func (v *View) top(i int) float32 {
	y := float32(i) * v.line
	for _, n := range v.Notes {
		if n.After >= i {
			break
		}
		y += n.h * n.grow.Value()
	}
	return y
}

func (v *View) rowAt(y float32) int {
	for _, n := range v.Notes {
		foot := v.top(n.After) + v.line
		if y < foot {
			break
		}
		_ = foot
	}
	lo, hi := 0, len(v.M.Rows)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if v.top(mid) <= y {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

func (v *View) end() float32 { return max(0, v.top(len(v.M.Rows))-v.view.H) }

// Layout implements gunim.Node.
func (v *View) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	th := f.Theme
	face, size := widget.MonoFont.Get(th), widget.CodeSize.Get(th)
	if !v.laidOnce {
		sp := face.Shape("0", size)
		v.glyph, v.colW = sp.Height(), sp.Advance
		v.line = float32(math.Ceil(float64(v.glyph * widget.CodeLineHeight.Get(th))))
		v.gutter = v.colW*12 + 24
		v.laidOnce = true
	}
	v.view = c.Max
	for i := range v.Notes {
		n := v.Notes[i]
		k := kids.At(i)
		n.h = k.Layout(gunim.Loose(geom.Sz(min(v.view.W-v.gutter-20, 760), 1e6))).H + 12
		k.Place(geom.Pt(v.gutter+10, v.top(n.After)+v.line+6-v.scroll.Value()))
	}
	return c.Max
}

func (v *View) lay(i int, face *text.Face, size float32, r Row) *laid {
	if l, ok := v.cache[int32(i)]; ok {
		l.seen = v.frame
		return l
	}
	l := &laid{seen: v.frame}
	f := &v.M.Files[r.File]
	side, n := f.New, r.New
	if r.Op == Del {
		side, n = f.Old, r.Old
	}
	s := side.Line(int(n))
	v.scratch = side.spans(v.scratch[:0], int(n))
	x := float32(0)
	tab := v.colW * 4
	var as, ae int
	if r.Pair != 0 {
		o := v.M.Rows[i+int(r.Pair)]
		if r.Op == Del {
			as, ae, _, _ = intraline(s, f.New.Line(int(o.New)))
		} else {
			_, _, as, ae = intraline(f.Old.Line(int(o.Old)), s)
		}
	}
	mark := func(b int, x float32) {
		if ae > as {
			if b <= as {
				l.mx = x
			}
			if b <= ae {
				l.mw = x
			}
		}
	}
	for _, sp := range v.scratch {
		for a := sp.s; a < sp.e; {
			if s[a] == '\t' {
				mark(a, x)
				x += tab - float32(math.Mod(float64(x), float64(tab)))
				a++
				mark(a, x)
				continue
			}
			e := a
			for e < sp.e && s[e] != '\t' {
				e++
			}
			run := face.Shape(s[a:e], size)
			l.segs = append(l.segs, seg{x, run, sp.k})
			if ae > as {
				for _, b := range [2]int{as, ae} {
					if b >= a && b <= e {
						mark(b, x+run.CaretX(utf8.RuneCountInString(s[a:b])))
					}
				}
			}
			x += run.Advance
			a = e
		}
	}
	v.cache[int32(i)] = l
	return l
}

var (
	addFill  = theme.Color("diff.add", color.NRGBA{0x2e, 0xa0, 0x43, 0x26})
	delFill  = theme.Color("diff.del", color.NRGBA{0xf8, 0x51, 0x49, 0x26})
	addWord  = theme.Color("diff.add.word", color.NRGBA{0x2e, 0xa0, 0x43, 0x66})
	delWord  = theme.Color("diff.del.word", color.NRGBA{0xf8, 0x51, 0x49, 0x66})
	headFill = theme.Color("diff.head", color.NRGBA{0x22, 0x27, 0x32, 0xff})
)

func ink(k syntax.Kind) theme.Token[color.NRGBA] {
	return [...]theme.Token[color.NRGBA]{widget.Ink, widget.SyntaxKeyword, widget.SyntaxBuiltin, widget.SyntaxType, widget.SyntaxFunction,
		widget.SyntaxString, widget.SyntaxNumber, widget.SyntaxComment, widget.SyntaxOperator, widget.SyntaxVariable}[k]
}

// Paint implements gunim.Node.
func (v *View) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	th := f.Theme
	v.frame++
	var inks [10]color.NRGBA
	for k := range inks {
		inks[k] = ink(syntax.Kind(k)).Get(th)
	}
	face, size := widget.MonoFont.Get(th), widget.CodeSize.Get(th)
	all := geom.Rect{Max: box.Point()}
	p.RRect(all, 0, paint.Solid(widget.CodeEditorFill.Get(th)))
	defer p.Layer(paint.LayerOpts{Bounds: all, Opacity: 1, Clip: true})()
	off := v.scroll.Value()
	lift := (v.line - v.glyph) / 2
	first := v.rowAt(off)
	gut := widget.CodeGutterInk.Get(th)
	af, df, aw, dw := paint.Solid(addFill.Get(th)), paint.Solid(delFill.Get(th)), paint.Solid(addWord.Get(th)), paint.Solid(delWord.Get(th))
	a, b := v.anchor, v.car
	if b.Row < a.Row || b.Row == a.Row && b.Col < a.Col {
		a, b = b, a
	}
	i := first
	// A run of rows of one kind is one rectangle.
	for y := v.top(first) - off; i < len(v.M.Rows) && y < box.H; i++ {
		y = v.top(i) - off
		r := v.M.Rows[i]
		fl := &v.M.Files[r.File]
		switch r.Op {
		case Head:
			v.head(p, th, face, size, fl, y, box.W, lift)
			continue
		case Hunk:
			p.RRect(geom.Rc(0, y, box.W, v.line), 0, paint.Solid(widget.CodeGutterFill.Get(th)))
			continue
		case Add:
			p.RRect(geom.Rc(0, y, box.W, v.line), 0, af)
		case Del:
			p.RRect(geom.Rc(0, y, box.W, v.line), 0, df)
		}
		l := v.lay(i, face, size, r)
		if l.mw > l.mx {
			w := aw
			if r.Op == Del {
				w = dw
			}
			p.RRect(geom.Rc(v.gutter+l.mx, y, l.mw-l.mx, v.line), 3, w)
		}
		if a != b && i >= a.Row && i <= b.Row {
			x0, x1 := float32(0), box.W-v.gutter
			if i == a.Row {
				x0 = v.colX(l, a.Col)
			}
			if i == b.Row {
				x1 = v.colX(l, b.Col)
			}
			p.RRect(geom.Rc(v.gutter+x0, y, x1-x0, v.line), 2, paint.Solid(widget.Selection.Get(th)))
		}
		if r.Old >= 0 {
			v.number(p, face, size, r.Old+1, v.colW*6, y+lift, gut)
		}
		if r.New >= 0 {
			v.number(p, face, size, r.New+1, v.colW*12+8, y+lift, gut)
		}
		for _, s := range l.segs {
			s.run.Paint(p, geom.Pt(v.gutter+s.x, y+lift), inks[s.k])
		}
		if v.ctrl && v.hot.Row == i && v.hotWord[1] > v.hotWord[0] {
			x0, x1 := v.colX(l, v.hotWord[0]), v.colX(l, v.hotWord[1])
			p.RRect(geom.Rc(v.gutter+x0, y+lift+v.glyph-1, x1-x0, 1), 0, paint.Solid(widget.Accent.Get(th)))
		}
	}
	for k := range kids.All {
		k.Paint(p)
	}
	// The file's heading stays at the top.
	h := v.M.HeadOf(first)
	y := float32(0)
	if nx := v.top(h) - off; nx > 0 {
		y = nx
	}
	v.head(p, th, face, size, &v.M.Files[v.M.Rows[h].File], y, box.W, lift)
	if len(v.cache) > 1000 {
		for k, l := range v.cache {
			if l.seen+120 < v.frame {
				delete(v.cache, k)
			}
		}
	}
}

func (v *View) head(p *paint.Painter, th *theme.Live, face *text.Face, size float32, fl *File, y, w, lift float32) {
	p.RRect(geom.Rc(0, y, w, v.line), 0, paint.Solid(headFill.Get(th)))
	run := face.Shape(fl.Path+"  +"+strconv.Itoa(fl.Added)+" -"+strconv.Itoa(fl.Deleted), size)
	run.Paint(p, geom.Pt(12, y+lift), widget.Ink.Get(th))
}

func (v *View) number(p *paint.Painter, face *text.Face, size float32, n int32, right, y float32, c color.NRGBA) {
	run, ok := v.nums[n]
	if !ok {
		if len(v.nums) > 4000 {
			clear(v.nums)
		}
		run = face.Shape(strconv.Itoa(int(n)), size)
		v.nums[n] = run
	}
	run.Paint(p, geom.Pt(right-run.Advance, y), c)
}

func (v *View) colX(l *laid, col int) float32 {
	x := float32(0)
	for _, s := range l.segs {
		n := s.run.End
		if col <= n {
			return s.x + s.run.CaretX(col)
		}
		// tabs stand between segs: each is a rune
		col -= n
		x = s.x + s.run.Advance
	}
	return x
}

// RowText is row i's code.
func (v *View) RowText(i int) string {
	r := v.M.Rows[i]
	f := &v.M.Files[r.File]
	switch {
	case r.Op == Del:
		return f.Old.Line(int(r.Old))
	case r.New >= 0:
		return f.New.Line(int(r.New))
	}
	return ""
}

func (v *View) posAt(pt geom.Point) Pos {
	i := v.rowAt(pt.Y + v.scroll.Value())
	l, ok := v.cache[int32(i)]
	if !ok {
		return Pos{i, 0}
	}
	x := pt.X - v.gutter
	col := 0
	for _, s := range l.segs {
		if x < s.x+s.run.Advance {
			return Pos{i, col + s.run.Index(x-s.x)}
		}
		col += s.run.End
	}
	return Pos{i, col}
}

// Focusable implements gunim.Focusable.
func (v *View) Focusable() bool { return true }

func (v *View) ScrollTo(y float32) { v.scroll.Jump(max(0, min(y, v.end()))) }

// SelectedText is the selection.
func (v *View) SelectedText() string {
	a, b := v.anchor, v.car
	if b.Row < a.Row || b.Row == a.Row && b.Col < a.Col {
		a, b = b, a
	}
	var sb strings.Builder
	for i := a.Row; i <= b.Row; i++ {
		rs := []rune(v.RowText(i))
		s, e := 0, len(rs)
		if i == a.Row {
			s = min(a.Col, e)
		}
		if i == b.Row {
			e = min(b.Col, e)
		}
		if i > a.Row {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(rs[min(s, e):e]))
	}
	return sb.String()
}

// Handle implements gunim.Handler.
func (v *View) Handle(e input.Event, u *gunim.UI) bool {
	switch e := e.(type) {
	case input.Scroll:
		t := max(0, min(v.scroll.Target()-e.Delta.Y, v.end()))
		if t == v.scroll.Target() {
			return false
		}
		v.scroll.Animate(t, widget.CodeScroll.Get(u.Theme()))
	case input.PointerDown:
		v.anchor = v.posAt(e.Pos)
		v.car, v.held = v.anchor, true
	case input.PointerMove:
		at := v.posAt(e.Pos)
		if v.held {
			v.car = at
			break
		}
		ctrl := e.Mods.Has(input.ModControl)
		if at == v.hot && ctrl == v.ctrl {
			return false
		}
		v.hot, v.ctrl = at, ctrl
		rs := []rune(v.RowText(at.Row))
		s := min(at.Col, len(rs))
		w := func(r rune) bool {
			return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80
		}
		en := s
		for s > 0 && w(rs[s-1]) {
			s--
		}
		for en < len(rs) && w(rs[en]) {
			en++
		}
		v.hotWord = [2]int{s, en}
		if !ctrl {
			return false
		}
	case input.PointerUp:
		v.held = false
	case input.KeyPress:
		page := v.view.H - 2*v.line
		t := v.scroll.Target()
		switch e.Key {
		case input.KeyPageDown:
			t += page
		case input.KeyPageUp:
			t -= page
		case input.KeyEnd:
			t = v.end()
		case input.KeyHome:
			t = 0
		case input.KeyC:
			u.SetClipboard(v.SelectedText())
			return true
		default:
			return false
		}
		v.scroll.Animate(max(0, min(t, v.end())), widget.CodeScroll.Get(u.Theme()))
	default:
		return false
	}
	u.Invalidate()
	return true
}

// x
