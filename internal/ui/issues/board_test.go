package issues

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
)

// Over a lane's cards, a swipe scrolls the lanes by its turns sideways and the cards by its turns up and down, so a
// diagonal one scrolls both: as Windows sends it, a turn on one axis at a time, or as macOS does, turns of both.
func TestSwipeOverCards(t *testing.T) {
	s, w, u := board(t)
	at, p, step := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), geom.Pt(150, 250), 10*time.Millisecond
	tops := func() (y []float32) {
		for _, ln := range s.strip.kids {
			b, _ := u.Bounds(ln.(*lane).list)
			y = append(y, b.Min.Y)
		}
		return y
	}
	for _, c := range []struct {
		name  string
		turns []geom.Point
	}{
		{"sideways", []geom.Point{{X: -6}}},
		{"down", []geom.Point{{Y: -6}}},
		{"diagonal, one axis a turn", []geom.Point{{X: -6}, {Y: -6}}},
		{"diagonal, both in a turn", []geom.Point{{X: -6, Y: -6}}},
	} {
		x, was := s.strip.at.Value(), tops()
		side, down := false, false
		for i := range 10 {
			d := c.turns[i%len(c.turns)]
			side, down = side || d.X != 0, down || d.Y != 0
			at = at.Add(step)
			w.Input(input.Scroll{Pos: p, Delta: d, Time: at})
			w.Frame(step)
		}
		if moved, scrolled := s.strip.at.Value() != x, !equal(tops(), was); moved != side || scrolled != down {
			t.Errorf("%s: lanes from %v to %v, cards from %v to %v", c.name, x, s.strip.at.Value(), was, tops())
		}
	}
}

// A card held over a lane has the cards there make room for it where it would land, and lands there.
func TestRoomForACard(t *testing.T) {
	s, w, u := board(t)
	from, to := s.strip.lanes["l:0"], s.strip.lanes["l:1"]
	box := func(l *lane, iid int) geom.Rect {
		n, _ := l.list.Row(cardKey(l.shown[slices.IndexFunc(l.shown, func(is model.Issue) bool { return is.IID == iid })]))
		b, _ := u.Bounds(n)
		return b
	}
	first, second, held := box(to, 101), box(to, 102), box(from, 1)
	at, step := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), 10*time.Millisecond
	move := func(e input.Event) {
		at = at.Add(step)
		w.Input(e)
		w.Frame(step)
	}
	p := geom.Pt(held.Min.X+20, (held.Min.Y+held.Max.Y)/2)
	move(input.PointerDown{Pos: p, Button: input.ButtonPrimary, Clicks: 1, Time: at})
	over := geom.Pt(first.Min.X+20, second.Min.Y+2)
	for _, q := range []geom.Point{p.Add(geom.Pt(10, 0)), over} {
		move(input.PointerMove{Pos: q, Time: at})
	}
	for range 40 {
		w.Frame(step)
	}
	if a, b := box(to, 101), box(to, 102); a != first || b.Min.Y-second.Min.Y < held.Size().H {
		t.Fatalf("the cards stand at %v and %v, from %v and %v, for a card %v high", a, b, first, second, held.Size().H)
	}
	for len(w.Client().Intents()) > 0 {
		<-w.Client().Intents()
	}
	move(input.PointerUp{Pos: over, Button: input.ButtonPrimary, Time: at})
	select {
	case e := <-w.Client().Intents():
		if e.Intent != (Move{Project: "a/b", IID: 1, From: "l:0", To: "l:1", Index: 1}) {
			t.Fatalf("dropped as %#v", e.Intent)
		}
	default:
		t.Fatal("the drop sent nothing")
	}
}

// board shows five lanes of thirty cards.
func board(t *testing.T) (*Screen, *gunim.Window, *gunim.UI) {
	s := New("a/b", State{})
	var lanes []issues.Lane
	for i := range 5 {
		l := issues.Lane{Key: "l:" + strconv.Itoa(i), Title: "Lane"}
		for n := range 30 {
			l.Issues = append(l.Issues, model.Issue{IID: i*100 + n + 1, Title: "An issue", State: "opened"})
		}
		lanes = append(lanes, l)
	}
	s.state.Lanes = lanes
	s.strip.set(s, lanes, nil)
	w, u := gunimtest.Show(t, geom.Sz(700, 500), s.board)
	w.PaintWhenLooked(false)
	w.Frame(0)
	return s, w, u
}

func equal(a, b []float32) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}
