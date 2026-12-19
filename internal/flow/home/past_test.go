package home

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/model"
)

func TestPast(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	ev := func(id, day int, project string, mine bool) model.Event {
		return model.Event{ID: id, At: time.Date(2026, 3, day, 9, 0, 0, 0, time.UTC), Who: "a", Project: project, Mine: mine}
	}
	g := &gitlab{events: map[int][]model.Event{
		1: {ev(1, 2, "team/app", true), ev(2, 3, "team/app", false), ev(9, -5, "team/app", true)},
		2: {ev(3, 4, "other/web", true)},
		0: {ev(1, 2, "team/app", true), ev(4, 5, "team/unfollowed", true)},
	}}
	f, err := New("x", g, &disk{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	for id, path := range map[int]string{1: "team/app", 2: "other/web"} {
		if err := f.Add(model.Project{ID: id, Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	ids := func(s Scope) string {
		var out []int
		for _, e := range f.Past(t.Context(), s, from, now).Events {
			out = append(out, e.ID)
		}
		slices.Sort(out)
		return fmt.Sprint(out)
	}
	for _, c := range []struct {
		s    Scope
		want string
	}{{Scope{}, "[1 2 3]"}, {Scope{Where: "team"}, "[1 2]"}, {Scope{Where: "team", Mine: true}, "[1 4]"}, {Scope{Mine: true}, "[1 3 4]"}, {Scope{Where: "te"}, "[]"}} {
		if got := ids(c.s); got != c.want {
			t.Errorf("%+v: %s, want %s", c.s, got, c.want)
		}
	}
	if n := g.asked.Load(); n != 3 {
		t.Errorf("GitLab was asked %d times about the same month, want once for each list", n)
	}
	now = now.Add(time.Hour)
	if err := f.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	g.events[1] = append(g.events[1], model.Event{ID: 5, At: now.Add(-time.Second), Who: "a", Project: "team/app"})
	if got := ids(Scope{Where: "team"}); got != "[1 2 5]" {
		t.Errorf("after something new: %s", got)
	}
}

func TestWorks(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var all []model.Event
	for _, e := range []string{"1 09:00 a", "1 09:30 a", "1 09:35 b", "1 10:10 a", "1 12:00 a", "1 23:50 a", "2 00:10 a"} {
		all = append(all, model.Event{At: at(e[:7]), Who: e[8:]})
	}
	var got []string
	for _, w := range Works(all, 45*time.Minute, time.UTC) {
		got = append(got, fmt.Sprint(w[0].Who, len(w)))
	}
	if want := "[a3 b1 a1 a1 a1]"; fmt.Sprint(got) != want {
		t.Errorf("%v, want %s", got, want)
	}
}
