package codeview

import (
	"sort"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// hitRow is the row drawn at p, with the heading held at the top before what passes under it. Side by side there may be none.
func (v *View) hitRow(p geom.Point) (int, bool) {
	if len(v.rows) == 0 || p.Y < 0 || p.Y >= v.view.H {
		return 0, false
	}
	if first := v.rowAt(v.y.Value()); p.Y < v.headH() {
		from, to := v.fileRows(int(v.rows[first].File))
		if to >= len(v.rows) || p.Y < v.drawnY(to)-v.y.Value() {
			return from, true
		}
	}
	i := v.lines[v.lineAt(p.Y+v.y.Value())].on(v.leftAt(p.X))
	return i, i >= 0 && p.Y+v.y.Value() < v.drawnY(len(v.rows))
}

// Menu is what a right click at p, in the view's space, is on: a row, and whether it is in the gutter, where the line
// numbers and blame show. Off the selection, the cursor goes there first, as the menu acts on what is selected.
func (v *View) Menu(p geom.Point, u *gunim.UI) (row int, gutter, ok bool) {
	i, ok := v.hitRow(p)
	if !ok {
		return 0, false, false
	}
	if v.rows[i].Op > Del {
		return i, false, true
	}
	left := v.leftAt(p.X)
	start, _ := v.room(i, left)
	gutter = p.X < start+v.gutter
	if a, b := v.ordered(); a == b || i < a.Row || i > b.Row {
		v.left = left
		at := v.posAt(p, left)
		v.anchor, v.caret, v.byLine = at, at, gutter
		if gutter {
			v.anchor, v.caret = Pos{i, 0}, Pos{i, len(v.Line(i))}
		}
		u.Invalidate()
	}
	return i, gutter, true
}

// ordered is the ends of the selection, the first one first.
func (v *View) ordered() (a, b Pos) {
	if v.caret.before(v.anchor) {
		return v.caret, v.anchor
	}
	return v.anchor, v.caret
}

// SelectedText is the code selected, without what went when the selection holds both sides, as that text never existed.
func (v *View) SelectedText() string {
	a, b := v.ordered()
	if a == b || b.Row >= len(v.rows) {
		return ""
	}
	came := false
	for i := a.Row; i <= b.Row; i++ {
		came = came || v.rows[i].Op == Add || v.rows[i].Op == Same
	}
	var lines []string
	for i := a.Row; i <= b.Row; i++ {
		if r := v.rows[i]; !v.picks(r) || r.Op == Del && came && !v.split {
			continue
		}
		l := v.Line(i)
		from, to := 0, len(l)
		if i == a.Row {
			from = min(a.Col, to)
		}
		if i == b.Row {
			to = min(b.Col, to)
		}
		lines = append(lines, l[min(from, to):to])
	}
	return strings.Join(lines, "\n")
}

// word is the word at byte col of a line.
func word(l string, col int) (from, to int) {
	from, to = min(col, len(l)), min(col, len(l))
	for from > 0 && wordByte(l[from-1]) {
		from--
	}
	for to < len(l) && wordByte(l[to]) {
		to++
	}
	return from, to
}

func run[T any](v *View, fn func(T, *gunim.UI) gunim.Intent, at T, u *gunim.UI) {
	if fn == nil {
		return
	}
	if in := fn(at, u); in != nil {
		u.Send(v, in)
	}
}

// DragHeld implements [gunim.DragHolder].
func (v *View) DragHeld() bool { return v.held }

// EdgeScroll implements [gunim.EdgeScroller]: a selection held near an edge scrolls.
func (v *View) EdgeScroll(p geom.Point, dt time.Duration, u *gunim.UI) geom.Point {
	speed := gunim.EdgeSpeed(p.Y, v.headH(), v.view.H)
	if !v.held || speed == 0 {
		return geom.Point{}
	}
	from := v.y.Value()
	to := v.clampY(from + speed*float32(min(dt, 50*time.Millisecond).Seconds()))
	if to == from {
		return geom.Point{}
	}
	v.y.Jump(to)
	v.noteTop(u)
	u.Invalidate()
	return geom.Pt(0, from-to)
}

// noteTop tells when the reader has come to another file, as it scrolled to the top or the keys went there.
func (v *View) noteTop(u *gunim.UI) {
	if now := v.Current(); now != v.top && now >= 0 {
		v.top = now
		if v.lit.Jump(1); u != nil && v.glide {
			v.lit.Jump(0)
			v.lit.Animate(1, widget.Settle.Get(u.Theme()))
		}
		run(v, v.OnFile, now, u)
	}
}

// Handle implements [gunim.Handler].
func (v *View) Handle(e input.Event, u *gunim.UI) bool {
	if len(v.rows) == 0 {
		return false
	}
	switch e := e.(type) {
	case input.Scroll:
		d := e.Delta
		if e.Mods.Has(input.ModShift) && d.X == 0 {
			d = geom.Pt(d.Y, 0)
		}
		y, x := v.clampY(v.y.Target()-d.Y), v.clampX(v.x.Target()-d.X)
		if y == v.y.Target() && x == v.x.Target() {
			return false
		}
		m := widget.CodeScroll.Get(u.Theme())
		v.y.Animate(y, m)
		v.x.Animate(x, m)
		v.noteTop(u)
		v.drop(u)
	case input.PointerDown:
		v.drop(u)
		defer v.noteTop(u)
		return v.press(e, u)
	case input.PointerMove:
		at, ok := u.Convert(e.Pos, v, u.Root()) // in the window, as the view may slide under a pointer that stands still
		by := at.Sub(v.inWindow)
		moved := v.inside && ok && max(by.X, -by.X, by.Y, -by.Y) > 0.5
		if moved || !v.inside {
			v.inWindow = at
		}
		v.pointer, v.inside = e.Pos, true
		v.look(e.Mods, moved, u)
		i, ok := v.hitRow(e.Pos)
		if !ok {
			i = -1
		}
		side := 0 // which side of a line both have: what the comment button stands by
		if v.leftAt(e.Pos.X) {
			side = 1
		}
		if v.held {
			v.stretch(v.posAt(e.Pos, v.onLeft()))
		} else if (Pos{i, side}) == v.over {
			return false
		}
		v.over = Pos{i, side}
		v.hint.Jump(0)
		v.hint.Animate(1, widget.Settle.Get(u.Theme()))
	case input.PointerEnter:
		v.inside = false // until it has said where it is: the view may have been away with the pointer still in it
		return false
	case input.PointerLeave:
		v.inside = false
		v.link = span{}
		v.drop(u)
	case input.PointerUp:
		v.held = false
	case input.KeyPress:
		if e.Key == input.KeyLeftControl || e.Key == input.KeyRightControl || e.Key == input.KeyLeftSuper || e.Key == input.KeyRightSuper {
			v.look(input.ModControl, false, u)
			u.Invalidate()
			return false
		}
		v.drop(u)
		defer v.noteTop(u)
		return v.key(e, u)
	case input.KeyRelease:
		v.link = span{}
		u.Invalidate()
		return false
	default:
		return false
	}
	u.Invalidate()
	return true
}

func (v *View) press(e input.PointerDown, u *gunim.UI) bool {
	i, ok := v.hitRow(e.Pos)
	if !ok || e.Button != input.ButtonPrimary {
		return false
	}
	switch r := v.rows[i]; r.Op {
	case Head:
		if v.files[r.File].Plain {
			return true
		}
		if e.Pos.X >= v.view.W-v.tickW() {
			run(v, v.OnTick, int(r.File), u)
		} else if e.Pos.X >= v.view.W-v.tickW()-v.openW() {
			run(v, v.OnOpen, int(r.File), u)
		} else {
			run(v, v.OnFold, int(r.File), u)
		}
		return true
	case Declared:
		v.pressPeek(i, u)
		return true
	case Gap:
		run(v, func(i int, u *gunim.UI) gunim.Intent {
			if v.OnGap == nil {
				return nil
			}
			return v.OnGap(i, e.Mods.Has(input.ModShift) || e.Mods.Has(input.ModControl), u)
		}, i, u)
		return true
	}
	if v.rows[i].Op == Talk && v.OnTalk != nil {
		v.caret = Pos{i, 0}
		v.anchor = v.caret
		run(v, v.OnTalk, i, u)
		return true
	}
	// The comment button, where it shows. A Shift+click there still stretches the selection.
	if bx, _ := v.room(i, v.leftAt(e.Pos.X)); v.OnComment != nil && v.rows[i].Op <= Del && v.over.Row == i && !e.Mods.Has(input.ModShift) &&
		e.Pos.X >= bx+v.col/2 && e.Pos.X < bx+v.col/2+v.addW() {
		v.left = v.leftAt(e.Pos.X)
		if a, b := v.ordered(); a == b || i < a.Row || i > b.Row { // a selection that holds the line is what is commented on
			v.anchor, v.caret = Pos{i, 0}, Pos{i, len(v.Line(i))}
		}
		run(v, v.OnComment, i, u)
		return true
	}
	left := v.leftAt(e.Pos.X)
	if e.Mods.Has(input.ModShift) {
		left = v.onLeft()
	}
	v.left = left
	at := v.posAt(e.Pos, left)
	line := v.Line(at.Row)
	start, _ := v.room(at.Row, left)
	v.byLine = e.Pos.X < start+v.gutter || e.Clicks >= 3
	switch {
	case v.OnName != nil && v.nameAt(e.Pos).row >= 0 && (e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModSuper)):
		v.anchor, v.caret = at, at
		v.link = span{}
		run(v, v.OnName, at, u)
		u.Invalidate()
		return true
	case v.byLine:
		if !e.Mods.Has(input.ModShift) {
			v.anchor = at
		}
		v.stretch(at)
	case e.Clicks == 2:
		from, to := word(line, at.Col)
		v.anchor, v.caret = Pos{at.Row, from}, Pos{at.Row, to}
	default:
		if v.caret = at; !e.Mods.Has(input.ModShift) {
			v.anchor = at
		}
	}
	v.held = true
	u.Invalidate()
	return true
}

// stretch has the selection reach a place. By the line, it takes all of the first line and the last, whichever way it goes.
func (v *View) stretch(to Pos) {
	if v.caret = to; !v.byLine {
		return
	}
	if to.Row < v.anchor.Row {
		v.anchor.Col, v.caret.Col = len(v.Line(v.anchor.Row)), 0
	} else {
		v.anchor.Col, v.caret.Col = 0, len(v.Line(to.Row))
	}
}

func (v *View) key(e input.KeyPress, u *gunim.UI) bool {
	if e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModSuper) {
		if s := v.SelectedText(); e.Key == input.KeyC && s != "" {
			u.SetClipboard(s)
			return true
		}
		return false
	}
	if e.Mods.Has(input.ModAlt) {
		return false
	}
	page := v.view.H - v.headH() - 2*v.line
	v.byLine = false
	move := func(by int) {
		more, i := e.Mods.Has(input.ModShift), -1
		for l := v.place(v.caret.Row) + by; i < 0 || v.rows[i].Op == Head || v.rows[i].Op == Declared; l += by {
			if l < 0 || l >= len(v.lines) {
				return
			}
			if i = v.lines[l].on(v.onLeft()); i < 0 && !more { // that side has nothing here, so the other is read on
				i = v.lines[l].on(!v.onLeft())
			}
		}
		v.caret = Pos{i, min(v.caret.Col, len(v.Line(i)))}
		if !more {
			v.anchor = v.caret
		}
		v.reveal(i, false, u)
	}
	switch e.Key {
	case input.KeyDown:
		move(1)
	case input.KeyUp:
		move(-1)
	case input.KeyLeft, input.KeyRight:
		if !v.split {
			return false
		}
		v.across(e.Key == input.KeyLeft)
	case input.KeyPageDown:
		v.scrollTo(v.y.Target()+page, u)
	case input.KeyPageUp:
		v.scrollTo(v.y.Target()-page, u)
	case input.KeySpace:
		if e.Mods.Has(input.ModShift) {
			page = -page
		}
		v.scrollTo(v.y.Target()+page, u)
	case input.KeyHome:
		v.scrollTo(0, u)
	case input.KeyEnd:
		v.scrollTo(v.height(), u)
	case input.KeyEscape:
		if v.peek == nil {
			return false
		}
		v.endPeek(u)
	case input.KeyEnter:
		if v.caret.Row < len(v.rows) && v.rows[v.caret.Row].Op == Gap && v.OnGap != nil {
			if in := v.OnGap(v.caret.Row, e.Mods.Has(input.ModShift), u); in != nil {
				u.Send(v, in)
			}
			return true
		}
		if v.OnName != nil {
			run(v, v.OnName, v.Here(), u)
			return true
		}
		return false
	default:
		return false
	}
	u.Invalidate()
	return true
}

// hit is a place the words looked for were found at, in bytes of the row's line.
type hit struct{ row, from, to int }

// hitsFrom is the first hit at row i or after it.
func (v *View) hitsFrom(i int) int {
	return sort.Search(len(v.hits), func(k int) bool { return v.hits[k].row >= i })
}

// Find marks every place in the lines shown that holds words, and goes to the first one after the top. Upper and lower
// case count only where words has an upper case letter. It returns how many there are.
func (v *View) Find(words string, u *gunim.UI) int {
	v.find = words
	v.search(true, u)
	return len(v.hits)
}

func (v *View) search(move bool, u *gunim.UI) {
	v.hits, v.hit = v.hits[:0], -1
	if v.find == "" {
		u.Invalidate()
		return
	}
	exact := strings.ToLower(v.find) != v.find
	for i, r := range v.rows {
		if r.Op > Del {
			continue
		}
		l := v.Line(i)
		for at := 0; ; {
			n := index(l[at:], v.find, exact)
			if n < 0 {
				break
			}
			v.hits = append(v.hits, hit{i, at + n, at + n + len(v.find)})
			at += n + len(v.find)
		}
	}
	if k := v.hitsFrom(v.restAt(v.y.Target() + v.headH())); move && len(v.hits) > 0 {
		v.goTo(k%len(v.hits), u)
	}
	u.Invalidate()
}

// FindNext goes to the next place found, or the one before, round the end. It returns which it is, from 1, of how many.
func (v *View) FindNext(forward bool, u *gunim.UI) (at, of int) {
	n := len(v.hits)
	if n == 0 {
		return 0, 0
	}
	switch {
	case v.hit < 0:
		v.goTo(v.hitsFrom(v.restAt(v.y.Target()+v.headH()))%n, u)
	case forward:
		v.goTo((v.hit+1)%n, u)
	default:
		v.goTo((v.hit+n-1)%n, u)
	}
	return v.hit + 1, n
}

// Found is which place is shown, from 1, of how many.
func (v *View) Found() (at, of int) { return v.hit + 1, len(v.hits) }

func (v *View) goTo(k int, u *gunim.UI) {
	v.hit = k
	h := v.hits[k]
	v.caret = Pos{h.row, h.from}
	v.anchor = v.caret
	v.reveal(h.row, true, u)
}

// index finds words in l. Unless exact, the letters a to z match in either case. words is then in lower case.
func index(l, words string, exact bool) int {
	if exact {
		return strings.Index(l, words)
	}
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		return c
	}
next:
	for i := 0; i+len(words) <= len(l); i++ {
		for k := range len(words) {
			if lower(l[i+k]) != words[k] {
				continue next
			}
		}
		return i
	}
	return -1
}
