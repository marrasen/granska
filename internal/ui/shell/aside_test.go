package shell

import (
	"reflect"
	"testing"

	homeui "github.com/marrasen/granska/internal/ui/home"
	"github.com/marrasen/gunim/widget/dock"
)

// An issue opened beside a board takes the place of the one before it, and of no tab that the user put there.
func TestPutAside(t *testing.T) {
	board := Tab(homeui.TabIssues, "a/b")
	one, two, three, mine := IssueTab("a/b", 1), IssueTab("a/b", 2), IssueTab("a/b", 3), IssueTab("a/b", 9)
	l := dock.NewLayout(true, board)
	l.Add(ProjectsTab, dock.Target{At: board, Side: dock.Left})
	check := func(id, last string, want ...string) {
		t.Helper()
		if !PutAside(&l, id, board, last) {
			t.Fatal("not put")
		}
		if g := Aside(&l, board); g == nil || !reflect.DeepEqual(g.Items(), want) {
			t.Fatalf("beside the board is %+v, want %v", g, want)
		}
	}
	check(one, "", one)
	check(two, "", two) // after a restart, which of them it was isn't known
	l.Add(mine, dock.Target{At: two, Index: -1})
	check(three, two, three, mine)
	check(one, "gone", three, mine, one)
	l.Add(two, dock.Target{At: board, Index: -1}) // in front of the board
	check(two, one, three, mine, two)
	if made := IssueTab("a/b", 4); !Replace(&l, mine, made) || !reflect.DeepEqual(Aside(&l, board).Items(), []string{three, made, two}) {
		t.Fatalf("a new issue made isn't where it was written: %v", Aside(&l, board).Items())
	}
}
