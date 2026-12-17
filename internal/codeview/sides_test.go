package codeview

import (
	"fmt"
	"slices"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
)

// Side by side, lines that went stand beside those that came, and only the side that is selected on is taken.
func TestSides(t *testing.T) {
	v := New()
	_, u := gunimtest.Show(t, geom.Sz(1000, 600), v)
	f := File{Name: "a", Old: NewSource("same\nold 1\nold 2\nend\n"), New: NewSource("same\nnew 1\nend\n"), Talk: []Said{{Text: "why?"}}}
	v.Set([]File{f}, []Row{{Old: -1, New: -1, Op: Head}, {Old: 0, New: 0}, {Old: 1, New: -1, Op: Del, Pair: 3}, {Old: 1, New: -1, Op: Talk}, {Old: 2, New: -1, Op: Del},
		{Old: -1, New: 1, Op: Add, Pair: -3}, {Old: 3, New: 2}}, -1, u)
	v.SetSplit(true, u)
	if want := []pair{{0, 0}, {1, 1}, {2, 5}, {3, 3}, {4, -1}, {6, 6}}; !slices.Equal(v.lines, want) {
		t.Fatalf("the rows stand as %v, want %v", v.lines, want)
	}
	for _, c := range []struct {
		split, left bool
		want        string
	}{
		{true, true, `old true 0-3 "same\nold 1\nold 2\nend"`},
		{true, false, `old false 0-2 "same\nnew 1\nend"`},
		{false, false, `old false 0-2 "same\nnew 1\nend"`},
	} {
		v.SetSplit(c.split, u)
		v.left, v.anchor, v.caret = c.left, Pos{1, 0}, Pos{6, 3}
		_, old, first, last, _ := v.Selected()
		if got := fmt.Sprintf("old %v %d-%d %q", old, first, last, v.SelectedText()); got != c.want {
			t.Errorf("split %v, on the left %v: %s, want %s", c.split, c.left, got, c.want)
		}
	}
	// A declaration shown under a line keeps the lines that replaced each other together, and leaves as it came.
	before := slices.Clone(v.RowsShown())
	v.ShowPeek(Pos{2, 1}, Peek{Source: NewSource("a\nb\n"), Last: 1}, u)
	if all := v.RowsShown(); len(all) != len(before)+4 || all[2].Pair != 7 || all[9].Pair != -7 || all[3].Op != Declared {
		t.Errorf("with a declaration the rows are %v", all)
	}
	if !v.Unpeek(Pos{2, 0}, u) || !slices.Equal(v.RowsShown(), before) {
		t.Errorf("the rows are %v after it, and were %v", v.RowsShown(), before)
	}
}
