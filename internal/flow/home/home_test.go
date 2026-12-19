package home

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/mark"
	"github.com/marrasen/granska/internal/model"
)

// gitlab has one project, with merge requests that the test changes.
type gitlab struct {
	mrs     map[int]Found
	marks   map[int]*Noted
	reacted []int
	same    bool
	during  func()                // what happens while the marks are read
	fail    error                 // of everything that reads
	refuse  error                 // of reactions
	events  map[int][]model.Event // by project, and with 0 the user's own in any
	asked   atomic.Int32          // times for events
}

func (g *gitlab) list(keep func(model.MR) bool) (out []Found, err error) {
	for _, m := range g.mrs {
		if keep(m.MR) {
			out = append(out, m)
		}
	}
	return out, g.fail
}
func (g *gitlab) Projects(context.Context) ([]model.Project, error) { return nil, g.fail }
func (g *gitlab) Open(context.Context, model.Project) ([]Found, error) {
	return g.list(func(m model.MR) bool { return m.State == "opened" })
}
func (g *gitlab) Merged(_ context.Context, _ model.Project, since time.Time) ([]Found, error) {
	return g.list(func(m model.MR) bool { return m.State == "merged" && m.Merged.After(since) })
}
func (g *gitlab) Updated(_ context.Context, _ model.Project, since time.Time) ([]Found, error) {
	return g.list(func(m model.MR) bool { return m.Updated.After(since) })
}
func (g *gitlab) Reacted(context.Context, model.Project, time.Time) ([]int, error) {
	return g.reacted, g.fail
}
func (g *gitlab) Mark(_ context.Context, _ model.Project, iid int) (*Noted, error) {
	was, do := g.marks[iid], g.during
	if g.during = nil; do != nil {
		do()
	}
	return was, g.fail
}
func (g *gitlab) Same(context.Context, model.Project, int, string, string) (bool, error) {
	return g.same, g.fail
}
func (g *gitlab) Events(context.Context, model.Project) ([]model.Event, error) { return nil, g.fail }
func (g *gitlab) Happened(_ context.Context, p model.Project, from, to time.Time, _ int) (out []model.Event, _ bool, _ error) {
	g.asked.Add(1)
	for _, e := range g.events[p.ID] {
		if !e.At.Before(from) && e.At.Before(to) {
			out = append(out, e)
		}
	}
	return out, false, g.fail
}
func (g *gitlab) Write(_ context.Context, _ model.Project, iid, note int, m mark.Mark) (int, error) {
	if note == 0 {
		note = 100 + iid
	}
	g.marks[iid] = &Noted{m, note}
	return note, nil
}
func (g *gitlab) React(_ context.Context, _ model.Project, iid int) error {
	if g.refuse == nil {
		g.reacted = append(g.reacted, iid)
	}
	return g.refuse
}
func (g *gitlab) Erase(_ context.Context, _ model.Project, iid, _ int) error {
	delete(g.marks, iid)
	return nil
}

// disk keeps the state as text, as the real one does.
type disk struct{ b []byte }

func (d *disk) Home(_ string, v any) error {
	if d.b == nil {
		return nil
	}
	return json.Unmarshal(d.b, v)
}
func (d *disk) SetHome(_ string, v any) (err error) { d.b, err = json.Marshal(v); return err }

// No review may be lost, and nothing left to review may look done.
func TestWhatIsLeftToReview(t *testing.T) {
	ctx, p := context.Background(), model.Project{ID: 1, Path: "a/b"}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	g := &gitlab{mrs: map[int]Found{}, marks: map[int]*Noted{}}
	mr := func(iid int, state, head string, ago time.Duration) {
		at := now.Add(-ago)
		g.mrs[iid] = Found{MR: model.MR{Project: p.Path, IID: iid, State: state, Head: head, Updated: at, Merged: at}}
	}
	mr(1, "opened", "a1", 90*24*time.Hour)
	mr(2, "merged", "a2", time.Hour)
	mr(3, "merged", "a3", 30*24*time.Hour) // from before the project was followed
	mr(4, "closed", "a4", time.Hour)
	d := &disk{}
	f, err := New("x", g, d, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Add(p); err != nil {
		t.Fatal(err)
	}
	check := func(when, want string) {
		t.Helper()
		if err := f.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, i := range f.View().Items {
			got = append(got, i.MR.Head+[]string{"", " changed", " done"}[i.State()])
		}
		slices.Sort(got)
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%s: %s, want %s", when, s, want)
		}
	}
	check("at first", "a1, a2")

	g.refuse = errors.New("no")
	for _, iid := range []int{1, 2} {
		if err := f.Mark(ctx, p, g.mrs[iid].MR, false); err != nil {
			t.Fatal(err)
		}
	}
	g.refuse = nil
	check("marked", "a1 done, a2 done")
	if len(g.reacted) != 2 {
		t.Error("the reactions that failed weren't made again")
	}

	now = now.Add(time.Hour)
	mr(1, "merged", "b1", 0)
	check("a push after the mark, and then merged", "a2 done, b1 changed")
	g.same = true
	now = now.Add(time.Hour)
	mr(1, "merged", "c1", 0)
	check("only rebased", "a2 done, c1 done")

	if f, err = New("x", g, d, func() time.Time { return now }); err != nil { // started anew
		t.Fatal(err)
	}
	g.fail = errors.New("no")
	check("the server can't be read", "a2 done, c1 done")
	if v := f.View(); v.Projects[0].Failed == "" {
		t.Error("a list that couldn't be read isn't told of")
	}

	g.fail = nil
	if f, err = New("x", g, &disk{}, func() time.Time { return now }); err != nil { // on another computer
		t.Fatal(err)
	}
	g.reacted, g.same = []int{1, 2}, false
	if err := f.Add(p); err != nil {
		t.Fatal(err)
	}
	check("on another computer", "a2 done, c1 changed")
	now = now.Add(time.Hour)
	mr(1, "merged", "c1", 0)
	g.during = func() {
		if err := f.Unmark(ctx, p, g.mrs[1].MR); err != nil {
			t.Error(err)
		}
	}
	check("the mark is taken back while the server is asked", "a2 done, c1")
	old := g.mrs[3].MR // isn't in the list
	if err := f.Mark(ctx, p, old, false); err != nil {
		t.Error(err)
	}
	if i, ok := f.Item(p.Path, 3); !ok || i.State() != Reviewed {
		t.Error("the mark of one merged long ago isn't known")
	}
	if n, err := f.Clear("", g.mrs[2].MR.Merged); n != 1 || err != nil {
		t.Errorf("cleared %d, %v", n, err)
	}
	check("cleared", "c1")
}
