package issues

import (
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
)

// No swipe on a touchpad is level. Over a lane's cards, one going sideways went to the cards, which took the bit of it
// that went down, and the lanes didn't move.
func TestSwipeOverCards(t *testing.T) {
	s := New("a/b", State{})
	var lanes []issues.Lane
	for i := range 5 {
		l := issues.Lane{Key: "l:" + strconv.Itoa(i), Title: "Lane"}
		for n := range 30 {
			l.Issues = append(l.Issues, model.Issue{IID: i*100 + n + 1, Title: "An issue", State: "opened"})
		}
		lanes = append(lanes, l)
	}
	s.strip.set(s, lanes, nil)
	w, u := gunimtest.Show(t, geom.Sz(700, 500), s.board)
	w.PaintWhenLooked(false)
	w.Frame(0)
	at, p, step := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), geom.Pt(150, 250), 10*time.Millisecond
	swipe := func(d geom.Point) {
		for range 10 {
			at = at.Add(step)
			w.Input(input.Scroll{Pos: p, Delta: d, Time: at})
			w.Frame(step)
		}
		for range 30 {
			w.Frame(step)
		}
	}
	tops := func() (y []float32) {
		for _, ln := range s.strip.kids {
			b, _ := u.Bounds(ln.(*lane).list)
			y = append(y, b.Min.Y)
		}
		return y
	}
	was := tops()
	if swipe(geom.Pt(-12, -4)); s.strip.at.Value() == 0 || !equal(tops(), was) {
		t.Fatalf("sideways: lanes at %v, cards %v, were %v", s.strip.at.Value(), tops(), was)
	}
	at = at.Add(time.Second)
	x := s.strip.at.Value()
	for i := range 10 { // as Windows sends a swipe: its sideways and its up and down apart, here down first
		if at = at.Add(step); i == 1 {
			for range 30 {
				w.Frame(step)
			}
			was = tops()
		}
		w.Input(input.Scroll{Pos: p, Delta: geom.Pt(-12*float32(i%2), -2*float32(1-i%2)), Time: at})
		w.Frame(step)
	}
	if s.strip.at.Value() == x || !equal(tops(), was) {
		t.Fatalf("down first: lanes from %v to %v, cards from %v to %v", x, s.strip.at.Value(), was, tops())
	}
	at = at.Add(time.Second)
	x = s.strip.at.Value()
	if swipe(geom.Pt(4, -12)); s.strip.at.Value() != x || equal(tops(), was) {
		t.Fatalf("down: lanes from %v to %v, cards still at %v", x, s.strip.at.Value(), tops())
	}
}

func equal(a, b []float32) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}
