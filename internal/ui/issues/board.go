package issues

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// laneWide is how wide a lane is.
const laneWide = 300

// held is u while n is in the tree, and nil while it isn't, for what may only be put into a node in the tree.
func held(n gunim.Node, u *gunim.UI) *gunim.UI {
	if u.Holds(n) {
		return u
	}
	return nil
}

// strip lays the lanes side by side, and scrolls sideways: by a sideways wheel, Shift and the wheel, its bar, or a
// card held near its edge.
type strip struct {
	anim.Group
	kids  []gunim.Node // the lanes, in order
	at    *anim.Float  // how far it is scrolled
	wide  float32      // all the lanes, at the last layout
	box   geom.Size
	lanes map[string]*lane
	stay  string // the lane to keep in sight as the strip gets narrower, until the user scrolls
	swipe swipe
}

// swipeGap is how long the wheel rests before its next turn starts a new swipe.
const swipeGap = 250 * time.Millisecond

// swipe follows the wheel through a swipe, a run of turns each within swipeGap of the last. Two fingers on a
// touchpad never move quite straight, and on Windows and X11 each turn is up and down or sideways alone, never both:
// taken one turn at a time, a sideways swipe's drift scrolls the cards in a lane, and its first turn says nothing of
// the rest.
type swipe struct {
	last input.Scroll // the turn last taken in, which the lane and then the strip both ask about, each where it is
	x, y float32      // how far the swipe has gone sideways and up and down
}

// across reports whether a turn of the wheel scrolls the lanes, rather than the cards in one: with Shift held, or
// when the swipe it is part of has gone further sideways than up and down so far. A turn with no time is a swipe of
// its own.
func (s *strip) across(w input.Scroll) bool {
	if w.Mods&input.ModShift != 0 {
		return true
	}
	sw := &s.swipe
	if w.Pos = sw.last.Pos; w != sw.last {
		if w.Time.IsZero() || w.Time.Before(sw.last.Time) || w.Time.Sub(sw.last.Time) > swipeGap {
			sw.x, sw.y = 0, 0
		}
		sw.last = w
		sw.x += abs(w.Delta.X)
		sw.y += abs(w.Delta.Y)
	}
	return sw.x > sw.y
}

func abs(f float32) float32 { return max(f, -f) }

func newStrip() *strip {
	s := &strip{at: anim.NewFloat(0), lanes: map[string]*lane{}}
	s.Add(s.at)
	return s
}

// Children implements [gunim.Composite]: read as the strip comes into the tree.
func (s *strip) Children() []gunim.Node { return s.kids }

// set shows the lanes, keeping those it has.
func (s *strip) set(sc *Screen, all []issues.Lane, u *gunim.UI) {
	u = held(s, u)
	keep := map[string]bool{}
	s.kids = s.kids[:0]
	for i, l := range all {
		keep[l.Key] = true
		ln := s.lanes[l.Key]
		if ln == nil {
			ln = newLane(sc, l.Key)
			s.lanes[l.Key] = ln
		}
		s.kids = append(s.kids, ln)
		if u != nil {
			u.InsertAt(s, i, ln)
		}
		ln.set(l, u)
	}
	for k, ln := range s.lanes {
		if !keep[k] {
			delete(s.lanes, k)
			if u != nil {
				u.Remove(ln)
			}
		}
	}
}

// Layout implements [gunim.Node].
func (s *strip) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	const gap = 12
	s.box = c.Max
	x := float32(0)
	for k := range kids.All {
		if x > 0 {
			x += gap
		}
		k.Layout(gunim.Tight(geom.Sz(laneWide, c.Max.H)))
		k.Place(geom.Pt(x-s.at.Value(), 0))
		x += laneWide
	}
	s.wide = x
	v := s.at.Value()
	if i := slices.IndexFunc(s.kids, func(k gunim.Node) bool { return k == gunim.Node(s.lanes[s.stay]) }); s.stay != "" && i >= 0 {
		left := float32(i) * (laneWide + gap)
		v = min(max(v, left+laneWide-c.Max.W), left)
	}
	if v = s.clamp(v); v != s.at.Value() {
		s.at.Jump(v)
		for i := range kids.Len() {
			kids.At(i).Place(geom.Pt(float32(i)*(laneWide+gap)-v, 0))
		}
	}
	return c.Max
}

// Paint implements [gunim.Node].
func (s *strip) Paint(p *paint.Painter, _ gunim.Frame, box geom.Size, kids gunim.Children) {
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: 1, Clip: true})()
	for k := range kids.All {
		k.Paint(p)
	}
}

func (s *strip) clamp(x float32) float32 { return max(0, min(x, s.wide-s.box.W)) }

// ScrollSpan implements [widget.BarView].
func (s *strip) ScrollSpan() widget.ScrollSpan {
	return widget.ScrollSpan{Window: geom.Rect{Max: s.box.Point()}, Content: geom.Sz(max(s.wide, s.box.W), s.box.H), At: geom.Pt(s.at.Value(), 0),
		Ahead: geom.Pt(s.at.Target()-s.at.Value(), 0)}
}

// ScrollBarTo implements [widget.BarView].
func (s *strip) ScrollBarTo(axis widget.Axis, to float32, m anim.Motion, u *gunim.UI) {
	if axis != widget.Horizontal {
		return
	}
	s.stay = ""
	if to = s.clamp(to); m == nil {
		s.at.Jump(to)
	} else {
		s.at.Animate(to, m)
	}
	u.Invalidate()
}

// ScrollsAlong implements [gunim.WheelScroller].
func (s *strip) ScrollsAlong(delta geom.Point) bool { return delta.X != 0 && s.wide > s.box.W }

// Handle implements [gunim.Handler]: the wheel.
func (s *strip) Handle(e input.Event, u *gunim.UI) bool {
	w, ok := e.(input.Scroll)
	if !ok || !s.across(w) {
		return false
	}
	d := w.Delta.X
	if d == 0 && w.Mods&input.ModShift != 0 {
		d = w.Delta.Y
	}
	if d == 0 {
		return true // a sideways swipe's drift up or down
	}
	if to := s.clamp(s.at.Target() - d); to != s.at.Target() {
		s.stay = ""
		s.at.Jump(to)
		u.Invalidate()
		return true
	}
	return false
}

// EdgeScroll implements [gunim.EdgeScroller]: a card held near the left or the right edge scrolls the lanes.
func (s *strip) EdgeScroll(p geom.Point, dt time.Duration, u *gunim.UI) geom.Point {
	v := gunim.EdgeSpeed(p.X, 0, s.box.W)
	if v == 0 {
		return geom.Point{}
	}
	from := s.at.Value()
	to := s.clamp(from + v*float32(min(dt, 50*time.Millisecond).Seconds()))
	if to == from {
		return geom.Point{}
	}
	s.stay = ""
	s.at.Jump(to)
	u.Invalidate()
	return geom.Pt(from-to, 0)
}

// sideways is a lane's scroll, which leaves a swipe sideways, or Shift and the wheel, to the strip.
type sideways struct {
	*widget.Scroll
	strip *strip
}

// Handle implements [gunim.Handler].
func (s *sideways) Handle(e input.Event, u *gunim.UI) bool {
	if w, ok := e.(input.Scroll); ok && s.strip.across(w) {
		return false
	}
	return s.Scroll.Handle(e, u)
}

// carried is what a card carries as it is dragged.
type carried struct {
	IID  int
	From string
}

// lane is a column of the board: a head, and the cards, which take cards dropped on them.
type lane struct {
	*widget.Box
	key    string
	sc     *Screen
	title  *widget.Label
	count  *widget.Label
	dot    *widget.StatusDot
	list   *widget.List
	shown  []model.Issue // as the list has them
	target *widget.DropTarget
}

func newLane(sc *Screen, key string) *lane {
	l := &lane{key: key, sc: sc, title: label("", false), count: label("", true), list: widget.NewList()}
	l.title.Face = widget.MediumFont
	l.dot = widget.NewStatusDot(widget.Placeholder)
	parts := []gunim.Node{l.dot, l.title, l.count}
	if key != issues.Closed {
		add := widget.NewIconButton(icon.Plus, "New issue in this list")
		add.KeepFocus = true
		add.OnClick = func(u *gunim.UI) gunim.Intent { l.sc.write(model.Issue{}, key, u); return nil }
		parts = append(parts, add)
	}
	if key != issues.Open && key != issues.Closed {
		hide := widget.NewIconButton(icon.EyeOff, "Hide this list")
		if strings.HasPrefix(key, "l:") {
			hide.Tooltip = "Remove this list from the board, also in GitLab. The label is kept"
		}
		hide.KeepFocus = true
		hide.OnClick = func(*gunim.UI) gunim.Intent { return HideLane{l.sc.project, key} }
		parts = append(parts, hide)
	}
	head := widget.Row(parts...)
	head.Grow(l.title, 1)
	head.Cross = widget.CrossCenter
	head.Gap = theme.Fixed[float32](8)
	l.list.NoHover = true
	cards := &sideways{widget.NewScroll(l.list), sc.strip}
	cards.Padding = theme.Fixed(geom.Insets{Bottom: 8})
	l.target = widget.NewDropTarget(cards)
	l.target.Accept = func(data any, _ []string) bool { _, ok := data.(carried); return ok }
	l.target.OnDrop = l.drop
	l.target.Hint = l.hint
	pad := widget.NewBox(widget.NewSized(head, 0, 32)) // as high with a button as without
	pad.Padding = theme.Fixed(geom.Insets{Left: 4, Right: 2, Bottom: 8})
	col := widget.Column(pad, l.target)
	col.Cross = widget.CrossStretch
	col.Grow(l.target, 1)
	l.Box = widget.NewBox(col)
	l.Padding = theme.Fixed(geom.Insets{Left: 8, Right: 8, Top: 8})
	l.Fill, l.Radius = widget.PanelFill, theme.Fixed[float32](8)
	return l
}

// set shows the lane's issues.
func (l *lane) set(it issues.Lane, u *gunim.UI) {
	l.title.Text = it.Title
	l.count.Text = strconv.Itoa(len(it.Issues))
	l.dot.Ink = widget.Placeholder
	if c, ok := kit.Hex(it.Color); ok {
		l.dot.Ink = theme.Fixed(c)
	}
	l.shown = it.Issues
	widget.Sync(l.list, held(l.list, u), it.Issues, cardKey, func(is model.Issue) gunim.Node { return l.sc.card(is, l.key, true) }, nil)
}

// cardKey is an issue as it is shown: a change to what a card shows makes a new card.
func cardKey(is model.Issue) widget.Key {
	var b strings.Builder
	fmt.Fprintf(&b, "%d\x00%s\x00%s\x00%s", is.IID, is.Title, is.State, strings.Join(is.Labels, ","))
	for _, p := range is.Assignees {
		fmt.Fprintf(&b, "\x00a%d", p.ID)
	}
	if is.Milestone != nil {
		fmt.Fprintf(&b, "\x00m%d", is.Milestone.ID)
	}
	return widget.Key(b.String())
}

// hint says what letting a card go over the lane does.
func (l *lane) hint(e input.DragOver) any {
	c, _ := e.Data.(carried)
	kind, _, _ := strings.Cut(c.From, ":")
	words := "Move here"
	switch to, _, _ := strings.Cut(l.key, ":"); {
	case c.From == l.key:
	case l.key == issues.Closed:
		words = "Close issue"
	case c.From == issues.Closed:
		words = "Reopen issue"
	case to == "l" && kind == "l":
		words = "Move to " + l.title.Text
	case to == "l":
		words = "Add label " + l.title.Text
	case to == "a":
		words = "Assign to " + l.title.Text
	case to == "m":
		words = "Set milestone " + l.title.Text
	case kind == "l":
		words = "Remove label"
	case kind == "a":
		words = "Unassign " + l.sc.laneTitle(c.From)
	case kind == "m":
		words = "Remove milestone " + l.sc.laneTitle(c.From)
	}
	return widget.DropHint{Text: words, Effect: widget.DropMove}
}

// drop moves the card let go over the lane to where it was let go.
func (l *lane) drop(d input.Drop, u *gunim.UI) gunim.Intent {
	c, ok := d.Data.(carried)
	if !ok {
		return nil
	}
	at, _ := u.Bounds(l.target)
	y := at.Min.Y + d.Pos.Y
	// The cards above the point, the one carried not counted. One scrolled out of sight is above while no card in
	// sight has been passed yet.
	index, seen := 0, false
	here := map[widget.Key]bool{} // and not on their way out
	for _, is := range l.shown {
		here[cardKey(is)] = is.IID != c.IID
	}
	for _, k := range l.list.Keys() {
		if !here[k] {
			continue
		}
		n, _ := l.list.Row(k)
		b, ok := u.Bounds(n)
		switch {
		case !ok && !seen:
			index++
		case ok:
			seen = true
			if (b.Min.Y+b.Max.Y)/2 < y {
				index++
			}
		}
	}
	return l.sc.moved(c, l.key, index)
}

// card shows an issue. A double click opens it beside the board, as does a click while another is open there, and a drag
// moves it.
func (s *Screen) card(is model.Issue, lane string, drags bool) gunim.Node {
	title := widget.NewLabel(is.Title)
	title.MaxLines = 3
	parts := []gunim.Node{title}
	if len(is.Labels) > 0 {
		var chips []gunim.Node
		for _, name := range is.Labels {
			chips = append(chips, kit.Tag(name, s.colour[name]))
		}
		parts = append(parts, widget.NewWrap(chips...))
	}
	id := label("#"+strconv.Itoa(is.IID), true)
	foot := []gunim.Node{id}
	if is.Milestone != nil {
		m := label(is.Milestone.Title, true)
		foot = append(foot, widget.NewIcon(icon.Milestone, "Milestone"), m)
	}
	space := widget.NewSpacer()
	foot = append(foot, space)
	for _, p := range is.Assignees {
		foot = append(foot, kit.Avatar(p.Name))
	}
	row := widget.Row(foot...)
	row.Grow(space, 1)
	row.Cross, row.Gap = widget.CrossCenter, theme.Fixed[float32](6)
	parts = append(parts, row)
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, theme.Fixed[float32](8)
	card := &marking{Card: widget.NewCard(col), s: s, iid: is.IID}
	if !drags {
		return card
	}
	aside := func(u *gunim.UI) {
		s.strip.stay = lane
		s.openAside(is, u)
	}
	d := &dragged{Draggable: widget.NewDraggable(card, carried{is.IID, lane})}
	d.Ghost = func() gunim.Node {
		return widget.NewDragGhost(widget.NewSized(s.card(is, lane, false), laneWide-16, 0), d.press)
	}
	d.OnClick = func(u *gunim.UI) gunim.Intent {
		if d.clicks >= 2 || s.marked != 0 && s.marked != is.IID {
			aside(u)
		}
		return nil
	}
	items, acts := s.offer(is)
	items = slices.Insert(items, 1, widget.MenuItem{Label: "Open in new tab", Icon: icon.SquarePlus})
	acts = slices.Insert(acts, 1, acts[0])
	acts[0] = func(u *gunim.UI) gunim.Intent { aside(u); return nil }
	menu := widget.NewContextMenu(d, items)
	menu.OnPick = func(i int, u *gunim.UI) gunim.Intent { return acts[i](u) }
	return menu
}

// marking is a card with a line round it while its issue is open beside the board.
type marking struct {
	*widget.Card
	s   *Screen
	iid int
}

// Paint implements [gunim.Node].
func (m *marking) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	m.Edge, m.EdgeWidth = widget.CardEdge, widget.CardEdgeWidth
	if m.s.marked == m.iid {
		m.Edge, m.EdgeWidth = kit.Blue, theme.Fixed[float32](2)
	}
	m.Card.Paint(p, f, box, kids)
}

// dragged is a card that may be dragged, which knows where it was taken hold of, for its picture to be held there, and
// whether that was the second click of two.
type dragged struct {
	*widget.Draggable
	press  geom.Point
	clicks int
}

// Handle implements [gunim.Handler].
func (d *dragged) Handle(e input.Event, u *gunim.UI) bool {
	if p, ok := e.(input.PointerDown); ok {
		d.press, d.clicks = p.Pos, p.Clicks
	}
	return d.Draggable.Handle(e, u)
}
