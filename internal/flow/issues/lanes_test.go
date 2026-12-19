package issues

import (
	"reflect"
	"slices"
	"testing"

	"github.com/marrasen/granska/internal/model"
)

// A move changes issues in GitLab for everybody, so what it sends and where the issue lands must be right.
func TestMove(t *testing.T) {
	ann, bo := model.Person{ID: 1, Name: "Ann"}, model.Person{ID: 2, Name: "Bo"}
	v1 := model.Milestone{ID: 5, Title: "v1"}
	open := []model.Issue{
		{ID: 101, IID: 1, Labels: []string{"doing"}, Assignees: []model.Person{ann}, Milestone: &v1},
		{ID: 102, IID: 2},
		{ID: 103, IID: 3, Labels: []string{"todo"}},
		{ID: 104, IID: 4, Labels: []string{"todo"}, Assignees: []model.Person{bo}},
		{ID: 105, IID: 5, Labels: []string{"doing", "todo"}},
	}
	closed := []model.Issue{{ID: 109, IID: 9, State: "closed", Labels: []string{"bug"}}}
	board := model.Board{Lists: []model.List{{Label: "todo"}, {Label: "doing"}}}
	zero, five := 0, 5
	for _, c := range []struct {
		name      string
		kind      Kind
		iid       int
		from, to  string
		index     int
		want      Change
		order     []int // the open issues after, by IID
		lastClose int   // the closed one on top after, or 0
	}{
		{name: "to another label, between two", kind: Labels, iid: 1, from: "l:doing", to: "l:todo", index: 1,
			want: Change{IID: 1, RemoveLabels: []string{"doing"}, AddLabels: []string{"todo"}, Above: 103, Below: 104}, order: []int{2, 3, 1, 4, 5}},
		{name: "to open, off every list", kind: Labels, iid: 5, from: "l:doing", to: Open, index: 0,
			want: Change{IID: 5, RemoveLabels: []string{"doing", "todo"}, Below: 102}, order: []int{1, 5, 2, 3, 4}},
		{name: "from open to the top of a label", kind: Labels, iid: 2, from: Open, to: "l:todo", index: 0,
			want: Change{IID: 2, AddLabels: []string{"todo"}, Below: 103}, order: []int{1, 2, 3, 4, 5}},
		{name: "within a lane", kind: Labels, iid: 4, from: "l:todo", to: "l:todo", index: 0,
			want: Change{IID: 4, Below: 103}, order: []int{1, 2, 4, 3, 5}},
		{name: "closed", kind: Labels, iid: 3, from: "l:todo", to: Closed, index: 0,
			want: Change{IID: 3, RemoveLabels: []string{"todo"}, Close: true}, order: []int{1, 2, 4, 5}, lastClose: 3},
		{name: "reopened", kind: Labels, iid: 9, from: Closed, to: Open, index: 9,
			want: Change{IID: 9, Reopen: true, Above: 102}, order: []int{1, 2, 9, 3, 4, 5}},
		{name: "to another person", kind: Assignees, iid: 1, from: "a:1", to: "a:2", index: 1,
			want: Change{IID: 1, Assignees: []int{2}, Above: 104}, order: []int{2, 3, 4, 1, 5}},
		{name: "from a person to nobody", kind: Assignees, iid: 4, from: "a:2", to: Open, index: 0,
			want: Change{IID: 4, Assignees: []int{}, Below: 102}, order: []int{1, 4, 2, 3, 5}},
		{name: "off a milestone", kind: Milestones, iid: 1, from: "m:5", to: Open, index: 3,
			want: Change{IID: 1, Milestone: &zero, Above: 104, Below: 105}, order: []int{2, 3, 4, 1, 5}},
		{name: "onto a milestone", kind: Milestones, iid: 2, from: Open, to: "m:5", index: 0,
			want: Change{IID: 2, Milestone: &five, Below: 101}, order: []int{2, 1, 3, 4, 5}},
	} {
		people := []model.Person{ann, bo}
		lanes := lay(lanesOf(c.kind, board, nil, people, []model.Milestone{v1}, open), open, closed, nil)
		got, ok := move(lanes, c.iid, c.from, c.to, c.index)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: sends %+v, %v, want %+v", c.name, got, ok, c.want)
			continue
		}
		o, cl := apply(got, open, closed, people, []model.Milestone{v1})
		var order []int
		for _, is := range o {
			order = append(order, is.IID)
		}
		if !reflect.DeepEqual(order, c.order) {
			t.Errorf("%s: open in the order %v, want %v", c.name, order, c.order)
		}
		if c.lastClose != 0 && cl[0].IID != c.lastClose {
			t.Errorf("%s: closed first is #%d, want #%d", c.name, cl[0].IID, c.lastClose)
		}
		// Shown again, the issue is in the lane it went to.
		again := lay(lanesOf(c.kind, board, nil, people, []model.Milestone{v1}, o), o, cl, nil)
		in := false
		for _, l := range again {
			for _, is := range l.Issues {
				in = in || l.Key == c.to && is.IID == c.iid
			}
		}
		if !in {
			t.Errorf("%s: #%d isn't in %s after", c.name, c.iid, c.to)
		}
	}
	// With Bo's lane hidden, his issue is in Open, not gone.
	lanes := lay(lanesOf(Assignees, board, nil, nil, nil, open), open, closed, map[string]bool{"a:2": true})
	if lanes[0].Key != Open || !slices.ContainsFunc(lanes[0].Issues, func(is model.Issue) bool { return is.IID == 4 }) {
		t.Errorf("a hidden lane's issue isn't in Open: %+v", lanes[0])
	}
	// A task stands in its issue, not on the board.
	for _, l := range lay(nil, []model.Issue{{IID: 1}, {IID: 2, Task: true}}, []model.Issue{{IID: 3, Task: true}}, nil) {
		if slices.ContainsFunc(l.Issues, func(is model.Issue) bool { return is.Task }) {
			t.Errorf("%s has a task", l.Key)
		}
	}
}
