package issues

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// deaf has issues, and says yes to what it is told. While deaf is set it then does nothing, and while lose is set its
// answer gets lost. It doesn't make the first drops moves.
type deaf struct {
	World
	open       []model.Issue
	deaf, lose bool
	drops      int
	sent       []Change
}

func (d *deaf) Open(context.Context) ([]model.Issue, error) { return slices.Clone(d.open), nil }
func (*deaf) Closed(context.Context) ([]model.Issue, error) { return nil, nil }
func (*deaf) Boards(context.Context) ([]model.Board, error) {
	return []model.Board{{Lists: []model.List{{Label: "todo"}}}}, nil
}
func (*deaf) Labels(context.Context) ([]model.Label, error)         { return nil, nil }
func (*deaf) Milestones(context.Context) ([]model.Milestone, error) { return nil, nil }
func (*deaf) People(context.Context) ([]model.Person, error)        { return nil, nil }
func (*deaf) Board(any) error                                       { return nil }
func (*deaf) SetBoard(any) error                                    { return nil }
func (d *deaf) One(context.Context, int) (model.Issue, error)       { return d.open[0], nil }
func (d *deaf) Newest(context.Context) (model.Issue, error)         { return d.open[len(d.open)-1], nil }
func (d *deaf) Change(_ context.Context, c Change) (model.Issue, error) {
	d.sent = append(d.sent, c)
	if d.drops--; !d.deaf && d.drops < 0 {
		d.open, _ = apply(c, d.open, nil, nil, nil)
	}
	if c.AddLabels == nil {
		return model.Issue{}, nil
	}
	return d.open[slices.IndexFunc(d.open, func(i model.Issue) bool { return i.IID == c.IID })], nil
}

func (d *deaf) Add(_ context.Context, f Fields) (model.Issue, error) {
	if d.lose {
		d.open = append(d.open, model.Issue{ID: 109, IID: 9, Title: f.Title, Labels: f.Labels})
	}
	return model.Issue{}, errors.New("bad gateway")
}

// A move that GitLab said yes to and didn't make once went back later without a word.
func TestAMoveThatDidntStickIsTold(t *testing.T) {
	for _, is := range []bool{false, true} {
		d := &deaf{deaf: is, open: []model.Issue{{ID: 101, IID: 1}, {ID: 102, IID: 2}}}
		f, _ := New("a/b", d, d, time.Now)
		_ = f.Sync(t.Context())
		if err := f.Move(1, Open, Open, 1)(t.Context()); (err != nil) != is { // the order isn't in the answer
			t.Errorf("the order, with GitLab deaf %v: %v", is, err)
		}
		if err := f.Move(1, Open, "l:todo", 0)(t.Context()); (err != nil) != is {
			t.Errorf("the label, with GitLab deaf %v: %v", is, err)
		}
	}
}

// GitLab 19.7 drops a move now and then, depending on which neighbours it is asked to put the issue between.
func TestADroppedMoveIsAskedForBetweenOthers(t *testing.T) {
	for _, c := range []struct {
		iid, index, drops int
		want              []Change
		order             []int
	}{
		{4, 2, 2, []Change{{IID: 4, Above: 102, Below: 103}}, []int{1, 2, 3, 4, 5}}, // no others between them, so it is told
		{4, 0, 0, []Change{{IID: 4, Below: 101}}, []int{4, 1, 2, 3, 5}},
		{1, 4, 1, []Change{{IID: 1, Above: 105}}, []int{1, 2, 3, 4, 5}},
		{5, 1, 2, []Change{{IID: 5, Above: 101, Below: 104}, {IID: 5, Above: 103, Below: 104}, {IID: 5, Above: 102, Below: 104}}, []int{1, 2, 3, 5, 4}},
	} {
		d := &deaf{drops: c.drops}
		for i := range 5 {
			is := model.Issue{ID: 101 + i, IID: 1 + i}
			if c.iid == 5 && (i == 1 || i == 2) { // in another lane
				is.Labels = []string{"todo"}
			}
			d.open = append(d.open, is)
		}
		f, _ := New("a/b", d, d, time.Now)
		_ = f.Sync(t.Context())
		err := f.Move(c.iid, Open, Open, c.index)(t.Context())
		var order []int
		for _, is := range d.open {
			order = append(order, is.IID)
		}
		if told := slices.Equal(order, []int{1, 2, 3, 4, 5}); !reflect.DeepEqual(d.sent, c.want) || !slices.Equal(order, c.order) || (err != nil) != told {
			t.Errorf("#%d to %d: sent %+v, order %v, %v", c.iid, c.index, d.sent, order, err)
		}
	}
}

// What the user writes must not be lost, nor made twice, nor write over what another wrote meanwhile.
func TestWriteAnIssue(t *testing.T) {
	d := &deaf{open: []model.Issue{{ID: 101, IID: 1, Title: "a", Description: "theirs\r\nnow", Labels: []string{"x", "new"}}}}
	was := Fields{Title: "a", Description: "before", Labels: []string{"x"}}
	now := Fields{Title: "b", Description: "mine", Labels: []string{"x"}}
	var changed *ChangedError
	if err := Save(t.Context(), d, 1, was, now); !errors.As(err, &changed) || changed.Description != "theirs\nnow" || len(d.sent) > 0 {
		t.Errorf("wrote over another's description: %v, %+v", err, d.sent)
	}
	was.Description = "mine"
	if err := Save(t.Context(), d, 1, was, now); err != nil || len(d.sent) != 1 || *d.sent[0].Title != "b" || d.sent[0].Description != nil || d.sent[0].RemoveLabels != nil {
		t.Errorf("a new title sends %+v, %v", d.sent, err)
	}
	if _, err := Create(t.Context(), d, Fields{Title: "c"}); err == nil {
		t.Error("no error, though it isn't there")
	}
	d.lose = true
	if is, err := Create(t.Context(), d, Fields{Title: "c"}); err != nil || is.IID != 9 {
		t.Errorf("an issue whose answer got lost: %+v, %v", is, err)
	}
}
