package home

import (
	"path"
	"slices"
	"strconv"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// mostEvents is how many things that happened the table shows.
const mostEvents = 300

// Activity is a table of what happened in a project, or in all, the last first. A double click opens the merge
// request a row is about.
type Activity struct {
	*kit.Pane
	Project string

	state  State
	rows   []model.Event
	grid   *widget.DataGrid
	menu   *widget.ContextMenu
	acts   []func(u *gunim.UI) gunim.Intent
	filter *widget.TextField
	blank  *widget.Fold
	empty  *widget.Label
}

// NewActivity makes the table of what happened in a project, or with "", in all.
func NewActivity(project string) *Activity {
	a := &Activity{Project: project, filter: widget.NewTextField(), empty: label("", true)}
	cols := []widget.GridColumn{{Title: "When", Width: 90, Fit: true}, {Title: "Who", Width: 120, Fit: true}, {Title: "What", Width: 110, Fit: true},
		{Title: "MR", Width: 60, Fit: true}, {Title: "Title"}, {Title: "Project", Width: 120, Fit: true}}
	if project != "" { // one project's has no column for it
		cols = cols[:5]
	}
	a.grid = widget.NewDataGrid(cols...)
	a.grid.Row, a.grid.OnActivate = a.row, a.activate
	a.grid.Copy = a.address
	a.menu = widget.NewContextMenu(a.grid, nil)
	a.menu.Prepare = a.prepare
	a.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(a.acts) {
			return a.acts[i](u)
		}
		return nil
	}
	a.filter.Placeholder, a.filter.Icon, a.filter.Clearable, a.filter.KeyHint = "Filter", icon.Search, true, "/"
	a.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { a.fill(u); return nil }
	a.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown {
			u.Focus(a.grid)
		}
		return e.Key == input.KeyDown
	}
	a.blank = widget.NewFold(a.empty, true)
	listed := widget.NewOverlay(a.menu)
	listed.Add(a.blank, widget.AtCenter, geom.Point{})
	top := widget.NewBox(a.filter)
	top.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 10, Top: 8, Bottom: 8})
	a.Pane = kit.NewPane(listed, top, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyF && e.Mods == input.ModControl {
			u.Focus(a.filter)
			return true
		}
		return false
	})
	return a
}

// Focus is what takes the keyboard as the pane shows.
func (a *Activity) Focus() gunim.Node { return a.grid }

// FocusFilter puts the keyboard in the filter.
func (a *Activity) FocusFilter(u *gunim.UI) { u.Focus(a.filter) }

// Set shows another state.
func (a *Activity) Set(st State, u *gunim.UI) {
	a.state = st
	a.fill(u)
}

// fill gives the table its rows. The row selected stays selected.
func (a *Activity) fill(u *gunim.UI) {
	var was model.Event
	if i := a.grid.Selected(); i >= 0 && i < len(a.rows) {
		was = a.rows[i]
	}
	f := Filter{Words: a.filter.Text()}
	a.rows = a.rows[:0]
	for _, e := range a.state.Events {
		if len(a.rows) < mostEvents && (a.Project == "" || e.Project == a.Project) && f.fits(model.MR{Project: e.Project, Title: e.Title + " " + e.What, Author: e.Who, IID: e.IID}) {
			a.rows = append(a.rows, e)
		}
	}
	switch {
	case a.state.Synced.IsZero() && a.state.Syncing:
		a.empty.Text = "Loading recent activity from GitLab"
	case a.state.Synced.IsZero():
		a.empty.Text = "Not loaded yet"
	default:
		a.empty.Text = "Nothing has happened recently"
	}
	u = kit.In(a.grid, u)
	a.grid.SetRows(len(a.rows), u)
	a.blank.SetOpen(len(a.rows) == 0, u)
	if at := slices.IndexFunc(a.rows, func(e model.Event) bool { return e == was }); at >= 0 {
		a.grid.SetSelected(at, u)
	}
	if u != nil {
		u.Invalidate()
	}
}

func (a *Activity) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(a.rows) {
		return widget.GridRow{}, false
	}
	e := a.rows[i]
	ic := icon.GitCommitHorizontal
	cells := make([][]widget.GridSpan, 6)
	cells[0] = []widget.GridSpan{{Text: ago(a.state.Now.Sub(e.At)), Faint: true}}
	cells[1] = []widget.GridSpan{{Text: e.Who}}
	if e.IID > 0 {
		ic = icon.GitPullRequest
		cells[3] = []widget.GridSpan{{Text: "!" + strconv.Itoa(e.IID)}}
	}
	cells[2] = []widget.GridSpan{{Icon: ic, Text: e.What}}
	cells[4] = []widget.GridSpan{{Text: e.Title}}
	if a.Project == "" {
		cells[5] = []widget.GridSpan{{Text: path.Base(e.Project), Faint: true}}
	} else {
		cells = cells[:5]
	}
	return widget.GridRow{Cells: cells, Dim: e.IID == 0}, true
}

// address is the merge request of a row's, or "".
func (a *Activity) address(i int) string {
	if i < 0 || i >= len(a.rows) || a.rows[i].IID == 0 {
		return ""
	}
	return Address(a.state.Server, a.rows[i].Project, a.rows[i].IID)
}

func (a *Activity) activate(i int, _ *gunim.UI) gunim.Intent {
	if ad := a.address(i); ad != "" {
		return Open{ad}
	}
	return nil
}

func (a *Activity) prepare(at geom.Point, _ *gunim.UI) bool {
	ad := a.address(a.grid.RowAt(at))
	if ad == "" {
		return false
	}
	a.acts = []func(u *gunim.UI) gunim.Intent{
		func(*gunim.UI) gunim.Intent { return Open{ad} },
		func(*gunim.UI) gunim.Intent { return kit.Link{URL: ad, Sure: true} },
		func(u *gunim.UI) gunim.Intent { u.SetClipboard(ad); return nil },
	}
	a.menu.SetItems([]widget.MenuItem{{Label: "Open merge request", Icon: icon.GitPullRequest, Hint: "Enter"},
		{Label: "Open in GitLab", Icon: icon.ExternalLink}, {Label: "Copy link", Icon: icon.Link, Hint: "Ctrl+C"}})
	return true
}
