package review

import (
	"testing"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/model"
)

// A comment goes to the line it was written about, by both its numbers. Here old lines 3 and 4 became 3 to 6, and old line 9
// went.
func TestLines(t *testing.T) {
	c := Change{Files: []File{{File: diff.File{Old: "a", New: "b", Hunks: []diff.Hunk{{OldFrom: 2, OldTo: 4, NewFrom: 2, NewTo: 6}, {OldFrom: 8, OldTo: 9, NewFrom: 10, NewTo: 10}}}}}}
	for _, x := range []struct {
		old  bool
		at   int
		want model.Line
	}{
		{false, 1, model.Line{Old: 2, New: 2}},
		{false, 5, model.Line{Old: 5, New: 6, Came: true}},
		{false, 6, model.Line{Old: 5, New: 7}},
		{false, 10, model.Line{Old: 10, New: 11}},
		{true, 2, model.Line{Old: 3, New: 3, Went: true}},
		{true, 4, model.Line{Old: 5, New: 7}},
		{true, 8, model.Line{Old: 9, New: 11, Went: true}},
	} {
		if got := c.Lines(0, x.old, x.at, x.at); got.Last != x.want || got.Old != "a" || got.New != "b" {
			t.Errorf("line %d, old %v: %+v, want %+v", x.at, x.old, got.Last, x.want)
		}
	}
}
