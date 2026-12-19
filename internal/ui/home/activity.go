package home

import (
	"image/color"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/calendar"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// mostEvents is how many things that happened the table shows.
const mostEvents = 300

// me is who the user is in [Activity], which no name is.
const me = "\x00me"

// Activity shows what happened in a project, a group or all projects: the newest in a table, or what was in a calendar of
// a day, a week or a month. A double click in the table opens what a row is about, and a click in a calendar lists what
// someone did then.
type Activity struct {
	*kit.Pane
	Project string // or a group, or ""
	one     bool   // it is a project
	// OpenIssue opens an issue of a project that the user follows in a tab.
	OpenIssue func(project string, iid int, u *gunim.UI)

	state State
	who   string               // a name, me, or "" for everyone
	where string               // a project or a group within Project
	day   time.Time            // the calendar is at, or zero for today
	past  Happened             // what came last
	asked Look                 // what was asked for last, or with no time nothing
	after time.Time            // when the server had been asked last then
	rows  []model.Event        // the table's
	works map[string]home.Work // what the calendar shows, by its events' IDs
	opens string               // the one whose menu is being opened
	inks  map[string]int       // by who did something or where, so that each keeps its colour

	grid   *widget.DataGrid
	days   *calendar.Days
	month  *calendar.Month
	listed gunim.Node
	pages  *widget.Pages
	menu   *widget.ContextMenu
	acts   []func(u *gunim.UI) gunim.Intent

	filter *widget.TextField
	whose  *widget.Dropdown
	whos   []string // what whose offers
	places *widget.Dropdown
	wheres []string // and places
	choice *widget.Fold
	mode   *widget.Segmented
	blank  *widget.Fold
	empty  *widget.Label

	when    *widget.Fold // the line that moves the calendar
	later   *widget.IconButton
	date    *calendar.DateField
	title   *widget.Label
	status  *widget.Label
	asking  *kit.Doing
	failing *widget.Fold
	failed  *widget.Label
}

// NewActivity makes the tab of what happened in a project or a group, or with "", in all.
func NewActivity(project string, st State) *Activity {
	as := st.Layout
	a := &Activity{Project: project, where: project, state: st, inks: map[string]int{}, filter: widget.NewTextField(), empty: label("", true),
		whose: widget.NewDropdown(nil), places: widget.NewDropdown(nil), mode: widget.NewSegmented("List", "Day", "Week", "Month"),
		title: label("", false), status: label("", true), asking: kit.NewDoing(false), failed: label("", false)}
	cols := []widget.GridColumn{{Title: "When", Width: 90, Fit: true}, {Title: "Who", Width: 120, Fit: true}, {Title: "What", Width: 110, Fit: true},
		{Title: "Ref", Width: 60, Fit: true}, {Title: "Title"}, {Title: "Project", Width: 120, Fit: true}}
	if a.one = slices.ContainsFunc(st.Projects, func(p home.Project) bool { return p.Path == project }); a.one {
		cols = cols[:5] // one project's has no column for it
	}
	a.grid = widget.NewDataGrid(cols...)
	a.grid.Row, a.grid.OnActivate = a.row, a.activate
	kit.Keep(a.grid)
	a.grid.Copy = func(i int) string {
		if i < 0 || i >= len(a.rows) {
			return ""
		}
		return a.address(a.rows[i])
	}
	a.blank = widget.NewFold(a.empty, true)
	over := widget.NewOverlay(a.grid)
	over.Add(a.blank, widget.AtCenter, geom.Point{})
	a.listed = over
	a.makeCalendars()
	a.pages = widget.NewPages(a.page())
	a.menu = widget.NewContextMenu(a.pages, nil)
	a.menu.Prepare = a.prepare
	a.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(a.acts) && a.acts[i] != nil {
			return a.acts[i](u)
		}
		return nil
	}

	a.filter.Placeholder, a.filter.Icon, a.filter.Clearable, a.filter.KeyHint = "Filter", icon.Search, true, "/"
	a.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { a.fill(u); return nil }
	a.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown {
			u.Focus(a.Focus())
		}
		return e.Key == input.KeyDown
	}
	a.whose.Label, a.whose.TypeToFind, a.whose.MaxWidth = "Who", true, 200
	a.whose.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		a.who = a.whos[i]
		a.again(u)
		return nil
	}
	a.places.Label, a.places.TypeToFind, a.places.MaxWidth = "Where", true, 260
	a.places.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		a.where = a.wheres[i]
		a.again(u)
		return nil
	}
	a.choice = widget.NewFold(a.places, false)
	a.choice.Axis = widget.Horizontal
	a.mode.Fit = true
	a.mode.SetSelected(int(as), nil)
	a.mode.OnChange = func(i int, u *gunim.UI) gunim.Intent { return a.turn(home.Layout(i), u) }

	a.failed.Color, a.failed.MaxLines, a.failed.Selectable = widget.FieldError, 4, true
	a.failing = widget.NewFold(a.failed, false)
	filters := gap(widget.Row(a.filter, a.whose, a.choice, a.mode), 10)
	filters.Grow(a.filter, 1)
	filters.Cross = widget.CrossCenter
	a.when = widget.NewFold(a.mover(), as != home.AsList)
	top := widget.NewBox(gap(widget.Column(filters, a.when, a.failing), 6))
	top.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 10, Top: 8, Bottom: 8})
	a.Pane = kit.NewPane(a.menu, top, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyF && e.Mods == input.ModControl {
			u.Focus(a.filter)
			return true
		}
		return false
	})
	return a
}

// Focus is what takes the keyboard as the pane shows.
func (a *Activity) Focus() gunim.Node {
	switch a.state.Layout {
	case home.AsList:
		return a.grid
	case home.AsMonth:
		return a.month
	case home.AsDay, home.AsWeek:
	}
	return a.days
}

// FocusFilter puts the keyboard in the filter.
func (a *Activity) FocusFilter(u *gunim.UI) { u.Focus(a.filter) }

// Set shows another state. The layout stays, as each tab has its own.
func (a *Activity) Set(st State, u *gunim.UI) {
	st.Layout = a.state.Layout
	a.state = st
	a.fill(u)
}

// Hear shows what [Look] found, unless something else has been asked for since.
func (a *Activity) Hear(h Happened, u *gunim.UI) {
	if h.Look != a.asked {
		return
	}
	a.past = h
	a.fill(u)
}

// again shows what another choice lets through, and asks for it.
func (a *Activity) again(u *gunim.UI) {
	a.Ask(a, u)
	a.fill(u)
}

// Ask asks for what the tab needs to show, unless it was asked for already since the list was updated. from is in the
// window, which the tab may not be yet.
func (a *Activity) Ask(from gunim.Node, u *gunim.UI) {
	want := Look{Tab: a.Project, Scope: home.Scope{Where: a.where, Mine: a.who == me}}
	if want.From, want.To = a.span(); a.state.Now.IsZero() || want.From.IsZero() || want == a.asked && a.after.Equal(a.state.Synced) {
		return
	}
	if a.asked, a.after = want, a.state.Synced; !u.Send(from, want) {
		a.asked = Look{}
	}
}

// events are those that the layout shows, of everyone, the newest first.
func (a *Activity) events() []model.Event {
	if a.state.Layout == home.AsList && a.who != me {
		return a.state.Events
	}
	return a.past.Events
}

// takes reports whether something that happened is let through.
func (a *Activity) takes(e model.Event) bool {
	switch {
	case !home.Within(e.Project, a.where):
		return false
	case a.who == me && !e.Mine, a.who != "" && a.who != me && a.who != e.Who:
		return false
	}
	ref := ""
	if e.Issue {
		ref = "#" + strconv.Itoa(e.IID)
	}
	mr := model.MR{Project: e.Project, Title: e.Title + " " + e.What + " " + ref, Author: e.Who}
	if !e.Issue {
		mr.IID = e.IID
	}
	return Filter{Words: a.filter.Text()}.fits(mr)
}

// fill shows what the choices let through. The row selected stays selected.
func (a *Activity) fill(u *gunim.UI) {
	a.offer(u)
	var found []model.Event
	for _, e := range a.events() {
		if a.takes(e) {
			found = append(found, e)
		}
	}
	waits := a.asked != a.past.Look
	if a.state.Layout == home.AsList {
		var was model.Event
		if i := a.grid.Selected(); i >= 0 && i < len(a.rows) {
			was = a.rows[i]
		}
		a.rows = found[:min(len(found), mostEvents)]
		a.grid.SetRows(len(a.rows), kit.In(a.grid, u))
		if at := slices.Index(a.rows, was); at >= 0 {
			a.grid.SetSelected(at, kit.In(a.grid, u))
		}
		switch {
		case a.who == me && waits || a.state.Synced.IsZero() && a.state.Syncing:
			a.empty.Text = "Loading recent activity from GitLab"
		case a.state.Synced.IsZero():
			a.empty.Text = "Not loaded yet"
		default:
			a.empty.Text = "No recent activity"
		}
		a.blank.SetOpen(len(a.rows) == 0, kit.In(a.blank, u))
	} else {
		a.draw(found, waits, u)
	}
	needs := a.state.Layout != home.AsList || a.who == me
	if fails := a.past.Failed; needs && len(fails) > 0 {
		a.failed.Text = kit.Shorten(strings.Join(fails, "\n"), 800)
		a.failing.SetOpen(true, u)
	} else {
		a.failing.SetOpen(false, u)
	}
	if u != nil {
		u.Invalidate()
	}
}

// offer fills the choices of who and where.
func (a *Activity) offer(u *gunim.UI) {
	names := map[string]bool{}
	for _, all := range [][]model.Event{a.state.Events, a.past.Events} {
		for _, e := range all {
			if !e.Mine && e.Who != "" && home.Within(e.Project, a.where) {
				names[e.Who] = true
			}
		}
	}
	if a.who != "" && a.who != me {
		names[a.who] = true
	}
	a.whos = []string{"", me}
	items := []widget.MenuItem{{Label: "Everyone", Icon: icon.Users}, {Label: "Me", Icon: icon.User}}
	for _, n := range sorted(names) {
		a.whos = append(a.whos, n)
		items = append(items, widget.MenuItem{Label: n, Break: len(items) == 2})
	}
	a.whose.SetItems(items)
	a.whose.SetSelected(slices.Index(a.whos, a.who), kit.In(a.whose, u))

	groups, projects := map[string]bool{}, map[string]bool{}
	for _, p := range a.state.Projects {
		if !home.Within(p.Path, a.Project) {
			continue
		}
		projects[p.Path] = true
		for g := path.Dir(p.Path); g != "." && g != a.Project; g = path.Dir(g) {
			groups[g] = true
		}
	}
	a.wheres = []string{a.Project}
	first := widget.MenuItem{Label: "All projects", Icon: icon.Inbox}
	if a.Project != "" {
		first = widget.MenuItem{Label: "All in " + path.Base(a.Project), Icon: icon.Folder}
	}
	items = []widget.MenuItem{first}
	for i, all := range []map[string]bool{groups, projects} {
		for n, at := range sorted(all) {
			a.wheres = append(a.wheres, at)
			items = append(items, widget.MenuItem{Label: at, Icon: []*icon.Icon{icon.Folder, icon.GitPullRequest}[i], Break: n == 0})
		}
	}
	if !slices.Contains(a.wheres, a.where) { // no longer followed
		a.where = a.Project
	}
	a.places.SetItems(items)
	a.places.SetSelected(slices.Index(a.wheres, a.where), kit.In(a.places, u))
	a.choice.SetOpen(len(projects) > 1, u)
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

func (a *Activity) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(a.rows) {
		return widget.GridRow{}, false
	}
	e := a.rows[i]
	cells := [][]widget.GridSpan{{{Text: ago(a.state.Now.Sub(e.At)), Faint: true}}, kit.PersonSpan(e.Who), {{Icon: sign(e), Ink: shade(e)}, {Text: " " + e.What}},
		{{Text: ref(e)}}, {{Text: e.Title}}, {{Text: path.Base(e.Project), Faint: true}}}
	if a.one {
		cells = cells[:5]
	}
	return widget.GridRow{Cells: cells, Dim: e.IID == 0}, true
}

// sign is the icon of what something is about, and ref its number as GitLab writes it, or "".
func sign(e model.Event) *icon.Icon {
	switch {
	case e.Issue:
		return icon.CircleDot
	case e.IID > 0:
		return icon.GitPullRequest
	}
	return icon.GitCommitHorizontal
}

// shade is the colour of what was done.
func shade(e model.Event) theme.Token[color.NRGBA] {
	switch what, _, _ := strings.Cut(e.What, " "); what {
	case "opened", "created", "approved", "reopened":
		return kit.Green
	case "merged":
		return kit.Violet
	case "closed", "deleted", "unapproved":
		return kit.Red
	case "commented", "reviewed":
		return kit.Teal
	case "pushed":
		return kit.Blue
	}
	return widget.Placeholder
}

func ref(e model.Event) string {
	switch {
	case e.IID == 0:
		return ""
	case e.Issue:
		return "#" + strconv.Itoa(e.IID)
	}
	return "!" + strconv.Itoa(e.IID)
}

// address is that of what something is about on the server, or "".
func (a *Activity) address(e model.Event) string {
	switch {
	case e.IID == 0 || e.Project == "":
		return e.Link
	case e.Issue:
		return a.state.Server + "/" + e.Project + "/-/issues/" + strconv.Itoa(e.IID)
	}
	return Address(a.state.Server, e.Project, e.IID)
}

// open opens what something is about: here if granska can show it, and else in GitLab.
func (a *Activity) open(e model.Event, u *gunim.UI) gunim.Intent {
	ad := a.address(e)
	switch {
	case ad == "":
		return nil
	case e.IID > 0 && !e.Issue:
		return Open{ad}
	case e.Issue && a.OpenIssue != nil && slices.ContainsFunc(a.state.Projects, func(p home.Project) bool { return p.Path == e.Project }):
		a.OpenIssue(e.Project, e.IID, u)
		return nil
	}
	return kit.Link{URL: ad, Sure: true}
}

func (a *Activity) activate(i int, u *gunim.UI) gunim.Intent {
	if i < 0 || i >= len(a.rows) {
		return nil
	}
	return a.open(a.rows[i], u)
}

// prepare sets the menu's items for what is under the pointer.
func (a *Activity) prepare(at geom.Point, _ *gunim.UI) bool {
	id := a.opens
	switch {
	case id != "":
	case a.state.Layout == home.AsList:
		i := a.grid.RowAt(at)
		return i >= 0 && i < len(a.rows) && a.offerOne(a.rows[i], nil)
	case a.state.Layout == home.AsMonth:
		id, _ = a.month.EventAt(at)
	default:
		id, _ = a.days.EventAt(at)
	}
	return a.offerWork(id)
}

// offerOne sets the menu's items for one thing that happened, after those it begins with, and reports whether it has any.
func (a *Activity) offerOne(e model.Event, begin []widget.MenuItem) bool {
	m := kit.Menu{Items: begin, Acts: make([]func(u *gunim.UI) gunim.Intent, len(begin))}
	if ad := a.address(e); ad != "" {
		what := "merge request"
		if e.Issue {
			what = "issue"
		}
		if e.IID > 0 {
			m.Add(widget.MenuItem{Label: "Open " + what, Icon: sign(e)}, func(u *gunim.UI) gunim.Intent { return a.open(e, u) })
		}
		m.Add(widget.MenuItem{Label: "Open in GitLab", Icon: icon.ExternalLink}, func(*gunim.UI) gunim.Intent { return kit.Link{URL: ad, Sure: true} })
		m.Add(widget.MenuItem{Label: "Copy link", Icon: icon.Link}, func(u *gunim.UI) gunim.Intent { u.SetClipboard(ad); return nil })
	}
	a.acts = m.Acts
	a.menu.SetItems(m.Items)
	return len(m.Items) > 0
}
