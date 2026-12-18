// Package home is the screen with the merge requests left to review, in the projects that the user follows.
package home

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/home"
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
	home.View
	Now     time.Time
	Opening kit.Progress // of the merge request that is being opened, or nothing
}

// What the screen asks of the application.
type (
	// Open asks for a merge request, by its address.
	Open struct{ Address string }
	// Sync asks for the server to be asked again.
	Sync struct{}
	// Choose asks for the projects there are to follow. It is answered with [Choices].
	Choose struct{}
	// Add follows a project, and Drop no longer does.
	Add  struct{ Project model.Project }
	Drop struct{ Path string }
	// Clear leaves out what was merged up to and with a time, in a project or, with "", in all.
	Clear struct {
		Project string
		Until   time.Time
	}
	// Settings asks for the start screen, for another server, token or folder.
	Settings struct{}
)

// Choices answers [Choose].
type Choices struct {
	List   []model.Project
	Failed string
}

// The sections of the list, in order. Their keys are "s" and one of these.
const (
	goOn   = "Continue"
	review = "To review"
	done   = "Reviewed"
	events = "Recent activity"
)

// Screen shows the list. Its keys are in [kit.Key]'s list.
type Screen struct {
	kit.Page
	state State
	only  string          // the project shown, or "" for all
	shut  map[string]bool // sections
	items map[widget.Key]home.Item
	count map[string]int // by section

	projects *widget.NavList
	filter   *widget.TextField
	whose    *widget.Segmented
	state1   *widget.Segmented
	list     *widget.Tree
	empty    *widget.Label
	status   *widget.Label
	drop     *widget.IconButton
	failed   *widget.Label
	failing  *widget.Fold
	blank    *widget.Fold // says why the list is empty. Not the tree's Empty: gunim leaves that over the rows once they come, where it takes their clicks
	asking   *kit.Doing   // the server, for the line at the top
	first    *kit.Doing   // and for the first time, in the empty list
	opening  widget.Key   // the row that was picked
	toasts   *widget.Toasts
	choices  *widget.Palette
	offered  []model.Project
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
	s := &Screen{shut: map[string]bool{done: true}, items: map[widget.Key]home.Item{}, count: map[string]int{}, projects: widget.NewNavList(), filter: widget.NewTextField(),
		whose: widget.NewSegmented("Everyone", "Mine", "Others'"), state1: widget.NewSegmented("Open and merged", "Open", "Merged"), list: widget.NewTree(),
		empty: label("", true), status: label("", true), failed: label("", false), asking: kit.NewDoing(false), first: kit.NewDoing(true), toasts: widget.NewToasts(), choices: widget.NewPalette()}
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	s.projects.Label = "Projects"
	s.projects.OnSelect = func(i int, u *gunim.UI) gunim.Intent {
		s.only = string(s.projects.Items()[i].Key)
		s.Set(s.state, u)
		return nil
	}
	s.projects.OnActivate = func(_ int, u *gunim.UI) gunim.Intent { return s.choose(u) }
	s.choices.Placeholder = "Follow a project"
	s.choices.OnPick = func(i int, _ *gunim.UI) gunim.Intent { return Add{s.offered[i]} }

	s.filter.Placeholder, s.filter.Icon, s.filter.Clearable, s.filter.KeyHint = "Filter, or paste a merge request's address", icon.Search, true, "/"
	s.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { s.fill(u); return nil }
	s.filter.OnCommit = func(words string, u *gunim.UI) gunim.Intent {
		if strings.Contains(words, "://") {
			return Open{strings.TrimSpace(words)}
		}
		var only widget.Key // the one that is left, which may be in two parts of the list
		for k, i := range s.items {
			if only != "" && (s.items[only].MR.Project != i.MR.Project || s.items[only].MR.IID != i.MR.IID) {
				only = ""
				break
			}
			only = k
		}
		if words != "" && only != "" {
			return s.pick(only, u)
		}
		u.Focus(s.list)
		return nil
	}
	s.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown {
			u.Focus(s.list)
		}
		return e.Key == input.KeyDown
	}
	again := func(_ int, u *gunim.UI) gunim.Intent { s.fill(u); return nil }
	s.whose.OnChange, s.state1.OnChange, s.whose.Fit, s.state1.Fit = again, again, true, true

	nothing := widget.Column(s.empty, s.first)
	nothing.Cross = widget.CrossCenter
	s.list.Item, s.list.OnActivate = s.item, s.pick
	s.blank = widget.NewFold(nothing, true)
	listed := widget.NewOverlay(s.list)
	listed.Add(s.blank, widget.AtCenter, geom.Point{})
	s.drop = button(icon.Trash2, "Stop following this project", func(*gunim.UI) gunim.Intent {
		if s.only == "" {
			return nil
		}
		return Drop{s.only}
	})
	s.failed.Color, s.failed.MaxLines, s.failed.Selectable = widget.FieldError, 4, true
	s.failing = widget.NewFold(s.failed, false)

	filters := widget.Row(s.filter, s.whose, s.state1)
	filters.Grow(s.filter, 1)
	right := widget.Column(gap(filters, 10), s.failing, listed)
	right.Cross = widget.CrossStretch
	right.Grow(listed, 1)
	left := widget.NewSized(s.projects, 250, 0)
	body := widget.Row(left, gap(right, 10))
	body.Cross = widget.CrossStretch
	body.Grow(right, 1)
	inner := widget.NewBox(gap(body, 14))
	inner.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 14, Top: 12, Bottom: 10})
	over := widget.NewOverlay(inner)
	over.Add(s.toasts, widget.AtBottomRight, geom.Pt(-16, -16))

	title := label("To review", false)
	title.Face = widget.MediumFont
	tools := widget.Row(button(icon.CheckCheck, "Leave out the merged one chosen and all merged before it", s.clear), s.drop,
		button(icon.RefreshCw, kit.KeySync.Tip(), widget.Sends(Sync{})), button(icon.Settings, "Server, token and folder", widget.Sends(Settings{})), kit.HelpButton(s.help))
	bar := widget.Row(title, s.status, s.asking, gap(tools, 2))
	bar.Grow(s.status, 1)
	head := widget.NewBox(gap(bar, 12))
	head.Padding = theme.Fixed(geom.Insets{Left: 16, Right: 12, Top: 8, Bottom: 8})
	head.Fill, head.Edge, head.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom
	all := gap(widget.Column(head, over), 0)
	all.Cross = widget.CrossStretch
	all.Grow(over, 1)
	s.Page = kit.NewPage(all)
	s.Set(st, nil)
	return s
}

// Set shows another state.
func (s *Screen) Set(st State, u *gunim.UI) {
	s.state = st
	count := map[string]int{}
	for _, i := range st.Items {
		if i.State() != home.Reviewed {
			count[""]++
			count[i.MR.Project]++
		}
	}
	rows := []widget.NavItem{{Key: "", Label: "All projects", Icon: icon.Inbox, Count: count[""]}}
	at := 0
	var failed []string
	for n, p := range st.Projects {
		r := widget.NavItem{Key: widget.Key(p.Path), Label: path.Base(p.Path), Icon: icon.Folder, Count: count[p.Path]}
		for _, q := range st.Projects {
			if q.Path != p.Path && path.Base(q.Path) == path.Base(p.Path) {
				r.Label = p.Path
			}
		}
		if p.Failed != "" {
			r.Badge, r.BadgeInk = "!", widget.FieldError
			failed = append(failed, p.Path+" could not be read, so there may be more to review than you see here. "+kit.Shorten(p.Failed, 250))
		}
		if p.Silent != "" {
			failed = append(failed, "What happened in "+p.Path+" could not be read. "+kit.Shorten(p.Silent, 250))
		}
		if p.Path == s.only {
			at = n + 1
		}
		rows = append(rows, r)
	}
	if at == 0 {
		s.only = ""
	}
	rows = append(rows, widget.NavItem{Key: "+", Label: "Follow a project", Icon: icon.Plus, Acts: true})
	s.projects.SetItems(rows, u)
	s.projects.SetSelected(at, u)
	switch {
	case !st.Synced.IsZero():
		s.status.Text = "Asked GitLab " + ago(st.Now.Sub(st.Synced))
	case len(st.Projects) > 0:
		s.status.Text = "Not asked GitLab yet"
	}
	asking, first := "", ""
	if st.Syncing {
		if asking = "Asking GitLab"; st.Synced.IsZero() && len(st.Items) == 0 {
			first = "Asking GitLab for the merge requests"
		}
	}
	s.asking.Set(asking, u)
	s.first.Set(first, u)
	if s.failing.SetOpen(len(failed) > 0, u); len(failed) > 0 {
		s.failed.Text = strings.Join(failed, "\n")
	}
	if s.Wait(s, st.Opening, u); st.Opening == (kit.Progress{}) {
		s.opening = ""
	}
	s.fill(u)
}

// fits reports whether the filters let something through.
func (s *Screen) fits(mr model.MR) bool {
	if s.only != "" && mr.Project != s.only {
		return false
	}
	words := strings.ToLower(s.filter.Text())
	if strings.Contains(words, "://") {
		return true
	}
	all := strings.ToLower(fmt.Sprintf("!%d %s %s %s %s", mr.IID, mr.Title, mr.Author, mr.Source, mr.Project))
	for _, w := range strings.Fields(words) {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

func key(kind string, mr model.MR) widget.Key {
	return widget.Key(kind + mr.Project + "!" + strconv.Itoa(mr.IID))
}

// fill gives the list its rows.
func (s *Screen) fill(u *gunim.UI) {
	var keys []widget.Key
	section := func(name string, in []widget.Key) {
		s.count[name] = len(in)
		if len(in) == 0 {
			return
		}
		if keys = append(keys, widget.Key("s"+name)); !s.shut[name] {
			keys = append(keys, in...)
		}
	}
	clear(s.items)
	var left, todo, over, news []widget.Key
	for _, l := range s.state.Left {
		if s.fits(l.MR) {
			k := key("l", l.MR)
			s.items[k] = home.Item{MR: l.MR}
			left = append(left, k)
		}
	}
	for _, i := range s.state.Items {
		mr := i.MR
		if !s.fits(mr) || s.whose.Selected() == 1 && !i.Mine || s.whose.Selected() == 2 && i.Mine ||
			s.state1.Selected() == 1 && mr.State == "merged" || s.state1.Selected() == 2 && mr.State != "merged" {
			continue
		}
		k := key("m", mr)
		if s.items[k] = i; i.State() == home.Reviewed {
			over = append(over, k)
		} else {
			todo = append(todo, k)
		}
	}
	for n, e := range s.state.Events {
		if len(news) < 50 && s.fits(model.MR{Project: e.Project, Title: e.Title, Author: e.Who, IID: e.IID}) {
			news = append(news, widget.Key("e"+strconv.Itoa(n)))
		}
	}
	section(goOn, left)
	section(review, todo)
	section(done, over)
	section(events, news)
	switch {
	case len(s.state.Projects) == 0:
		s.empty.Text = "Follow a project to see its merge requests here"
	case s.state.Synced.IsZero() && s.state.Syncing:
		s.empty.Text = ""
	case s.state.Synced.IsZero():
		s.empty.Text = "Nothing is known yet"
	default:
		s.empty.Text = "Nothing here"
	}
	s.list.SetKeys(keys, u)
	s.blank.SetOpen(len(keys) == 0, u)
	if _, ok := s.list.Cursor(); !ok && len(keys) > 1 {
		s.list.SetCursor(keys[1], nil)
	}
}

// ago says how long ago something was.
func ago(d time.Duration) string {
	some := func(n int, unit string) string { return count(n, unit) + " ago" }
	switch h := int(d.Hours()); {
	case d < time.Minute:
		return "just now"
	case h < 1:
		return some(int(d.Minutes()), "minute")
	case h < 24:
		return some(h, "hour")
	case h < 24*60:
		return some(h/24, "day")
	default:
		return some(h/24/30, "month")
	}
}

func count(n int, of string) string {
	if n == 1 {
		return "1 " + of
	}
	return fmt.Sprintf("%d %ss", n, of)
}

func (s *Screen) item(k widget.Key) widget.TreeItem {
	it := s.row(k)
	if k == s.opening {
		it.Detail = "Opening"
	}
	return it
}

func (s *Screen) row(k widget.Key) widget.TreeItem {
	switch k[0] {
	case 's':
		name := string(k[1:])
		it := widget.TreeItem{Text: name, Branch: true, Open: !s.shut[name], Face: widget.MediumFont, Icon: map[string]*icon.Icon{goOn: icon.BookOpen, review: icon.Inbox, done: icon.CircleCheck, events: icon.History}[name]}
		if name == review || name == done {
			it.Detail = strconv.Itoa(s.count[name])
		}
		return it
	case 'e':
		n, _ := strconv.Atoi(string(k[1:]))
		if n >= len(s.state.Events) {
			return widget.TreeItem{}
		}
		e := s.state.Events[n]
		it := widget.TreeItem{Text: e.Who + " " + e.What, Depth: 1, Icon: icon.GitCommitHorizontal, Detail: s.where(e.Project) + ago(s.state.Now.Sub(e.At))}
		if e.IID > 0 {
			it.Text, it.Icon = fmt.Sprintf("%s %s !%d", e.Who, e.What, e.IID), icon.GitPullRequest
		}
		if e.Title != "" {
			it.Text += "  " + kit.Shorten(e.Title, 120)
		}
		return it
	case 'l':
		for _, l := range s.state.Left {
			if key("l", l.MR) == k {
				it := widget.TreeItem{Text: fmt.Sprintf("!%d  %s", l.MR.IID, l.MR.Title), Depth: 1, Icon: icon.BookOpen,
					Detail: fmt.Sprintf("%s%d of %d files viewed · %s", s.where(l.MR.Project), l.Viewed, l.Files, ago(s.state.Now.Sub(l.When)))}
				if l.At.Path != "" {
					it.Detail = fmt.Sprintf("at %s:%d · %s", path.Base(l.At.Path), l.At.Line+1, it.Detail)
				}
				return it
			}
		}
	}
	i := s.items[k]
	mr := i.MR
	it := widget.TreeItem{Text: fmt.Sprintf("!%d  %s", mr.IID, mr.Title), Depth: 1, Icon: icon.GitPullRequest, Faint: mr.Draft}
	ink := codeview.AddInk
	when := "updated " + ago(s.state.Now.Sub(mr.Updated))
	if mr.State == "merged" {
		it.Icon, ink = icon.GitMerge, widget.Accent
		when = "merged " + ago(s.state.Now.Sub(mr.Merged))
	}
	switch i.State() {
	case home.Changed:
		it.Icon, ink = icon.RefreshCw, widget.SyntaxNumber
		when = "changed since your review · " + when
	case home.Reviewed:
		it.Icon, ink = icon.CircleCheck, widget.Placeholder
		if i.Mark.Tested {
			when = "tested · " + when
		}
	case home.Unseen:
	}
	it.IconInk = &ink
	it.Detail = s.where(mr.Project) + mr.Author + " · " + when
	return it
}

// where names a project, unless only one is shown.
func (s *Screen) where(project string) string {
	if s.only != "" || len(s.state.Projects) < 2 {
		return ""
	}
	return path.Base(project) + " · "
}

func (s *Screen) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	switch k[0] {
	case 's':
		name := string(k[1:])
		s.shut[name] = !s.shut[name]
		s.fill(u)
		return nil
	case 'e':
		n, _ := strconv.Atoi(string(k[1:]))
		e := s.state.Events[n]
		if e.IID == 0 {
			return nil
		}
		s.opening = k
		return Open{s.address(e.Project, e.IID)}
	}
	mr := s.items[k].MR
	s.opening = k
	return Open{s.address(mr.Project, mr.IID)}
}

func (s *Screen) address(project string, iid int) string {
	return fmt.Sprintf("%s/%s/-/merge_requests/%d", s.state.Server, project, iid)
}

// clear offers to leave out the merged merge request chosen and all that were merged before it.
func (s *Screen) clear(u *gunim.UI) gunim.Intent {
	k, _ := s.list.Cursor()
	until := s.items[k].MR
	if until.State != "merged" || k[0] != 'm' {
		kit.Tell(s.toasts, kit.Told{Title: "Choose a merged one first", Body: "It and all merged before it are then left out of the list.", Kind: widget.ToastInfo}, u)
		return nil
	}
	n := 0
	for _, i := range s.state.Items {
		if i.MR.State == "merged" && !i.MR.Merged.After(until.Merged) && (s.only == "" || i.MR.Project == s.only) && i.State() != home.Reviewed {
			n++
		}
	}
	kit.Tell(s.toasts, kit.Told{Title: "Leave out " + count(n, "merge request") + "?", Kind: widget.ToastWarning,
		Body: "Those merged " + ago(s.state.Now.Sub(until.Merged)) + " or before. Nothing changes in GitLab.", Button: "Leave them out", Do: Clear{s.only, until.Merged}}, u)
	return nil
}

func (s *Screen) choose(u *gunim.UI) gunim.Intent {
	s.choices.Items, s.offered, s.choices.Status = nil, nil, "Asking GitLab"
	at, _ := u.Bounds(s)
	s.choices.Open(s, geom.Rc(0, 90, at.Size().W, 0), u)
	return Choose{}
}

func (s *Screen) offer(c Choices, u *gunim.UI) {
	s.offered = c.List
	items := make([]widget.PaletteItem, len(c.List))
	for i, p := range c.List {
		items[i] = widget.PaletteItem{Title: path.Base(p.Path), Also: []string{p.Path}, Detail: path.Dir(p.Path), Icon: icon.Folder, Key: widget.Key(p.Path)}
	}
	s.choices.SetItems(items, u)
	s.choices.SetQuery(s.choices.Query(), u)
	s.choices.SetStatus(c.Failed, u)
}

// KeyFirst implements [gunim.KeyFirst].
func (s *Screen) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	switch e.Key {
	case input.KeyF5:
		u.Send(s, Sync{})
	case input.KeyF1:
		s.help(u)
	default:
		return false
	}
	return true
}

func (s *Screen) help(u *gunim.UI) { s.Help(s, kit.List, u) }

// Handle implements [gunim.Handler]: what is typed where nothing takes it.
func (s *Screen) Handle(e input.Event, u *gunim.UI) bool {
	switch kit.Types(e) {
	case "/":
		u.Focus(s.filter)
	case "?":
		s.help(u)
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

// Register makes the screen known to a window under the name home.
func Register(w *gunim.Window) {
	const name = "home"
	first := true
	gunim.RegisterView(w, name, func(st State) *Screen { first = true; return New(st) }, func(s *Screen, st State, u *gunim.UI) {
		if first {
			first = false
			u.SetTitle("granska")
			u.FocusFirstLaidOut(s.list)
		}
		s.Set(st, u)
	})
	gunim.RegisterPatch(w, name, (*Screen).offer)
	gunim.RegisterPatch(w, name, func(s *Screen, t kit.Told, u *gunim.UI) { kit.Tell(s.toasts, t, u) })
}
