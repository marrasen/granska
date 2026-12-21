package shell

import (
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/model"
	homeui "github.com/marrasen/granska/internal/ui/home"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"
)

// The desk's tabs are the projects and, for a project or with no project for all, one of these, as "mrs:group/app".
// An issue's is "issue:group/app#12".
const (
	ProjectsTab = "projects"
	issueTab    = "issue"
)

// Tab is the name of a project's tab of a kind: [homeui.TabRequests], [homeui.TabActivity] or [homeui.TabIssues].
func Tab(what, project string) string { return what + ":" + project }

// IssueTab is the name of an issue's tab.
func IssueTab(project string, iid int) string {
	return issueTab + ":" + project + "#" + strconv.Itoa(iid)
}

// ParseTab reads a tab's name: its kind, project and, for an issue, the issue's number.
func ParseTab(id string) (what, project string, iid int) {
	what, project, _ = strings.Cut(id, ":")
	if what == issueTab {
		i := strings.LastIndexByte(project, '#')
		if i < 0 {
			return "", "", 0
		}
		iid, _ = strconv.Atoi(project[i+1:])
		project = project[:i]
	}
	return what, project, iid
}

// Known reports whether the desk can show a tab, as for a layout kept from before.
func Known(id string) bool {
	what, project, iid := ParseTab(id)
	switch what {
	case ProjectsTab:
		return true
	case homeui.TabRequests, homeui.TabActivity:
		return true
	case homeui.TabIssues:
		return project != ""
	case issueTab:
		return project != "" && iid > 0
	}
	return false
}

// DeskLayout is the layout the desk opens with the first time: the projects at the left, and the merge requests to
// review in all of them.
func DeskLayout() dock.Layout {
	l := dock.NewLayout(true, ProjectsTab, Tab(homeui.TabRequests, ""))
	l.Move(Tab(homeui.TabRequests, ""), dock.Target{At: ProjectsTab, Side: dock.Right})
	if p := l.Parent(l.GroupOf(ProjectsTab).ID); p != nil {
		l.SetShare(p.ID, left)
	}
	l.Show(Tab(homeui.TabRequests, ""))
	return l
}

// DeskState is what a window of the desk shows.
type DeskState struct {
	Home   homeui.State
	Layout dock.Layout
}

// What the desk asks of the application, besides what its tabs and the dock ask.
type (
	// OpenTab opens a tab, or brings it to the front, in window Win, by the tab Near, which the keys were in last. With
	// Aside it opens in a split to the right of Near, in place of the one that was opened there before, and with Instead
	// in the place of Near, which closes. With Edit, an issue's is written as it shows.
	OpenTab struct {
		ID             string
		Win            int
		Near           string
		Aside, Instead bool
		Edit           *issuesui.Start
	}
	// Board is a project's issues as they are now, for its tab.
	Board struct {
		Project string
		State   issuesui.State
	}
)

// Desk is what the main window shows once there is a token, and the windows that its tabs are dragged out to.
type Desk struct {
	kit.Page
	win     int
	state   homeui.State
	layout  dock.Layout
	shown   string // the layout as it was set last
	want    string // a tab to put the keys in once it shows
	dock    *dock.Dock
	panes   map[string]gunim.Node
	boards  map[string]issuesui.State
	threads map[string]issuesui.Thread
	seen    map[string]model.Issue // the issues that tabs were opened for, by their tabs
	from    map[string]string      // the tabs that tabs were opened from

	drafts   issuesui.Drafts
	projects *homeui.Projects
	status   *widget.Label
	asking   *kit.Doing
	failing  *widget.Fold
	failed   *widget.Label
	toasts   *widget.Toasts
	choices  *widget.Palette
	offered  []model.Project
}

// focusing is a tab that says what to put the keys in.
type focusing interface{ Focus() gunim.Node }

// filtering is a tab with a filter.
type filtering interface{ FocusFilter(u *gunim.UI) }

// NewDesk makes the desk of window win, 0 being the main window, with what is written of issues in every window.
func NewDesk(win int, st DeskState, kept *issuesui.Kept) *Desk {
	d := &Desk{win: win, dock: dock.NewDock(win), panes: map[string]gunim.Node{}, boards: map[string]issuesui.State{}, threads: map[string]issuesui.Thread{},
		seen: map[string]model.Issue{}, from: map[string]string{}, projects: homeui.NewProjects(), status: widget.NewLabel(""), asking: kit.NewDoing(false), failed: widget.NewLabel(""),
		toasts: widget.NewToasts(), choices: widget.NewPalette()}
	d.drafts.Kept, d.drafts.Win, d.drafts.On, d.drafts.Tell, d.drafts.Made = kept, win, d, d.tell, d.made
	d.status.Color, d.status.MaxLines = widget.Placeholder, 1
	d.failed.Color, d.failed.MaxLines, d.failed.Selectable = widget.FieldError, 4, true
	d.failing = widget.NewFold(d.failed, false)
	d.projects.Open = func(project, what string, u *gunim.UI) { d.open(Tab(what, project), u) }
	d.choices.Placeholder = "Search projects to follow"
	d.choices.OnPick = func(i int, _ *gunim.UI) gunim.Intent { return homeui.Add{Project: d.offered[i]} }

	d.dock.Content, d.dock.Face, d.dock.Keys, d.dock.TabMenu, d.dock.CloseKey = d.pane, d.face, true, true, "Ctrl+W"
	d.dock.OnChange = func(c dock.Change, u *gunim.UI) gunim.Intent {
		switch c := c.(type) {
		case dock.Show:
			d.focus(c.ID, u)
		case dock.Detach:
			if n := d.layout.Node(c.ID); n != nil && slices.Contains(n.Items(), ProjectsTab) {
				d.dock.SetLayout(d.layout, u) // the projects stay in the main window
				return nil
			}
		}
		return c
	}
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	tools := widget.Row(button(icon.Plus, "Follow a project…", func(u *gunim.UI) gunim.Intent { d.choose(u); return nil }),
		button(icon.RefreshCw, kit.KeySync.Tip(), widget.Sends(homeui.Sync{})), button(icon.Settings, "Settings (server, token and folder)", widget.Sends(homeui.Settings{})),
		kit.HelpButton(d.help))
	tools.Gap = theme.Fixed[float32](2)
	title := widget.NewLabel("granska")
	title.Face = widget.MediumFont
	bar := widget.Row(title, d.status, d.asking, tools)
	bar.Grow(d.status, 1)
	bar.Gap, bar.Cross = theme.Fixed[float32](12), widget.CrossCenter
	head := widget.NewBox(widget.Column(bar, d.failing))
	head.Padding = theme.Fixed(geom.Insets{Left: 16, Right: 12, Top: 6, Bottom: 6})
	head.Fill, head.Edge, head.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom
	ground := widget.NewBox(d.dock)
	ground.Padding = theme.Fixed(geom.Insets{Left: 6, Right: 6, Top: 6, Bottom: 6})
	over := widget.NewOverlay(ground)
	over.Add(d.toasts, widget.AtBottomRight, geom.Pt(-16, -16))
	all := widget.Column(head, over)
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	all.Grow(over, 1)
	d.Page = kit.NewPage(all)
	d.Set(st, nil)
	return d
}

// Set shows another state.
func (d *Desk) Set(st DeskState, u *gunim.UI) {
	d.state = st.Home
	if now := marshal(st.Layout); now != d.shown {
		on := d.dock.Active()
		pane := d.layout.GroupOf(on)
		d.shown, d.layout = now, st.Layout
		d.dock.SetLayout(st.Layout, u)
		mine := map[string]bool{}
		for _, id := range st.Layout.Items() {
			if w, ok := st.Layout.Where(id); ok && w == d.win {
				mine[id] = true
			}
		}
		for id := range d.panes {
			if !mine[id] {
				delete(d.panes, id)
			}
		}
		if d.want != "" && mine[d.want] {
			d.focus(d.want, u)
			d.want = ""
		} else if u != nil && pane != nil && !mine[on] {
			d.back(pane.ID, d.from[on], u)
		}
		d.mark(u)
	}
	for _, n := range d.panes {
		if v, ok := n.(*issuesui.Detail); ok {
			if s, ok := d.drafts.Take(v.Key()); ok {
				v.Edit(s, kit.In(v, u))
			}
		}
	}
	h := st.Home
	switch {
	case !h.Synced.IsZero():
		d.status.Text = "Updated " + kit.Ago(h.Now.Sub(h.Synced))
	case len(h.Projects) > 0:
		d.status.Text = "Not updated yet"
	}
	asking := ""
	if h.Syncing {
		asking = "Updating"
	}
	d.asking.Set(asking, u)
	var failed []string
	for _, p := range h.Projects {
		if p.Failed != "" {
			failed = append(failed, "Couldn't load "+p.Path+", so the lists may be incomplete. "+kit.Shorten(p.Failed, 250))
		}
		if p.Silent != "" {
			failed = append(failed, "Couldn't load recent activity in "+p.Path+". "+kit.Shorten(p.Silent, 250))
		}
	}
	if d.failing.SetOpen(len(failed) > 0, u); len(failed) > 0 {
		d.failed.Text = strings.Join(failed, "\n")
	}
	d.projects.Set(h, u)
	for _, n := range d.panes {
		switch n := n.(type) {
		case *homeui.Requests:
			n.Set(h, u)
		case *homeui.Activity:
			n.Set(h, u)
		}
	}
	if u != nil {
		for _, id := range d.layout.Shown(d.win) {
			if what, _, _ := ParseTab(id); what == homeui.TabActivity {
				if a, ok := d.pane(id).(*homeui.Activity); ok {
					a.Ask(d, u)
				}
			}
		}
		u.Invalidate()
	}
}

// open opens a tab, or brings it to the front.
func (d *Desk) open(id string, u *gunim.UI) {
	d.ask(OpenTab{ID: id, Win: d.win, Near: d.dock.Active()}, u)
}

func (d *Desk) ask(in OpenTab, u *gunim.UI) {
	id := in.ID
	d.want = id
	if d.layout.Node(id) != nil {
		if w, ok := d.layout.Where(id); ok && w == d.win {
			d.focus(id, u)
			d.want = ""
		}
	}
	if d.layout.Node(id) == nil {
		d.from[id] = in.Near
	}
	u.Send(d, in)
}

// openAside opens an issue beside tab by, as a board's, or brings it to the front.
func (d *Desk) openAside(id, by string, u *gunim.UI) {
	d.ask(OpenTab{ID: id, Win: d.win, Near: by, Aside: true}, u)
}

// openIssue opens an issue from tab by, in its place if that is beside a board.
func (d *Desk) openIssue(project string, is model.Issue, by string, u *gunim.UI) {
	id := IssueTab(project, is.IID)
	if is.Title != "" {
		d.seen[id] = is
	}
	if board := Tab(homeui.TabIssues, project); by != board {
		if g := Aside(&d.layout, board); g != nil && g == d.layout.GroupOf(by) {
			d.openAside(id, board, u)
			return
		}
	}
	d.open(id, u)
}

// write opens an issue to be written, from tab by, or with no IID a new one.
func (d *Desk) write(project string, is model.Issue, s issuesui.Start, by string, aside bool, u *gunim.UI) {
	id := IssueTab(project, is.IID)
	if is.Title != "" {
		d.seen[id] = is
	}
	in := OpenTab{ID: id, Win: d.win, Near: d.dock.Active()}
	if aside {
		in.Near, in.Aside = by, true
	}
	if v, ok := d.panes[id].(*issuesui.Detail); ok {
		v.Edit(s, kit.In(v, u))
	} else { // it may be in another window
		in.Edit = &s
	}
	d.ask(in, u)
}

// made shows an issue just made in place of the tab it was written in, if that is still open.
func (d *Desk) made(project string, iid int, u *gunim.UI) {
	from := IssueTab(project, 0)
	if w, ok := d.layout.Where(from); ok && w == d.win {
		d.ask(OpenTab{ID: IssueTab(project, iid), Win: d.win, Near: from, Instead: true}, u)
	}
}

// mark has the boards show which issue is open beside them.
func (d *Desk) mark(u *gunim.UI) {
	for id, n := range d.panes {
		if s, ok := n.(*issuesui.Screen); ok {
			s.Mark(d.beside(id), u)
		}
	}
}

// beside is the number of the issue that shows beside a board's tab, or 0.
func (d *Desk) beside(id string) int {
	g := Aside(&d.layout, id)
	if g == nil {
		return 0
	}
	_, mine, _ := ParseTab(id)
	if _, project, iid := ParseTab(g.Front); project == mine {
		return iid
	}
	return 0
}

// back puts the keys in the tab now in front of a pane, where the one they were in has gone, or else in the tab it was
// opened from, or in another pane than the projects if there is one.
func (d *Desk) back(pane, from string, u *gunim.UI) {
	shown := d.dock.Shown()
	rank := func(id string) int {
		switch {
		case d.layout.GroupOf(id).ID == pane:
			return 0
		case id == from:
			return 1
		case id != ProjectsTab:
			return 2
		}
		return 3
	}
	if len(shown) > 0 {
		d.focus(slices.MinFunc(shown, func(a, b string) int { return rank(a) - rank(b) }), u)
	}
}

// focus puts the keys in a tab.
func (d *Desk) focus(id string, u *gunim.UI) {
	d.dock.SetActive(id, u)
	n := d.pane(id)
	if f, ok := n.(focusing); ok {
		n = f.Focus()
	}
	if !u.HasFocus(n) {
		u.Insert(d.dock, d.pane(id)) // it may be new, and is laid out only with the next frame
		u.FocusFirstLaidOut(n)
	}
}

// pane is the node of a tab, made as it is first asked for.
func (d *Desk) pane(id string) gunim.Node {
	if id == ProjectsTab {
		return d.projects
	}
	if n := d.panes[id]; n != nil {
		return n
	}
	what, project, iid := ParseTab(id)
	var n gunim.Node
	switch what {
	case homeui.TabRequests:
		r := homeui.NewRequests(project)
		r.Tell = d.tell
		r.Set(d.state, nil)
		n = r
	case homeui.TabActivity:
		a := homeui.NewActivity(project, d.state)
		a.OpenIssue = func(project string, iid int, u *gunim.UI) { d.open(IssueTab(project, iid), u) }
		a.Set(d.state, nil)
		n = a
	case homeui.TabIssues:
		st, ok := d.boards[project]
		if !ok {
			st.Project, st.Syncing = project, true
		}
		s := issuesui.New(project, st)
		s.Edit = func(is model.Issue, start issuesui.Start, aside bool, u *gunim.UI) {
			d.write(project, is, start, id, aside, u)
		}
		s.Open = func(is model.Issue, u *gunim.UI) { d.openIssue(project, is, id, u) }
		s.OpenAside = func(is model.Issue, u *gunim.UI) {
			d.seen[IssueTab(project, is.IID)] = is
			d.openAside(IssueTab(project, is.IID), id, u)
		}
		s.Mark(d.beside(id), nil)
		n = s
	case issueTab:
		is, ok := d.seen[id]
		if !ok {
			is = model.Issue{IID: iid}
		}
		v := issuesui.NewDetail(project, is)
		v.Tell, v.Drafts = d.tell, &d.drafts
		v.Open = func(is model.Issue, u *gunim.UI) { d.openIssue(project, is, id, u) }
		v.Close = func(u *gunim.UI) { u.Send(d, dock.Close{ID: id}) }
		if t, ok := d.threads[id]; ok {
			v.Set(t, nil)
		}
		if s, ok := d.drafts.Take(project, iid); ok {
			v.Edit(s, nil)
		} else if iid == 0 { // moved from another window
			v.Edit(d.drafts.Begun(project), nil)
		}
		n = v
	default:
		n = widget.NewLabel("")
	}
	d.panes[id] = n
	return n
}

// face is how a tab looks.
func (d *Desk) face(n *dock.Node) dock.Face {
	if n.ID == ProjectsTab {
		return dock.Face{Title: "Projects", Icon: icon.FolderTree, IconInk: &kit.Amber}
	}
	what, project, iid := ParseTab(n.ID)
	name := path.Base(project)
	switch what {
	case homeui.TabRequests:
		if project == "" {
			return dock.Face{Title: "To review", Icon: icon.Inbox, IconInk: &kit.Amber, Closable: true}
		}
		return dock.Face{Title: name, More: "merge requests", Icon: icon.GitPullRequest, IconInk: &kit.Green, Closable: true}
	case homeui.TabActivity:
		if project == "" {
			return dock.Face{Title: "Recent activity", Icon: icon.History, IconInk: &kit.Teal, Closable: true}
		}
		return dock.Face{Title: name, More: "activity", Icon: icon.History, IconInk: &kit.Teal, Closable: true}
	case homeui.TabIssues:
		return dock.Face{Title: name, More: "issues", Icon: icon.Kanban, IconInk: &kit.Blue, Closable: true}
	case issueTab:
		if iid == 0 {
			return dock.Face{Title: "New issue", More: name, Icon: icon.CirclePlus, IconInk: &kit.Green, Closable: true}
		}
		f := dock.Face{Title: "#" + strconv.Itoa(iid), More: name, Icon: icon.CircleDot, IconInk: &kit.Green, Closable: true}
		if is, ok := d.seen[n.ID]; ok && is.Title != "" {
			f.Title += " " + kit.Shorten(is.Title, 30)
		}
		if t, ok := d.threads[n.ID]; ok && t.Issue.Title != "" {
			f.Title = "#" + strconv.Itoa(iid) + " " + kit.Shorten(t.Issue.Title, 30)
			if t.Issue.State == "closed" {
				f.Icon, f.IconInk = icon.CircleCheck, &kit.Violet
			}
		}
		return f
	}
	return dock.Face{Title: n.ID, Closable: true}
}

func (d *Desk) tell(t kit.Told, u *gunim.UI) { kit.Tell(d.toasts, t, u) }

func (d *Desk) help(u *gunim.UI) { d.Help(d, kit.List, u) }

// choose offers the projects there are to follow.
func (d *Desk) choose(u *gunim.UI) {
	d.choices.Items, d.offered, d.choices.Status = nil, nil, "Loading projects"
	at, _ := u.Bounds(d)
	d.choices.Open(d, geom.Rc(0, 60, at.Size().W, 0), u)
	u.Send(d, homeui.Choose{})
}

func (d *Desk) offer(c homeui.Choices, u *gunim.UI) {
	d.offered = c.List
	items := make([]widget.PaletteItem, len(c.List))
	for i, p := range c.List {
		items[i] = widget.PaletteItem{Title: path.Base(p.Path), Also: []string{p.Path}, Detail: path.Dir(p.Path), Icon: icon.Folder, Key: widget.Key(p.Path)}
	}
	d.choices.SetItems(items, u)
	d.choices.SetQuery(d.choices.Query(), u)
	d.choices.SetStatus(c.Failed, u)
}

// keys are the desk's own.
func (d *Desk) keys(e input.KeyPress, u *gunim.UI) bool {
	ctrl := e.Mods == input.ModControl
	switch {
	case e.Key == input.KeyF1 && e.Mods == 0:
		d.help(u)
	case ctrl && (e.Key == input.KeyW || e.Key == input.KeyF4):
		if id := d.dock.Active(); id != "" && id != ProjectsTab {
			u.Send(d, dock.Close{ID: id})
		}
	default:
		return false
	}
	return true
}

// KeyFirst implements [gunim.KeyFirst].
func (d *Desk) KeyFirst(e input.KeyPress, u *gunim.UI) bool { return d.keys(e, u) }

// Handle implements [gunim.Handler]: what is typed where nothing takes it, and F5 where the tab doesn't, which asks
// for the merge requests again.
func (d *Desk) Handle(e input.Event, u *gunim.UI) bool {
	if k, ok := e.(input.KeyPress); ok && k.Key == input.KeyF5 && k.Mods == 0 {
		u.Send(d, homeui.Sync{})
		return true
	}
	switch kit.Types(e) {
	case "/":
		if f, ok := d.pane(d.dock.Active()).(filtering); ok {
			f.FocusFilter(u)
		}
	case "?":
		d.help(u)
	default:
		return false
	}
	return true
}

// CatchKey implements [gunim.KeyCatcher], for when nothing has the keyboard.
func (d *Desk) CatchKey(e input.Event, u *gunim.UI) bool {
	k, ok := e.(input.KeyPress)
	return ok && d.keys(k, u) || d.Handle(e, u)
}

// RegisterDesk makes the desk of window win known to it under the name desk, with what is written of issues in every
// window.
func RegisterDesk(w *gunim.Window, win int, kept *issuesui.Kept) {
	const name = "desk"
	first := true
	gunim.RegisterView(w, name, func(st DeskState) *Desk { first = true; return NewDesk(win, st, kept) }, func(d *Desk, st DeskState, u *gunim.UI) {
		if first {
			first = false
			u.SetTitle("granska")
			d.dock.Refresh(u)
			if id := d.dock.Active(); id != "" {
				d.focus(id, u)
			}
		}
		d.Set(st, u)
	})
	gunim.RegisterPatch(w, name, (*Desk).offer)
	gunim.RegisterPatch(w, name, (*Desk).tell)
	gunim.RegisterPatch(w, name, func(d *Desk, h homeui.Happened, u *gunim.UI) {
		if a, ok := d.panes[Tab(homeui.TabActivity, h.Tab)].(*homeui.Activity); ok {
			a.Hear(h, u)
		}
	})
	gunim.RegisterPatch(w, name, func(d *Desk, b Board, u *gunim.UI) {
		d.boards[b.Project] = b.State
		if s, ok := d.panes[Tab(homeui.TabIssues, b.Project)].(*issuesui.Screen); ok {
			s.Set(b.State, kit.In(s, u))
		}
	})
	gunim.RegisterPatch(w, name, func(d *Desk, s issuesui.Saved, u *gunim.UI) { d.drafts.Saved(s, u) })
	gunim.RegisterPatch(w, name, func(d *Desk, t issuesui.Thread, u *gunim.UI) {
		id := IssueTab(t.Project, t.IID)
		d.threads[id] = t
		if v, ok := d.panes[id].(*issuesui.Detail); ok {
			v.Set(t, u)
		}
		d.dock.Refresh(u)
	})
}

// MarshalDesk is a layout as the application keeps it.
func MarshalDesk(l dock.Layout) json.RawMessage { return json.RawMessage(marshal(l)) }
