package codeview

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/widget"
)

// Pos is a place in the rows. Col counts bytes of the row's line.
type Pos struct{ Row, Col int }

func (p Pos) before(q Pos) bool { return p.Row < q.Row || p.Row == q.Row && p.Col < q.Col }

// View shows the rows. It scrolls with the wheel and the keys, the pointer selects, and Ctrl+C copies. Lines that arrive
// or go take the ones under them along. The heading of the file in view stays at the top. Put it in a
// [widget.ScrollBars] for its bars.
type View struct {
	anim.Group
	// OnFold runs when a file's heading is clicked, OnTick when its tick is, and OnOpen when its Open is. Without OnOpen
	// the heading has none.
	OnFold, OnTick, OnOpen func(file int, u *gunim.UI) gunim.Intent
	// OnGap runs when the lines left out at a row are asked for. All is set with Shift or Ctrl held.
	OnGap func(row int, all bool, u *gunim.UI) gunim.Intent
	// OnComment, when set, puts a button by the line under the pointer, and runs as it is clicked, with the line
	// selected, or a selection that holds it.
	OnComment func(row int, u *gunim.UI) gunim.Intent
	// OnTalk runs when a row of a conversation is clicked.
	OnTalk func(row int, u *gunim.UI) gunim.Intent
	// OnName runs on a name that is clicked with Ctrl or Cmd held, or that the keys are on when Enter is pressed.
	OnName func(at Pos, u *gunim.UI) gunim.Intent
	// OnRest runs when the pointer has rested on a name for a moment. ShowCard shows the answer.
	OnRest func(at Pos, u *gunim.UI) gunim.Intent
	// OnFile runs when the reader comes to another file: as it comes to the top, or as the keys or a click go into it.
	OnFile func(file int, u *gunim.UI) gunim.Intent

	files  []File
	rows   []Row
	heads  []int32 // the rows that are headings
	lines  []pair  // the rows on each line of the view
	lineOf []int32 // the line each row is on
	seen   []cell  // those in sight, as last worked out
	split  bool    // what was and what is stand side by side
	widest int     // the most columns a line takes

	y, x                  *anim.Float
	slide, fade           *anim.Float // rows that were just let in: how far those after them are from their place, and how clear they are
	fresh, after          int         // the lines of the view let in are from fresh up to after
	apart                 *anim.Float // how far the right side has come in
	tint                  *anim.Float // how far the colours of files just coloured have come
	tinting               map[int32]bool
	moves                 anim.Moves
	view                  geom.Size
	line, glyph, col      float32 // a line's height, its letters' height, and a letter's width
	extra, digits, gutter float32 // what a heading takes over a line, the width of a number, and where the code starts
	theme                 [2]any  // the face and size the rows are laid out in

	laid  map[key]*line
	frame uint32
	nums  map[int32]text.Run

	anchor, caret Pos
	held          bool
	byLine        bool // whole lines are being selected, as by the line numbers
	left          bool // the keys are on the old side, where both have their line
	over          Pos  // under the pointer
	pointer       geom.Point
	inWindow      geom.Point // where the pointer stood as it was last seen to move
	inside        bool
	top           int         // the file last told of to OnFile, which is the current one
	lit           *anim.Float // how far the current file's heading has come to show that it is
	hint          *anim.Float // how far the comment button by the line under the pointer has come in
	margin        []string    // words before the numbers of a file shown by itself, by line
	marginIn      *anim.Float // how far they have come in

	card    card
	link    span // the name under the pointer while Ctrl is held
	resting span
	unrest  func() // stops the wait for the pointer to have rested
	want    int    // a row to come to once the view knows its size, or -1

	peek  *Peek // the declaration shown between the lines, or nil
	find  string
	hits  []hit
	hit   int
	glide bool // whether the first layout is past, so that changes move
}

// New makes an empty view.
func New() *View {
	v := &View{y: anim.NewFloat(0), x: anim.NewFloat(0), slide: anim.NewFloat(0), fade: anim.NewFloat(1), tint: anim.NewFloat(1), apart: anim.NewFloat(1),
		tinting: map[int32]bool{}, laid: map[key]*line{}, nums: map[int32]text.Run{}, over: Pos{-1, 0}, top: -1, hit: -1, want: -1}
	v.card.in, v.lit, v.hint, v.marginIn = anim.NewFloat(0), anim.NewFloat(1), anim.NewFloat(0), anim.NewFloat(0)
	v.Add(v.y, v.x, v.slide, v.fade, v.apart, v.tint, v.card.in, v.lit, v.hint, v.marginIn)
	return v
}

// Files and Rows are what the view shows.
func (v *View) Files() []File { return v.files }

// RowsShown are the rows the view shows.
func (v *View) RowsShown() []Row { return v.rows }

// Open shows one other file from its start, coming out of nothing, and goes to a row of it. The bytes from to to of that row's
// line are selected.
func (v *View) Open(f File, rows []Row, at Pos, length int, u *gunim.UI) {
	v.rows, v.want = nil, -1
	clear(v.laid)
	clear(v.tinting)
	v.x.Jump(0)
	v.drop(u)
	v.Set([]File{f}, rows, -1, u)
	v.Select(at, length, u)
	v.fresh, v.after = 0, len(v.lines)
	v.slide.Jump(0)
	v.fade.Jump(0)
	v.fade.Animate(1, widget.Settle.Get(u.Theme()))
}

// Select selects length bytes of a row and brings it into view, at once if the view is new.
func (v *View) Select(at Pos, length int, u *gunim.UI) {
	if at.Row < 0 || at.Row >= len(v.rows) {
		return
	}
	n := len(v.Line(at.Row))
	v.anchor = Pos{at.Row, min(at.Col, n)}
	v.caret = Pos{at.Row, min(at.Col+length, n)}
	if v.line == 0 || v.y.Value() == 0 && v.y.Target() == 0 {
		v.want = at.Row
	} else {
		v.reveal(at.Row, true, u)
	}
	u.Invalidate()
}

// plain is whether a file is shown by itself, with one column of line numbers instead of one for each side.
func (v *View) plain() bool { return len(v.files) == 1 && v.files[0].Plain }

// RowOf is the row a line of a file is on, or -1 if it isn't shown.
func (v *View) RowOf(file int, old bool, line int) int {
	from, to := v.fileRows(file)
	for i := from; i < to; i++ {
		if r := v.rows[i]; r.Op <= Del && (r.Op == Del) == old && (old && int(r.Old) == line || !old && int(r.New) == line) {
			return i
		}
	}
	return -1
}

// Set shows other files or other rows of the same files. What the reader looks at stays where it is: the row at the top,
// or the row keep if it is not negative.
// A declaration shown between the lines goes.
func (v *View) Set(files []File, rows []Row, keep int, u *gunim.UI) {
	v.forgetPeek()
	v.set(files, rows, v.split, keep, u)
}

func (v *View) set(files []File, rows []Row, split bool, keep int, u *gunim.UI) {
	was, high := v.rows, len(v.lines)
	if keep < 0 || keep >= len(was) {
		keep = v.rowAt(v.y.Value() + v.headH())
	}
	now, later := v.rowY(keep)-v.y.Value(), v.rowY(keep)-v.y.Target() // where it is in the view, and where a glide takes it
	if keep < len(was) && was[keep].Op == Head {
		now, later = max(0, now), max(0, later) // a heading is held at the top
	}
	v.files, v.rows = files, rows
	v.arrange(split)
	v.heads = v.heads[:0]
	v.widest = 0
	var most int32
	for i, r := range rows {
		most = max(most, r.Old, r.New)
		if r.Op == Head {
			v.heads = append(v.heads, int32(i))
		} else if r.Op <= Del {
			if s, n := v.side(r); s.Lines() > n && n >= 0 {
				v.widest = max(v.widest, v.width(s, n))
			}
		}
	}
	v.digits = float32(max(4, len(strconv.Itoa(int(most)+1))))
	v.anchor, v.caret = v.moved(was, v.anchor), v.moved(was, v.caret)
	v.over = Pos{-1, 0}
	v.drop(u)
	if len(was) == 0 || v.line == 0 {
		v.y.Jump(0)
		v.top = v.Current() // the first file is current from the start, as the one that has the screen does
		v.search(false, u)
		u.Invalidate()
		return
	}
	// Hold the row that was looked at still, and let what follows the change slide.
	start, end := 0, 0
	for start < min(len(was), len(rows)) && was[start] == rows[start] {
		start++
	}
	for end < min(len(was), len(rows))-start && was[len(was)-1-end] == rows[len(rows)-1-end] {
		end++
	}
	at := v.moved(was, Pos{keep, 0}).Row
	v.y.Jump(v.clampY(v.rowY(at) - now))
	if y := v.clampY(v.rowY(at) - later); y != v.y.Value() {
		v.y.Animate(y, widget.CodeScroll.Get(u.Theme()))
	}
	v.fresh, v.after = v.place(start), v.place(start)
	for i := start; i < len(rows)-end; i++ { // side by side, the last row need not be the lowest
		v.after = max(v.after, v.place(i)+1)
	}
	v.slide.Jump(0)
	if v.after > v.place(at) { // the change is under the row held
		grew := float32(len(v.lines)-high) * v.line
		v.slide.Jump(max(-v.view.H, min(v.view.H, -grew)))
		v.slide.Animate(0, widget.Reflow.Get(u.Theme()))
		v.fade.Jump(0)
		v.fade.Animate(1, widget.Settle.Get(u.Theme()))
	}
	v.search(false, u)
	v.noteTop(u)
	u.Invalidate()
}

// moved finds the place that p, in other rows of the same files, has now: the same line, or the heading of its file.
func (v *View) moved(was []Row, p Pos) Pos {
	if p.Row < 0 || p.Row >= len(was) {
		return Pos{}
	}
	r := was[p.Row]
	lo, hi := v.fileRows(int(r.File))
	for i := lo; i < hi; i++ {
		n := v.rows[i]
		if n.Op == r.Op && n.Old == r.Old && n.New == r.New || r.New >= 0 && r.Op != Del && n.New == r.New && n.Op <= Del ||
			n.Op == Gap && r.Op == Same && r.New >= n.New && r.New < n.New+n.N {
			return Pos{i, p.Col}
		}
	}
	return Pos{lo, 0}
}

// SetColours gives a file its colours.
func (v *View) SetColours(file int, was, now *Colours, u *gunim.UI) {
	if file < 0 || file >= len(v.files) {
		return
	}
	f := &v.files[file]
	if f.Old != nil {
		f.Old.colours = was
	}
	if f.New != nil {
		f.New.colours = now
	}
	seen := false
	for k := range v.laid {
		if int(k.file) == file {
			delete(v.laid, k)
			seen = true
		}
	}
	if seen {
		if !v.tint.Active() {
			clear(v.tinting)
			v.tint.Jump(0)
			v.tint.Animate(1, widget.Settle.Get(u.Theme()))
		}
		v.tinting[int32(file)] = true
		u.Invalidate()
	}
}

// side is the source a row's line is in, and the line.
func (v *View) side(r Row) (*Source, int) {
	if r.Op == Del {
		return v.files[r.File].Old, int(r.Old)
	}
	return v.files[r.File].New, int(r.New)
}

// Line is the code on a row, or nothing for a row that has none.
func (v *View) Line(i int) string {
	if i < 0 || i >= len(v.rows) || v.rows[i].Op > Del {
		return ""
	}
	s, n := v.side(v.rows[i])
	return s.Line(n)
}

// width guesses the columns a line takes, with its first tabs.
func (v *View) width(s *Source, n int) int {
	l := s.Line(n)
	w := min(len(l), longest)
	for i := 0; i < len(l) && l[i] == '\t'; i++ {
		w += tabs - 1
	}
	return w
}

// fileRows are the rows of a file: from its heading up to the next file's.
func (v *View) fileRows(file int) (from, to int) {
	k := sort.Search(len(v.heads), func(k int) bool { return int(v.rows[v.heads[k]].File) >= file })
	if k == len(v.heads) {
		return len(v.rows), len(v.rows)
	}
	if k+1 < len(v.heads) {
		return int(v.heads[k]), int(v.heads[k+1])
	}
	return int(v.heads[k]), len(v.rows)
}

// headsBefore is how many headings stand above row i.
func (v *View) headsBefore(i int) int {
	return sort.Search(len(v.heads), func(k int) bool { return int(v.heads[k]) >= i })
}

func (v *View) headH() float32 { return v.line + v.extra }

// height is the content's, with room for the last file's heading to come to the top, so that every file can be the one read.
func (v *View) height() float32 {
	h := v.lineY(len(v.lines)) + v.line
	if n := len(v.heads); n > 0 {
		h = max(h, v.rowY(int(v.heads[n-1]))+v.view.H)
	}
	return h
}

func (v *View) clampY(y float32) float32 { return max(0, min(y, v.height()-v.view.H)) }

func (v *View) clampX(x float32) float32 {
	_, w := v.half(false)
	return max(0, min(x, float32(v.widest+2)*v.col-(w-v.gutter)))
}

// Step implements [gunim.Animator].
func (v *View) Step(dt time.Duration) bool { return v.moves.Note(v.Group.Step(dt)) }

// Layout implements [gunim.Node].
func (v *View) Layout(c gunim.Constraints, f gunim.Frame, _ gunim.Children) geom.Size {
	th := f.Theme
	face, size := widget.MonoFont.Get(th), widget.CodeSize.Get(th)
	if now := [2]any{face, size}; now != v.theme {
		v.theme = now
		clear(v.laid)
		clear(v.nums)
		zero := face.Shape("0", size)
		v.glyph, v.col = zero.Height(), zero.Advance
		v.line = float32(math.Ceil(float64(v.glyph * widget.CodeLineHeight.Get(th))))
		v.extra = HeadRoom.Get(th)
	}
	v.setGutter()
	v.view = c.Max
	if v.want >= 0 {
		v.y.Jump(v.clampY(v.rowY(v.want) - v.view.H/3))
		v.want = -1
	}
	if y := v.clampY(v.y.Target()); y != v.y.Target() {
		v.y.Jump(y)
	}
	if x := v.clampX(v.x.Target()); x != v.x.Target() {
		v.x.Jump(x)
	}
	v.glide = true
	return c.Max
}

// marginCols is how many letters wide the words before the numbers are.
const marginCols = 36

// setGutter works out where the code starts.
func (v *View) setGutter() {
	if v.gutter = 2*v.digits*v.col + 4*v.col; v.plain() || v.split {
		v.gutter = v.digits*v.col + 4*v.col
	}
	if v.plain() {
		v.gutter += marginCols * v.col * v.marginIn.Value()
	}
}

// SetMargin shows words before the line numbers of a file shown by itself, one for each line from 0, "" for none, as
// who last changed it. Nil takes them away. They slide in and out.
func (v *View) SetMargin(words []string, u *gunim.UI) {
	to := float32(0)
	if words != nil {
		v.margin, to = words, 1
	}
	if u == nil || !v.glide {
		v.marginIn.Jump(to)
	} else {
		v.marginIn.Animate(to, widget.Reflow.Get(u.Theme()))
	}
	u.Invalidate()
}

// Margin reports whether words stand before the numbers, or are on their way.
func (v *View) Margin() bool { return v.marginIn.Target() > 0 }

// ScrollSpan implements [widget.BarView].
func (v *View) ScrollSpan() widget.ScrollSpan {
	at := geom.Pt(v.x.Value(), v.y.Value())
	_, w := v.half(false)
	return widget.ScrollSpan{
		Window:  geom.Rect{Max: v.view.Point()},
		Content: geom.Sz(max(v.view.W, v.view.W-w+v.gutter+float32(v.widest+2)*v.col), max(v.view.H, v.height())),
		At:      at, Ahead: geom.Pt(v.x.Target(), v.y.Target()).Sub(at),
	}
}

// ScrollBarTo implements [widget.BarView].
func (v *View) ScrollBarTo(axis widget.Axis, to float32, m anim.Motion, u *gunim.UI) {
	at, to := v.y, v.clampY(to)
	if axis == widget.Horizontal {
		at, to = v.x, v.clampX(to)
	}
	if m == nil {
		at.Jump(to)
	} else {
		at.Animate(to, m)
	}
	v.noteTop(u)
	u.Invalidate()
}

// scrollTo glides to y. From far away it starts two screens short, so that nothing in between is laid out.
func (v *View) scrollTo(y float32, u *gunim.UI) {
	y = v.clampY(y)
	defer v.noteTop(u)
	if !v.glide {
		v.y.Jump(y)
		return
	}
	if far := 2 * v.view.H; v.y.Value() < y-far {
		v.y.Jump(y - far)
	} else if v.y.Value() > y+far {
		v.y.Jump(y + far)
	}
	v.y.Animate(y, widget.CodeScroll.Get(u.Theme()))
	u.Invalidate()
}

// ShowFile brings a file's heading to the top, and its first change under the keys.
func (v *View) ShowFile(file int, u *gunim.UI) {
	from, to := v.fileRows(file)
	if from == to {
		return
	}
	v.caret = Pos{from, 0}
	for i := from; i < to; i++ {
		if op := v.rows[i].Op; op == Add || op == Del {
			v.caret.Row = i
			break
		}
	}
	v.anchor = v.caret
	v.scrollTo(v.rowY(from), u)
}

// Current is the file the reader is in: the caret's where it is in sight, and else that of the first line in sight, or -1.
func (v *View) Current() int {
	if len(v.rows) == 0 {
		return -1
	}
	return int(v.rows[v.Reading().Row].File)
}

// Caret is where the keys are.
func (v *View) Caret() Pos { return v.caret }

// Reading is the place the reader is at: the caret where it is in sight, and else the first line that is.
func (v *View) Reading() Pos {
	if v.inSight(v.caret.Row) {
		return v.Here()
	}
	return v.firstInSight()
}

// inSight reports whether a row will be in sight once the view has come to rest. Before it has a size everything is.
func (v *View) inSight(i int) bool {
	y := v.rowY(i)
	return v.line == 0 || y >= v.rowY(v.firstInSight().Row) && y <= v.y.Target()+v.view.H
}

func (v *View) firstInSight() Pos { return Pos{v.restAt(v.y.Target() + v.headH()), 0} }

// NextChange moves to the first line of the next run of changed lines, or of the one before. It reports whether there is
// one.
func (v *View) NextChange(forward bool, u *gunim.UI) bool {
	is := func(i int) bool { return i >= 0 && i < len(v.rows) && (v.rows[i].Op == Add || v.rows[i].Op == Del) }
	start := func(i int) bool { return is(i) && !is(i-1) }
	step := 1
	if !forward {
		step = -1
	}
	for i := v.caret.Row + step; i >= 0 && i < len(v.rows); i += step {
		if start(i) {
			v.caret = Pos{i, 0}
			v.anchor = v.caret
			v.reveal(i, true, u)
			return true
		}
	}
	return false
}

// reveal scrolls a row into view: near the top third if it was out of sight and far is set, else just inside.
func (v *View) reveal(i int, far bool, u *gunim.UI) {
	y, top, h := v.rowY(i), v.y.Target(), v.headH()
	switch room := 2 * v.line; {
	case y-room < top+h:
		if far {
			v.scrollTo(y-v.view.H/3, u)
		} else {
			v.scrollTo(y-h-room, u)
		}
	case y+v.line+room > top+v.view.H:
		if far {
			v.scrollTo(y-v.view.H/3, u)
		} else {
			v.scrollTo(y+v.line+room-v.view.H, u)
		}
	}
	u.Invalidate()
}

// Selected is the lines selected, or the line the keys are on, or the first in sight if that one isn't: the file, whether the lines are of its old side, and the
// first and the last from 0. The new side wins where both are selected.
func (v *View) Selected() (file int, old bool, first, last int, ok bool) {
	a, b := v.ordered()
	if a == b {
		a = v.Here()
		b = a
	}
	if b.Row >= len(v.rows) {
		return 0, false, 0, 0, false
	}
	if b.Row > a.Row && b.Col == 0 && !v.byLine {
		b.Row-- // nothing of the last line is selected
	}
	// Of lines that only the old side has, or that stand on the left round a change, the old numbers count.
	old = true
	for _, r := range v.rows[a.Row : b.Row+1] {
		old = old && (r.Op > Del || r.Op == Del)
	}
	if v.onLeft() {
		for _, r := range v.rows[a.Row : b.Row+1] {
			old = old || r.Op == Add || r.Op == Del
		}
	}
	file, first = -1, -1
	for _, r := range v.rows[a.Row : b.Row+1] {
		if !v.picks(r) || file >= 0 && int(r.File) != file || !old && r.Op == Del {
			continue
		}
		file = int(r.File)
		last = int(r.New)
		if old {
			last = int(r.Old)
		}
		if first < 0 {
			first = last
		}
	}
	return file, old, first, last, file >= 0
}

// Access implements [gunim.Accessible].
func (v *View) Access() access.Info {
	return access.Info{Role: access.RoleList, Name: "Code", Value: v.Line(v.caret.Row)}
}

// Cursor implements [gunim.CursorShaper].
func (v *View) Cursor(p geom.Point) input.Cursor {
	if i, ok := v.hitRow(p); ok && (v.rows[i].Op == Head && !v.files[v.rows[i].File].Plain || v.rows[i].Op == Gap || v.rows[i].Op == Declared || v.rows[i].Op == Talk && v.OnTalk != nil || v.link.in(v.posAt(p, v.leftAt(p.X)))) {
		return input.CursorHand
	}
	return input.CursorText
}

// Focusable implements [gunim.Focusable].
func (v *View) Focusable() bool { return true }
