package shell

import (
	"slices"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/model"
	homeui "github.com/marrasen/granska/internal/ui/home"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget/dock"
)

// Files open in tabs, side by side if wanted, the way back opens again what was closed, and another change starts with the
// same panes but without the files.
func TestPlaces(t *testing.T) {
	s := New(State{})
	_, u := gunimtest.Show(t, geom.Sz(1200, 700), s)
	a, b := model.Spot{Path: "a/x.go", Line: 3}, model.Spot{Path: "b/x.go", Line: 7}
	s.jump(paneOf(a), &a, u)
	s.jump(paneOf(b), &b, u)
	s.beside(paneOf(b), u)
	if got := s.dock.Shown(); !slices.Equal(got, []string{listPane, "file a/x.go", "file b/x.go"}) {
		t.Fatalf("side by side are %q", got)
	}
	s.close(paneOf(b), u)
	s.close(paneOf(a), u)
	if got := s.dock.Shown(); !slices.Equal(got, []string{listPane, diffPane}) {
		t.Fatalf("with the files closed, %q show", got)
	}
	s.step(false, u)
	if s.last != paneOf(a) || s.where(s.last) != a {
		t.Errorf("back led to %s %+v", s.last, s.where(s.last))
	}
	s.toggle(projectPane, true, u)
	kept := marshal(s.layout)
	if mine, other := arranged(State{Layout: []byte(kept), Mine: true}), arranged(State{Layout: []byte(kept)}); !slices.Equal(mine.Items(), s.layout.Items()) ||
		!slices.Equal(other.Items(), []string{listPane, aboutPane, diffPane}) {
		t.Errorf("the next time come %q, and for another change %q", mine.Items(), other.Items())
	}
}

// Closing an issue once led to the last tab of the row, or to the projects, rather than back to the board.
func TestBackToBoard(t *testing.T) {
	board, other, issue := Tab(homeui.TabIssues, "a/b"), Tab(homeui.TabActivity, ""), IssueTab("a/b", 1)
	st, trail := DeskState{Layout: DeskLayout()}, Trail{}
	for _, id := range []string{board, other, board, issue} {
		if at := (dock.Target{At: Tab(homeui.TabRequests, ""), Index: -1}); st.Layout.Node(id) == nil {
			st.Layout.Add(id, at)
		}
		st.Layout.Show(id)
		trail.Note(&st.Layout)
	}
	d := NewDesk(0, st, &issuesui.Kept{})
	w, u := gunimtest.Show(t, geom.Sz(1200, 700), d)
	d.focus(issue, u)
	w.Frame(time.Second / 60)
	st.Layout = st.Layout.Clone()
	trail.Leave(&st.Layout, issue)
	st.Layout.Remove(issue)
	d.Set(st, u)
	w.Frame(time.Second / 60)
	if got := d.dock.Active(); got != board || !u.HasFocus(d.pane(board)) {
		t.Errorf("closing the issue led to %q, with the keyboard there: %v", got, u.HasFocus(d.pane(board)))
	}
}

// Asking again while the chat shows once moved its text field out of it.
func TestAskAgain(t *testing.T) {
	s := New(State{})
	w, u := gunimtest.Show(t, geom.Sz(1200, 700), s)
	w.PaintWhenLooked(false)
	var was geom.Rect
	for again := range 2 {
		s.ask(nil, u)
		for range 60 {
			w.Frame(time.Second / 60)
		}
		at, drawn := u.Bounds(s.chat.Field)
		if !drawn || !u.HasFocus(s.chat.Field) || again > 0 && at != was {
			t.Fatalf("time %d: the field is at %v, drawn %v, and has the keyboard: %v", again+1, at, drawn, u.HasFocus(s.chat.Field))
		}
		was = at
		u.Focus(nil)
		w.Frame(time.Second / 60)
	}
}
