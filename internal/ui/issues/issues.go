// Package issues is the screen with a project's issues: a list, or a board of lanes to drag them between.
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
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// State is what the screen shows.
type State struct {
	issues.View
	Now time.Time
}

// What the screen asks of the application.
type (
	// Back goes back to the merge requests.
	Back struct{}
	// Sync asks GitLab again.
	Sync struct{}
	// Show shows the issues as a list or as a board, and which board.
	Show struct {
		AsBoard bool
		Kind    issues.Kind
		Board   int
	}
	// Move moves an issue to be the index-th of a lane.
	Move struct {
		IID      int
		From, To string
		Index    int
	}
	// AddLane adds a lane, and HideLane takes one away, by its key.
	AddLane  struct{ Key string }
	HideLane struct{ Key string }
)

// Screen shows the issues.
type Screen struct {
	kit.Page
	state  State
	colour map[string]string // of the labels, by name
	shut   bool              // the closed ones, in the list

	filter  *widget.TextField
	mode    *widget.Segmented
	kinds   *widget.Dropdown
	choices []Show // what kinds offers
	onBoard *widget.Fold
	pages   *widget.Pages
	list    *widget.Tree
	listed  gunim.Node
	blank   *widget.Fold
	empty   *widget.Label
	strip   *strip
	board   gunim.Node
	title   *widget.Label
	status  *widget.Label
	asking  *kit.Doing
	failing *widget.Fold
	failed  *widget.Label
	toasts  *widget.Toasts
	lanes   *widget.Palette
	offered []string // the keys of the lanes offered
	rows    map[widget.Key]model.Issue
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

// New makes the screen.
func New(st State) *Screen {
	s := &Screen{shut: true, filter: widget.NewTextField(), mode: widget.NewSegmented("List", "Board"), kinds: widget.NewDropdown(nil), list: widget.NewTree(),
		empty: label("", true), strip: newStrip(), title: label("", false), status: label("", true), asking: kit.NewDoing(false), failed: label("", false),
		toasts: widget.NewToasts(), lanes: widget.NewPalette(), rows: map[widget.Key]model.Issue{}}
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	s.filter.Placeholder, s.filter.Icon, s.filter.Clearable, s.filter.KeyHint = "Filter", icon.Search, true, "/"
	s.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { s.fill(u); return nil }
	s.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown && !s.state.AsBoard {
			u.Focus(s.list)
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
	s.lanes.OnPick = func(i int, _ *gunim.UI) gunim.Intent { return AddLane{s.offered[i]} }
	add := button(icon.Plus, "Add list…", s.addLane)
	s.onBoard = widget.NewFold(gap(widget.Row(s.kinds, add), 4), false)

	s.list.Item = s.item
	s.list.OnActivate = s.open
	s.list.DoubleClick = true
	nothing := widget.Column(s.empty)
	nothing.Cross = widget.CrossCenter
	s.blank = widget.NewFold(nothing, true)
	over := widget.NewOverlay(s.list)
	over.Add(s.blank, widget.AtCenter, geom.Point{})
	s.listed = over
	s.board = widget.NewScrollBars(s.strip)
	s.pages = widget.NewPages(s.listed)

	s.failed.Color, s.failed.MaxLines, s.failed.Selectable = widget.FieldError, 3, true
	s.failing = widget.NewFold(s.failed, false)

	s.title.Face = widget.MediumFont
	tools := widget.Row(button(icon.RefreshCw, kit.KeySync.Tip(), widget.Sends(Sync{})), kit.HelpButton(s.help))
	back := button(icon.ArrowLeft, "Back to merge requests (Alt+Left)", widget.Sends(Back{}))
	bar := widget.Row(back, s.title, s.status, s.asking, gap(tools, 2))
	bar.Grow(s.status, 1)
	bar.Cross = widget.CrossCenter
	head := widget.NewBox(gap(bar, 12))
	head.Padding = theme.Fixed(geom.Insets{Left: 8, Right: 12, Top: 8, Bottom: 8})
	head.Fill, head.Edge, head.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom

	filters := widget.Row(s.filter, s.mode, s.onBoard)
	filters.Grow(s.filter, 1)
	filters.Cross = widget.CrossCenter
	body := widget.Column(gap(filters, 10), s.failing, s.pages)
	body.Cross = widget.CrossStretch
	body.Grow(s.pages, 1)
	inner := widget.NewBox(gap(body, 10))
	inner.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 12, Top: 12, Bottom: 10})
	layered := widget.NewOverlay(inner)
	layered.Add(s.toasts, widget.AtBottomRight, geom.Pt(-16, -16))
	all := gap(widget.Column(head, layered), 0)
	all.Cross = widget.CrossStretch
	all.Grow(layered, 1)
	s.Page = kit.NewPage(all)
	s.Set(st, nil)
	return s
}

// shown is how the issues are shown now.
func (s *Screen) shown() Show {
	return Show{AsBoard: s.state.AsBoard, Kind: s.state.Kind, Board: s.state.Board}
}

// Set shows another state.
func (s *Screen) Set(st State, u *gunim.UI) {
	s.state = st
	s.colour = map[string]string{}
	for _, l := range st.Labels {
		s.colour[l.Name] = l.Color
	}
	s.title.Text = "Issues in " + path.Base(st.Project)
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
		s.choices = append(s.choices, Show{AsBoard: true, Kind: issues.Labels, Board: b.ID})
		items = append(items, widget.MenuItem{Label: name, Icon: icon.Kanban})
	}
	if len(st.Boards) == 0 {
		s.choices = append(s.choices, Show{AsBoard: true, Kind: issues.Labels})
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
		s.choices = append(s.choices, Show{AsBoard: true, Kind: k.kind})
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
	all := "#" + strconv.Itoa(is.IID) + " " + is.Title + " " + strings.Join(is.Labels, " ")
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

// fill shows the issues that fit the filter.
func (s *Screen) fill(u *gunim.UI) {
	clear(s.rows)
	var keys []widget.Key
	for _, is := range s.state.Open {
		if s.fits(is) {
			k := widget.Key("i" + strconv.Itoa(is.IID))
			s.rows[k] = is
			keys = append(keys, k)
		}
	}
	var closed []widget.Key
	for _, is := range s.state.Closed {
		if s.fits(is) {
			k := widget.Key("i" + strconv.Itoa(is.IID))
			s.rows[k] = is
			closed = append(closed, k)
		}
	}
	if len(closed) > 0 {
		if keys = append(keys, "closed"); !s.shut {
			keys = append(keys, closed...)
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
	s.list.SetKeys(keys, held(s.list, u))
	s.blank.SetOpen(len(keys) == 0, u)
	if _, ok := s.list.Cursor(); !ok && len(keys) > 0 {
		s.list.SetCursor(keys[0], nil)
	}
	lanes := make([]issues.Lane, len(s.state.Lanes))
	for i, l := range s.state.Lanes {
		lanes[i] = l
		lanes[i].Issues = slices.DeleteFunc(slices.Clone(l.Issues), func(is model.Issue) bool { return !s.fits(is) })
	}
	s.strip.set(s, lanes, u)
}

func (s *Screen) item(k widget.Key) widget.TreeItem {
	if k == "closed" {
		return widget.TreeItem{Text: "Recently closed", Branch: true, Open: !s.shut, Face: widget.MediumFont, Icon: icon.CircleCheck}
	}
	is := s.rows[k]
	it := widget.TreeItem{Text: "#" + strconv.Itoa(is.IID) + "  " + is.Title, Icon: icon.CircleDot}
	if is.State == "closed" {
		it.Icon, it.Depth, it.Faint = icon.CircleCheck, 1, true
	}
	var about []string
	if len(is.Labels) > 0 {
		about = append(about, strings.Join(is.Labels, ", "))
	}
	for _, p := range is.Assignees {
		about = append(about, p.Name)
	}
	if is.Milestone != nil {
		about = append(about, is.Milestone.Title)
	}
	it.Detail = strings.Join(about, " · ")
	return it
}

// open opens an issue in GitLab, or folds the closed ones.
func (s *Screen) open(k widget.Key, u *gunim.UI) gunim.Intent {
	if k == "closed" {
		s.shut = !s.shut
		s.fill(u)
		return nil
	}
	if is, ok := s.rows[k]; ok {
		return kit.Link{URL: is.URL}
	}
	return nil
}

// laneTitle is the title of a lane.
func (s *Screen) laneTitle(key string) string {
	for _, l := range s.state.Lanes {
		if l.Key == key {
			return l.Title
		}
	}
	return ""
}

// moved is a card let go over a lane, at the index-th place of those shown there, which the filter may have left out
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
	return Move{IID: c.IID, From: c.From, To: to, Index: index}
}

// addLane offers the lanes that the board hasn't got.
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
	s.lanes.Open(s, geom.Rc(0, 90, at.Size().W, 0), u)
	s.lanes.SetItems(items, u)
	return nil
}

// KeyFirst implements [gunim.KeyFirst].
func (s *Screen) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	switch {
	case e.Key == input.KeyF5:
		u.Send(s, Sync{})
	case e.Key == input.KeyF1:
		s.help(u)
	case e.Key == input.KeyLeft && e.Mods == input.ModAlt:
		u.Send(s, Back{})
	default:
		return false
	}
	return true
}

func (s *Screen) help(u *gunim.UI) { s.Help(s, kit.Issues, u) }

// Handle implements [gunim.Handler]: what is typed where nothing takes it.
func (s *Screen) Handle(e input.Event, u *gunim.UI) bool {
	switch kit.Types(e) {
	case "/":
		u.Focus(s.filter)
	case "?":
		s.help(u)
	case "b":
		s.mode.SetSelected(1-s.mode.Selected(), u)
		u.Send(s, s.mode.OnChange(s.mode.Selected(), u))
	default:
		return false
	}
	return true
}

// CatchKey implements [gunim.KeyCatcher], for when nothing has the keyboard.
func (s *Screen) CatchKey(e input.Event, u *gunim.UI) bool {
	k, ok := e.(input.KeyPress)
	return ok && s.KeyFirst(k, u) || s.Handle(e, u)
}

// Register makes the screen known to a window under the name issues.
func Register(w *gunim.Window) {
	const name = "issues"
	first := true
	gunim.RegisterView(w, name, func(st State) *Screen { first = true; return New(st) }, func(s *Screen, st State, u *gunim.UI) {
		if first {
			first = false
			u.SetTitle("granska")
			u.FocusFirstLaidOut(s.filter)
		}
		s.Set(st, u)
	})
	gunim.RegisterPatch(w, name, func(s *Screen, t kit.Told, u *gunim.UI) { kit.Tell(s.toasts, t, u) })
}
