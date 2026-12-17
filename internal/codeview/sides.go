package codeview

import (
	"sort"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"
)

// pair is the rows on one line of the view: what was there before the change and what is there now, with -1 for none. A row
// that is on both sides, or takes the whole line, is both.
type pair struct{ was, now int32 }

func (l pair) on(left bool) int {
	if left {
		return int(l.was)
	}
	return int(l.now)
}

// arrange puts the rows on lines. Side by side, the lines that went stand beside those that came in their place, and a file
// that has one side only takes all the room.
func (v *View) arrange(split bool) {
	v.split = split
	v.lines, v.lineOf = v.lines[:0], append(v.lineOf[:0], make([]int32, len(v.rows))...)
	put := func(was, now int) {
		for _, i := range [2]int{was, now} {
			if i >= 0 {
				v.lineOf[i] = int32(len(v.lines))
			}
		}
		v.lines = append(v.lines, pair{int32(was), int32(now)})
	}
	end := func(i int, op Op) int { // of a run of lines that went or came, with what was said about each
		for i < len(v.rows) && (v.rows[i].Op == op || (v.rows[i].Op == Talk || v.rows[i].Op == Declared) && (v.rows[i].New < 0) == (op == Del)) {
			i++
		}
		return i
	}
	for i := 0; i < len(v.rows); {
		r := v.rows[i]
		if !split || r.Op != Add && r.Op != Del || v.files[r.File].Old.Lines() == 0 || v.files[r.File].New.Lines() == 0 {
			put(i, i)
			i++
			continue
		}
		gone := end(i, Del)
		came := end(gone, Add)
		for was, now := i, gone; was < gone || now < came; {
			a, b := -1, -1
			if was < gone {
				a, was = was, was+1
			}
			if now < came {
				b, now = now, now+1
			}
			put(a, b)
			for ; was < gone && v.rows[was].Op > Del; was++ {
				put(was, was)
			}
			for ; now < came && v.rows[now].Op > Del; now++ {
				put(now, now)
			}
		}
		i = came
	}
}

// Split reports whether what was and what is stand side by side.
func (v *View) Split() bool { return v.split }

// SetSplit puts what was and what is side by side, or under each other. The line being read stays where it is.
func (v *View) SetSplit(on bool, u *gunim.UI) {
	if on == v.split {
		return
	}
	keep := -1
	if len(v.rows) > 0 && v.line > 0 {
		keep = v.Reading().Row
	}
	v.apart.Jump(0)
	v.set(v.files, v.rows, on, keep, u)
	if v.line == 0 {
		v.apart.Jump(1)
		return
	}
	v.apart.Animate(1, widget.Reflow.Get(u.Theme()))
	v.fresh, v.after = 0, len(v.lines)
	v.slide.Jump(0)
	v.fade.Jump(0)
	v.fade.Animate(1, widget.Settle.Get(u.Theme()))
}

// half is where a side of the view starts, and how wide it is. The right one comes in from the edge.
func (v *View) half(left bool) (x, w float32) {
	if !v.split {
		return 0, v.view.W
	}
	w = float32(int(v.view.W / 2))
	if mid := v.view.W - w*v.apart.Value(); !left {
		return mid, v.view.W - w
	}
	return 0, v.view.W - w*v.apart.Value()
}

// room is where row i is drawn on a side, and how wide it is.
func (v *View) room(i int, left bool) (x, w float32) {
	if v.whole(i) {
		return 0, v.view.W
	}
	return v.half(left)
}

// whole reports whether a row takes all of its line.
func (v *View) whole(i int) bool {
	l := v.lines[v.lineOf[i]]
	return !v.split || l.was == l.now && v.rows[i].Op != Same
}

// leftAt reports whether the old side is at x.
func (v *View) leftAt(x float32) bool {
	mid, _ := v.half(false)
	return v.split && x < mid
}

// onLeft reports whether what is selected is of the old side. The line it starts on tells, and on a line that both sides
// have, where the pointer or the keys were.
func (v *View) onLeft() bool {
	if i := v.anchor.Row; v.split && i < len(v.rows) && v.rows[i].Op <= Del && v.rows[i].Op != Same {
		return v.rows[i].Op == Del
	}
	return v.split && v.left
}

// picks reports whether a selection that passes a row takes it: side by side, one side is selected at a time.
func (v *View) picks(r Row) bool {
	if r.Op > Del {
		return false
	}
	return !v.split || r.Op == Same || (r.Op == Del) == v.onLeft()
}

// across moves the keys to the other side of their line.
func (v *View) across(left bool) {
	v.left = left
	if i := v.caret.Row; i < len(v.rows) {
		if to := v.lines[v.lineOf[i]].on(left); to >= 0 {
			v.caret = Pos{to, min(v.caret.Col, len(v.Line(to)))}
		}
	}
	v.anchor = v.caret
}

// first is the first row of a line.
func (l pair) first() int {
	if l.was >= 0 {
		return int(l.was)
	}
	return int(l.now)
}

// lineY is where a line starts in the content, once everything is in its place.
func (v *View) lineY(l int) float32 {
	i := len(v.rows)
	if l < len(v.lines) {
		i = v.lines[l].first()
	}
	return float32(l)*v.line + float32(v.headsBefore(i))*v.extra
}

// drawnLine is where a line is drawn now.
func (v *View) drawnLine(l int) float32 {
	y := v.lineY(l)
	if l >= v.after {
		y += v.slide.Value()
	}
	return y
}

// place is the line a row is on.
func (v *View) place(i int) int {
	if i >= len(v.rows) {
		return len(v.lines)
	}
	return int(v.lineOf[i])
}

// rowY is where row i starts in the content, once everything is in its place, and drawnY where it is drawn now.
func (v *View) rowY(i int) float32   { return v.lineY(v.place(i)) }
func (v *View) drawnY(i int) float32 { return v.drawnLine(v.place(i)) }

// lineAt is the line drawn at y in the content.
func (v *View) lineAt(y float32) int {
	return max(0, sort.Search(len(v.lines), func(l int) bool { return v.drawnLine(l) > y })-1)
}

// rowAt is the first row drawn at y in the content.
func (v *View) rowAt(y float32) int {
	if len(v.lines) == 0 {
		return 0
	}
	return v.lines[v.lineAt(y)].first()
}

// restAt is the first row that will be at y in the content, once everything is in its place.
func (v *View) restAt(y float32) int {
	if len(v.lines) == 0 {
		return 0
	}
	return v.lines[max(0, sort.Search(len(v.lines), func(l int) bool { return v.lineY(l) > y })-1)].first()
}

// cell is a row as it is drawn on one side. Row -1 is a side with nothing to show.
type cell struct {
	row  int
	left bool
	y    float32
}

// cells are the rows in sight.
func (v *View) cells(off float32) []cell {
	v.seen = v.seen[:0]
	for l := v.lineAt(off); l < len(v.lines); l++ {
		y := v.drawnLine(l) - off
		if y >= v.view.H {
			break
		}
		if r := v.lines[l]; !v.whole(r.first()) {
			v.seen = append(v.seen, cell{int(r.was), true, y}, cell{int(r.now), false, y})
		} else {
			v.seen = append(v.seen, cell{int(r.now), false, y})
		}
	}
	return v.seen
}

// posAt is the place in the code at p, on the side given. Where that side has nothing, it is the end of the line above.
func (v *View) posAt(p geom.Point, left bool) Pos {
	l := v.lineAt(p.Y + v.y.Value())
	i := v.lines[l].on(left)
	if i < 0 {
		for ; i < 0; l-- {
			i = v.lines[l].on(left)
		}
		return Pos{i, len(v.Line(i))}
	}
	r := v.rows[i]
	if r.Op > Del {
		return Pos{i, 0}
	}
	s, n := v.side(r)
	laid, ok := v.laid[key{r.File, int32(n), r.Op == Del}]
	if !ok {
		return Pos{i, 0}
	}
	return Pos{i, min(v.colAt(laid, p.X-v.codeX(i, left)), len(s.Line(n)))}
}

// codeX is where the code of row i starts on a side, scrolled sideways as it is.
func (v *View) codeX(i int, left bool) float32 {
	x, _ := v.room(i, left)
	return x + v.gutter - v.x.Value()
}
