// Package issues shows a project's issues in a tab: a table, or a board of lists to drag them between; and one issue,
// with its comments, in a tab of its own.
package issues

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// State is what the tab shows.
type State struct {
	issues.View
	Now time.Time
}

// What the tab asks of the application, each about a project.
type (
	// Sync asks GitLab again.
	Sync struct{ Project string }
	// Show shows the issues as a list or as a board, and which board.
	Show struct {
		Project string
		AsBoard bool
		Kind    issues.Kind
		Board   int
	}
	// Move moves an issue to be the index-th of a list.
	Move struct {
		Project  string
		IID      int
		From, To string
		Index    int
	}
	// AddLane adds a list, and HideLane takes one away, by its key.
	AddLane struct {
		Project, Key string
	}
	HideLane struct {
		Project, Key string
	}
)

// Screen shows a project's issues.
type Screen struct {
	*kit.Pane
	// Open opens an issue in a tab of its own.
	Open func(is model.Issue, u *gunim.UI)
	// OpenAside opens one beside the board.
	OpenAside func(is model.Issue, u *gunim.UI)
	// Edit opens an issue to be written, beside the board or in a tab of its own, or with no IID a new one, which begins
	// as s says.
	Edit func(is model.Issue, s Start, aside bool, u *gunim.UI)

	project string
	state   State
	colour  map[string]string // of the labels, by name
	shut    bool              // the closed ones, in the list
	marked  int               // the issue open beside the board, or 0

	filter  *widget.TextField
	mode    *widget.Segmented
	kinds   *widget.Dropdown
	choices []Show // what kinds offers
	onBoard *widget.Fold
	pages   *widget.Pages
	grid    *widget.DataGrid
	menu    *widget.ContextMenu
	acts    []func(u *gunim.UI) gunim.Intent
	listed  gunim.Node
	blank   *widget.Fold
	empty   *widget.Label
	strip   *strip
	board   gunim.Node
	status  *widget.Label
	asking  *kit.Doing
	failing *widget.Fold
	failed  *widget.Label
	lanes   *widget.Palette
	offered []string      // the keys of the lists offered
	rows    []model.Issue // the table's; one with no IID is the heading of the closed ones
}

func label(words string, quiet bool) *widget.Label {
	l := widget.NewLabel(words)
	if l.MaxLines = 1; quiet {
		l.Color = widget.Placeholder
	}
	return l
}

func gap(f *widget.Flex, px float32) *widget.Flex {
	f.Gap = theme.Fixed(px)
	return f
}

// The table's columns.
const (
	colIID = iota
	colTitle
	colLabels
	colAssignees
	colMilestone
	colAuthor
	colUpdated
)

// New makes the tab of a project's issues.
func New(project string, st State) *Screen {
	s := &Screen{project: project, shut: true, filter: widget.NewTextField(), mode: widget.NewSegmented("List", "Board"), kinds: widget.NewDropdown(nil),
		empty: label("", true), strip: newStrip(), status: label("", true), asking: kit.NewDoing(false), failed: label("", false), lanes: widget.NewPalette()}
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	s.filter.Placeholder, s.filter.Icon, s.filter.Clearable, s.filter.KeyHint = "Filter", icon.Search, true, "/"
	s.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { s.fill(u); return nil }
	s.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown && !s.state.AsBoard {
			u.Focus(s.grid)
			return true
		}
		return false
	}
	s.mode.Fit = true
	s.mode.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		sh := s.shown()
		sh.AsBoard = i == 1
		s.state.AsBoard = sh.AsBoard
		s.turn(u)
		return sh
	}
	s.kinds.OnChange = func(i int, _ *gunim.UI) gunim.Intent { return s.choices[i] }
	s.lanes.Placeholder = "Add a list"
	s.lanes.OnPick = func(i int, _ *gunim.UI) gunim.Intent { return AddLane{s.project, s.offered[i]} }
	add := button(icon.Plus, "Add list…", s.addLane)
	s.onBoard = widget.NewFold(gap(widget.Row(s.kinds, add), 4), false)

	s.grid = widget.NewDataGrid(widget.GridColumn{Title: "Issue", Width: 70, Fit: true}, widget.GridColumn{Title: "Title"},
		widget.GridColumn{Title: "Labels", Width: 180}, widget.GridColumn{Title: "Assignees", Width: 150}, widget.GridColumn{Title: "Milestone", Width: 110},
		widget.GridColumn{Title: "Author", Width: 120, Fit: true}, widget.GridColumn{Title: "Updated", Width: 90, Fit: true, End: true})
	s.grid.Row, s.grid.OnActivate = s.row, s.activate
	s.grid.OnClick = func(i int, u *gunim.UI) gunim.Intent {
		if i >= 0 && i < len(s.rows) && s.rows[i].IID == 0 {
			return s.activate(i, u)
		}
		return nil
	}
	kit.Keep(s.grid)
	s.grid.Copy = func(i int) string {
		if i >= 0 && i < len(s.rows) {
			return s.rows[i].URL
		}
		return ""
	}
	s.menu = widget.NewContextMenu(s.grid, nil)
	s.menu.Prepare = func(at geom.Point, _ *gunim.UI) bool {
		i := s.grid.RowAt(at)
		if i < 0 || i >= len(s.rows) || s.rows[i].IID == 0 {
			return false
		}
		items, acts := s.offer(s.rows[i])
		items[0].Hint, items[1].Hint, items[3].Hint = "Enter", "e", "Ctrl+C"
		s.menu.SetItems(items)
		s.acts = acts
		return true
	}
	s.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(s.acts) {
			return s.acts[i](u)
		}
		return nil
	}
	nothing := widget.Column(s.empty)
	nothing.Cross = widget.CrossCenter
	s.blank = widget.NewFold(nothing, true)
	over := widget.NewOverlay(s.menu)
	over.Add(s.blank, widget.AtCenter, geom.Point{})
	s.listed = over
	s.board = widget.NewScrollBars(s.strip)
	s.pages = widget.NewPages(s.listed)

	s.failed.Color, s.failed.MaxLines, s.failed.Selectable = widget.FieldError, 3, true
	s.failing = widget.NewFold(s.failed, false)

	create := widget.NewButton("New issue")
	create.Icon, create.KeepFocus, create.Tooltip = icon.CirclePlus, true, "New issue (n)"
	create.OnClick = func(u *gunim.UI) gunim.Intent { s.write(model.Issue{}, issues.Open, u); return nil }
	what := gap(widget.Row(s.filter, s.mode, s.onBoard), 10)
	what.Grow(s.filter, 1)
	what.Cross = widget.CrossCenter
	space := widget.NewSpacer()
	tools := gap(widget.Row(create, space, s.status, s.asking, button(icon.RefreshCw, kit.KeySync.Tip(), func(*gunim.UI) gunim.Intent { return Sync{s.project} })), 10)
	tools.Grow(space, 1)
	tools.Cross = widget.CrossCenter
	top := widget.Column(&bars{what, tools}, s.failing)
	top.Cross = widget.CrossStretch
	bar := widget.NewBox(gap(top, 6))
	bar.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 10, Top: 8, Bottom: 8})
	s.Pane = kit.NewPane(s.pages, bar, s.keys)
	s.Set(st, nil)
	return s
}

// bars are the two halves of the bar over the issues, side by side, or one over the other where there is little room, as
// with an issue beside the board.
type bars struct{ left, right gunim.Node }

// Children implements [gunim.Composite].
func (b *bars) Children() []gunim.Node { return []gunim.Node{b.left, b.right} }

// Layout implements [gunim.Node].
func (b *bars) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	const gap, tools, least = 10, 400, 840
	w := c.Max.W
	row := func(i int, x, y, w float32) float32 {
		h := kids.At(i).Layout(gunim.Constraints{Min: geom.Sz(w, 0), Max: geom.Sz(w, c.Max.H)}).H
		kids.At(i).Place(geom.Pt(x, y))
		return h
	}
	if w >= least {
		return geom.Sz(w, max(row(0, 0, 0, w-tools-gap), row(1, w-tools, 0, tools)))
	}
	h := row(0, 0, 0, w) + 6
	return geom.Sz(w, h+row(1, 0, h, w))
}

// Paint implements [gunim.Node].
func (b *bars) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
	kids.At(1).Paint(p)
}

// Project is the project whose issues show.
func (s *Screen) Project() string { return s.project }

// Focus is what takes the keyboard as the tab shows.
func (s *Screen) Focus() gunim.Node {
	if s.state.AsBoard {
		return s.filter
	}
	return s.grid
}

// FocusFilter puts the keyboard in the filter.
func (s *Screen) FocusFilter(u *gunim.UI) { u.Focus(s.filter) }

// shown is how the issues are shown now.
func (s *Screen) shown() Show {
	return Show{Project: s.project, AsBoard: s.state.AsBoard, Kind: s.state.Kind, Board: s.state.Board}
}

// Set shows another state.
func (s *Screen) Set(st State, u *gunim.UI) {
	s.state = st
	s.colour = map[string]string{}
	for _, l := range st.Labels {
		s.colour[l.Name] = l.Color
	}
	s.choices = s.choices[:0]
	var items []widget.MenuItem
	at := 0
	for _, b := range st.Boards {
		name := b.Name
		if name == "" {
			name = "Board"
		}
		if st.Kind == issues.Labels && (b.ID == st.Board || st.Board == 0 && len(s.choices) == 0) {
			at = len(s.choices)
		}
		s.choices = append(s.choices, Show{Project: s.project, AsBoard: true, Kind: issues.Labels, Board: b.ID})
		items = append(items, widget.MenuItem{Label: name, Icon: icon.Kanban})
	}
	if len(st.Boards) == 0 {
		s.choices = append(s.choices, Show{Project: s.project, AsBoard: true, Kind: issues.Labels})
		items = append(items, widget.MenuItem{Label: "By label", Icon: icon.Tags})
	}
	for _, k := range []struct {
		kind  issues.Kind
		label string
		icon  *icon.Icon
	}{{issues.Assignees, "By assignee", icon.Users}, {issues.Milestones, "By milestone", icon.Milestone}} {
		if st.Kind == k.kind {
			at = len(s.choices)
		}
		s.choices = append(s.choices, Show{Project: s.project, AsBoard: true, Kind: k.kind})
		items = append(items, widget.MenuItem{Label: k.label, Icon: k.icon})
	}
	s.kinds.SetItems(items)
	s.kinds.SetSelected(at, u)
	switch {
	case st.Syncing && st.Synced.IsZero():
		s.status.Text = ""
	case st.Synced.IsZero():
		s.status.Text = "Not updated yet"
	default:
		s.status.Text = "Updated " + kit.Ago(st.Now.Sub(st.Synced))
	}
	asking := ""
	if st.Syncing {
		asking = "Updating"
	}
	s.asking.Set(asking, u)
	if s.failing.SetOpen(st.Failed != "", u); st.Failed != "" {
		s.failed.Text = st.Failed
	}
	s.turn(u)
	s.fill(u)
}

// turn shows the list or the board, as the state says.
func (s *Screen) turn(u *gunim.UI) {
	mode := 0
	if s.state.AsBoard {
		mode = 1
	}
	s.mode.SetSelected(mode, u)
	s.onBoard.SetOpen(s.state.AsBoard, u)
	page, from := s.listed, geom.Pt(-1, 0)
	if s.state.AsBoard {
		page, from = s.board, geom.Pt(1, 0)
	}
	s.pages.Show(page, from, u)
}

// fits reports whether an issue has the words of the filter.
func (s *Screen) fits(is model.Issue) bool {
	words := strings.Fields(strings.ToLower(s.filter.Text()))
	if len(words) == 0 {
		return true
	}
	all := "#" + strconv.Itoa(is.IID) + " " + is.Title + " " + is.Author + " " + strings.Join(is.Labels, " ")
	for _, p := range is.Assignees {
		all += " " + p.Name + " " + p.Username
	}
	if is.Milestone != nil {
		all += " " + is.Milestone.Title
	}
	all = strings.ToLower(all)
	for _, w := range words {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

// fill shows the issues that fit the filter. The row selected stays selected.
func (s *Screen) fill(u *gunim.UI) {
	was := -1
	if i := s.grid.Selected(); i >= 0 && i < len(s.rows) {
		was = s.rows[i].IID
	}
	s.rows = s.rows[:0]
	for _, is := range s.state.Open {
		if s.fits(is) {
			s.rows = append(s.rows, is)
		}
	}
	var closed []model.Issue
	for _, is := range s.state.Closed {
		if s.fits(is) {
			closed = append(closed, is)
		}
	}
	if len(closed) > 0 {
		if s.rows = append(s.rows, model.Issue{Title: "Recently closed"}); !s.shut {
			s.rows = append(s.rows, closed...)
		}
	}
	switch {
	case s.state.Synced.IsZero() && s.state.Syncing:
		s.empty.Text = "Loading issues from GitLab"
	case s.state.Synced.IsZero():
		s.empty.Text = "Not loaded yet"
	default:
		s.empty.Text = "No issues"
	}
	in := held(s.grid, u)
	s.grid.SetRows(len(s.rows), in)
	s.blank.SetOpen(len(s.rows) == 0, in)
	at := slices.IndexFunc(s.rows, func(is model.Issue) bool { return is.IID == was })
	switch {
	case at >= 0:
		s.grid.SetSelected(at, in)
	case len(s.rows) > 0:
		s.grid.SetSelected(0, in)
	}
	lanes := make([]issues.Lane, len(s.state.Lanes))
	for i, l := range s.state.Lanes {
		lanes[i] = l
		lanes[i].Issues = slices.DeleteFunc(slices.Clone(l.Issues), func(is model.Issue) bool { return !s.fits(is) })
	}
	s.strip.set(s, lanes, u)
	if u != nil {
		u.Invalidate()
	}
}

func (s *Screen) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(s.rows) {
		return widget.GridRow{}, false
	}
	is := s.rows[i]
	if is.IID == 0 {
		ic := icon.CircleCheck
		if s.shut {
			ic = icon.ChevronRight
		}
		return widget.GridRow{Span: true, Cells: [][]widget.GridSpan{{{Icon: ic, Text: is.Title, Face: widget.MediumFont}}}}, true
	}
	cells := make([][]widget.GridSpan, colUpdated+1)
	ic, ink := icon.CircleDot, kit.Green
	if is.Task {
		ic = icon.Square
	}
	if is.State == "closed" {
		ic, ink = icon.CircleCheck, kit.Violet
	}
	cells[colIID] = []widget.GridSpan{{Icon: ic, Ink: ink, Text: "#" + strconv.Itoa(is.IID)}}
	cells[colTitle] = []widget.GridSpan{{Text: is.Title}}
	cells[colLabels] = kit.TagSpans(is.Labels, s.colour)
	for n, p := range is.Assignees {
		if n > 0 {
			cells[colAssignees] = append(cells[colAssignees], widget.GridSpan{Text: "  "})
		}
		cells[colAssignees] = append(cells[colAssignees], kit.PersonSpan(p.Name)...)
	}
	if is.Milestone != nil {
		cells[colMilestone] = []widget.GridSpan{{Icon: icon.Milestone, Ink: kit.Teal}, {Text: " " + is.Milestone.Title}}
	}
	cells[colAuthor] = kit.PersonSpan(is.Author)
	if !is.Updated.IsZero() {
		cells[colUpdated] = []widget.GridSpan{{Text: kit.Ago(s.state.Now.Sub(is.Updated)), Faint: true}}
	}
	return widget.GridRow{Cells: cells, Dim: is.State == "closed"}, true
}

// activate opens an issue, or folds the closed ones.
func (s *Screen) activate(i int, u *gunim.UI) gunim.Intent {
	if i < 0 || i >= len(s.rows) {
		return nil
	}
	if s.rows[i].IID == 0 {
		s.shut = !s.shut
		s.fill(u)
		return nil
	}
	s.open(s.rows[i], u)
	return nil
}

func (s *Screen) open(is model.Issue, u *gunim.UI) {
	if s.Open != nil {
		s.Open(is, u)
	}
}

func (s *Screen) openAside(is model.Issue, u *gunim.UI) {
	if s.OpenAside != nil {
		s.OpenAside(is, u)
	}
}

// Mark marks the issue that is open beside the board, or none for 0.
func (s *Screen) Mark(iid int, u *gunim.UI) {
	if iid != s.marked {
		s.marked = iid
		if u.Holds(s) {
			u.Invalidate()
		}
	}
}

// write opens an issue to be written, or with none a new one in a lane.
func (s *Screen) write(is model.Issue, lane string, u *gunim.UI) {
	if s.Edit == nil || s.state.Synced.IsZero() { // what an issue may be given isn't known yet
		return
	}
	start := Start{c: Choices{s.colour, s.state.People, s.state.Stones}}
	if is.IID == 0 {
		start.was = issues.In(lane)
	}
	s.Edit(is, start, s.state.AsBoard, u)
}

// offer is the menu for an issue, and what its items do.
func (s *Screen) offer(is model.Issue) ([]widget.MenuItem, []func(u *gunim.UI) gunim.Intent) {
	acts := []func(u *gunim.UI) gunim.Intent{
		func(u *gunim.UI) gunim.Intent { s.open(is, u); return nil },
		func(u *gunim.UI) gunim.Intent { s.write(is, "", u); return nil },
		func(*gunim.UI) gunim.Intent { return kit.Link{URL: is.URL, Sure: true} },
		func(u *gunim.UI) gunim.Intent { u.SetClipboard(is.URL); return nil },
		func(u *gunim.UI) gunim.Intent {
			u.SetClipboard("#" + strconv.Itoa(is.IID) + " " + is.Title)
			return nil
		},
	}
	return []widget.MenuItem{{Label: "Open", Icon: icon.CircleDot}, {Label: "Edit", Icon: icon.Pencil}, {Label: "Open in GitLab", Icon: icon.ExternalLink},
		{Label: "Copy link", Icon: icon.Link, Break: true}, {Label: "Copy number and title", Icon: icon.Copy}}, acts
}

// laneTitle is the title of a list.
func (s *Screen) laneTitle(key string) string {
	for _, l := range s.state.Lanes {
		if l.Key == key {
			return l.Title
		}
	}
	return ""
}

// moved is a card let go over a list, at the index-th place of those shown there, which the filter may have left out
// some of.
func (s *Screen) moved(c carried, to string, index int) gunim.Intent {
	i := slices.IndexFunc(s.state.Lanes, func(l issues.Lane) bool { return l.Key == to })
	if i < 0 {
		return nil
	}
	not := func(is model.Issue) bool { return is.IID == c.IID }
	all := slices.DeleteFunc(slices.Clone(s.state.Lanes[i].Issues), not)
	shown := slices.DeleteFunc(slices.Clone(all), func(is model.Issue) bool { return !s.fits(is) })
	place := func(is model.Issue) int {
		return slices.IndexFunc(all, func(o model.Issue) bool { return o.IID == is.IID })
	}
	switch {
	case index < len(shown):
		index = place(shown[index])
	case len(shown) > 0:
		index = place(shown[len(shown)-1]) + 1
	default:
		index = 0
	}
	return Move{Project: s.project, IID: c.IID, From: c.From, To: to, Index: index}
}

// addLane offers the lists that the board hasn't got.
func (s *Screen) addLane(u *gunim.UI) gunim.Intent {
	there := map[string]bool{}
	for _, l := range s.state.Lanes {
		there[l.Key] = true
	}
	s.offered = s.offered[:0]
	var items []widget.PaletteItem
	offer := func(key, title, detail string, ic *icon.Icon) {
		if !there[key] {
			s.offered = append(s.offered, key)
			items = append(items, widget.PaletteItem{Title: title, Detail: detail, Icon: ic, Key: widget.Key(key)})
		}
	}
	switch s.state.Kind {
	case issues.Labels:
		for _, l := range s.state.Labels {
			offer("l:"+l.Name, l.Name, "Adds a list to the board in GitLab, for everyone", icon.Tags)
		}
	case issues.Assignees:
		for _, p := range s.state.People {
			offer("a:"+strconv.Itoa(p.ID), p.Name, "@"+p.Username, icon.Users)
		}
	case issues.Milestones:
		for _, m := range s.state.Stones {
			offer("m:"+strconv.Itoa(m.ID), m.Title, m.Due, icon.Milestone)
		}
	}
	s.lanes.Status = ""
	if len(items) == 0 {
		s.lanes.Status = "All available lists are already on the board"
	}
	at, _ := u.Bounds(s)
	s.lanes.Open(s, geom.Rc(0, 40, at.Size().W, 0), u)
	s.lanes.SetItems(items, u)
	return nil
}

// keys are the tab's own: F5 asks GitLab again.
func (s *Screen) keys(e input.KeyPress, u *gunim.UI) bool {
	switch {
	case e.Key == input.KeyF5 && e.Mods == 0:
		u.Send(s, Sync{s.project})
	case e.Key == input.KeyF && e.Mods == input.ModControl:
		u.Focus(s.filter)
	default:
		return false
	}
	return true
}

// Handle implements [gunim.Handler]: what is typed where nothing takes it.
func (s *Screen) Handle(e input.Event, u *gunim.UI) bool {
	switch kit.Types(e) {
	case "/":
		u.Focus(s.filter)
	case "b":
		s.mode.SetSelected(1-s.mode.Selected(), u)
		u.Send(s, s.mode.OnChange(s.mode.Selected(), u))
	case "n":
		s.write(model.Issue{}, issues.Open, u)
	case "e":
		if i := s.grid.Selected(); !s.state.AsBoard && i >= 0 && i < len(s.rows) && s.rows[i].IID != 0 {
			s.write(s.rows[i], "", u)
		}
	default:
		return false
	}
	return true
}

// Title is the name of a project's issues tab.
func Title(project string) string { return "Issues · " + path.Base(project) }
