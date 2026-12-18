package home

import (
	"testing"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
)

// The first time, the table is empty until a project is followed. What said so once stayed over the rows, and took the
// clicks meant for them.
func TestClickAfterEmpty(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s := NewRequests("")
	s.Set(State{Now: now}, nil)
	w, u := gunimtest.Show(t, geom.Sz(1200, 700), s)
	w.PaintWhenLooked(false)
	frames := func() {
		for range 30 {
			w.Frame(time.Second / 30)
		}
	}
	frames()
	mr := func(iid int) home.Item {
		return home.Item{MR: model.MR{Project: "team/app", IID: iid, Title: "A change", State: "opened", Updated: now.Add(-time.Duration(iid) * time.Hour)}}
	}
	s.Set(State{Now: now, View: home.View{Projects: []home.Project{{Project: model.Project{ID: 1, Path: "team/app"}}},
		Items: []home.Item{mr(1), mr(2)}, Synced: now}}, u)
	frames()
	at, ok := u.Bounds(s.grid)
	if !ok {
		t.Fatal("the list isn't drawn")
	}
	before := s.grid.Selected()
	for y := at.Min.Y + 4; y < at.Min.Y+160; y += 6 { // down the rows until a click moves the cursor
		p := geom.Pt(at.Min.X+100, y)
		w.Input(input.PointerDown{Pos: p, Button: input.ButtonPrimary, Clicks: 1, Time: now})
		w.Input(input.PointerUp{Pos: p, Button: input.ButtonPrimary, Time: now})
		w.Frame(time.Second / 30)
		if s.grid.Selected() != before {
			return
		}
	}
	t.Fatal("no click on the table reached a row")
}
