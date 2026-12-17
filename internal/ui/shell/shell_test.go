package shell

import (
	"slices"
	"testing"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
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
