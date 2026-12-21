package app

import (
	"context"
	"slices"
	"strconv"
	"sync"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/granska/internal/app/board"
	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/store"
	homeui "github.com/marrasen/granska/internal/ui/home"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/shell"
)

// deskWindow is a window that tabs were dragged out to.
type deskWindow struct {
	client gunim.Client
	window *gunim.Window
	id     gunim.ID
}

// clients are those of the windows with a desk, for the boards, which tell them from their own goroutines.
type clients struct {
	mu  sync.Mutex
	all []gunim.Client
}

func (c *clients) patch(v any) {
	c.mu.Lock()
	all := c.all
	c.mu.Unlock()
	for _, cl := range all {
		_ = cl.Patch("desk", v)
	}
}

// setClients notes which windows show a desk now.
func (a *app) setClients() {
	var all []gunim.Client
	if a.shown && a.screen == "desk" {
		all = append(all, a.client)
		for _, w := range a.desks {
			all = append(all, w.client)
		}
	}
	a.clients.mu.Lock()
	a.clients.all = all
	a.clients.mu.Unlock()
}

// keptDesk is the layout of the tabs as it was kept, with the tabs of other windows left out, or the first one.
func keptDesk(s store.Store) dock.Layout {
	var l dock.Layout
	if s.Desk(&l) != nil || len(l.Windows) == 0 {
		return shell.DeskLayout()
	}
	l.Grouped = true
	l.Mend(shell.Known)
	for _, w := range slices.Clone(l.Windows) {
		if w.ID != 0 {
			l.CloseWindow(w.ID)
		}
	}
	if l.Window(0) == nil || l.Node(shell.ProjectsTab) == nil {
		return shell.DeskLayout()
	}
	return l
}

// keepDesk keeps the layout of the tabs for the next time.
func (a *app) keepDesk() {
	if err := a.store.SetDesk(shell.MarshalDesk(a.desk)); err != nil {
		a.unkept("the tabs", err)
	}
}

// publish shows the desks how things stand, and closes the windows left with no tabs.
func (a *app) publish() error {
	if a.home == nil {
		return nil
	}
	st := a.list()
	var err error
	if a.shown && a.screen == "desk" {
		err = a.client.Update(a.id, st)
	}
	for wid, w := range a.desks {
		if a.desk.Window(wid) == nil {
			delete(a.desks, wid)
			w.client.Close()
			continue
		}
		_ = w.client.Update(w.id, st)
	}
	a.setClients()
	return err
}

// arranged does what the tabs open now need, keeps the layout and shows it.
func (a *app) arranged() {
	a.trail.Note(&a.desk)
	want := map[string]bool{}
	for _, id := range a.desk.Items() {
		what, project, iid := shell.ParseTab(id)
		switch {
		case iid > 0:
			a.talk(id, project, iid)
		case what == homeui.TabIssues:
			want[project] = true
		}
	}
	for id, t := range a.talks {
		if a.desk.Node(id) == nil {
			a.hush(id, t)
		}
	}
	a.kept.Prune(func(project string, iid int) bool { return a.desk.Node(shell.IssueTab(project, iid)) != nil })
	for p, b := range a.boards {
		if !want[p] {
			b.Stop()
			delete(a.boards, p)
		}
	}
	for p := range want {
		if a.boards[p] == nil && a.screen == "desk" {
			a.startBoard(p)
		}
	}
	a.keepDesk()
	_ = a.publish()
}

// project is a followed project, by its path.
func (a *app) project(path string) (model.Project, bool) {
	if a.home == nil {
		return model.Project{}, false
	}
	for _, p := range a.home.View().Projects {
		if p.Path == path {
			return p.Project, true
		}
	}
	return model.Project{}, false
}

// startBoard has GitLab asked for a project's issues while a tab shows them.
func (a *app) startBoard(path string) {
	p, ok := a.project(path)
	if !ok || a.lab == nil {
		return
	}
	b, err := board.New(a.lab.Client, a.lab.Server, p, a.store)
	if err != nil {
		a.say(kit.Told{Title: "Couldn't show the issues of " + path, Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastError})
		return
	}
	a.boards[path] = b
	b.Start(a.ctx, func(st issuesui.State) { a.clients.patch(shell.Board{Project: path, State: st}) }, func(t kit.Told) { a.clients.patch(t) })
}

// leaveDesk stops what the tabs needed, as the desk no longer shows, and puts the tabs of the windows they were
// dragged out to back in the main window, for the next time.
func (a *app) leaveDesk() {
	for p, b := range a.boards {
		b.Stop()
		delete(a.boards, p)
	}
	for id, t := range a.talks {
		a.hush(id, t)
	}
	for wid, w := range a.desks {
		delete(a.desks, wid)
		a.unwindow(wid)
		w.client.Close()
	}
	a.keepDesk()
	a.setClients()
}

// unwindow takes a window out of the layout, and puts its tabs back in the main window.
func (a *app) unwindow(wid int) {
	for _, id := range a.desk.CloseWindow(wid) {
		if id == shell.ProjectsTab {
			a.desk.Add(id, dock.Target{Win: 0, Side: dock.Left})
		} else {
			a.desk.Add(id, a.tabSpot(0))
		}
	}
}

// tabSpot is where a tab opens in a window: with the tabs there, which the projects aren't among.
func (a *app) tabSpot(win int) dock.Target {
	for _, id := range a.desk.Shown(win) {
		if id != shell.ProjectsTab {
			return dock.Target{At: id, Index: -1}
		}
	}
	if w, ok := a.desk.Where(shell.ProjectsTab); ok && w == win {
		return dock.Target{At: shell.ProjectsTab, Side: dock.Right}
	}
	return dock.Target{Win: win, Index: -1}
}

// talk has GitLab asked for an issue and its comments while its tab is open.
func (a *app) talk(id, project string, iid int) {
	t := a.talks[id]
	if t != nil && t.Shown {
		return
	}
	p, ok := a.project(project)
	l := a.lab
	if !ok || l == nil {
		if a.screen == "desk" {
			a.clients.patch(issuesui.Thread{Project: project, IID: iid, TalkView: issues.TalkView{Failed: "The project isn't followed any more."}})
		}
		return
	}
	if t != nil && !t.Use(l) {
		t.End()
		t = nil
	}
	if t == nil {
		t = board.NewTalk(l, p, iid)
		a.talks[id] = t
	}
	t.Shown = true
	t.Start(a.ctx, func(st issuesui.Thread) { a.clients.patch(st) }, func(told kit.Told) { a.clients.patch(told) })
}

// hush ends the asking for an issue whose tab closed. One with words that aren't in GitLab yet is kept, for when it opens
// again.
func (a *app) hush(id string, t *board.Talk) {
	t.Stop()
	t.Shown = false
	if !t.Unsent() {
		t.End()
		delete(a.talks, id)
	}
}

// look finds what happened, for an activity tab. What the tab asked for before is given up.
func (a *app) look(in homeui.Look) {
	h := a.home
	if h == nil {
		return
	}
	if stop := a.looks[in.Tab]; stop != nil {
		stop()
	}
	ctx, stop := context.WithCancel(a.ctx)
	a.looks[in.Tab] = stop
	go func() {
		defer stop()
		if p := h.Past(ctx, in.Scope, in.From, in.To); ctx.Err() == nil {
			a.clients.patch(homeui.Happened{Look: in, Past: p})
		}
	}()
}

// dropTabs closes the tabs of a project no longer followed.
func (a *app) dropTabs(path string) {
	for _, id := range a.desk.Items() {
		if _, project, _ := shell.ParseTab(id); project == path {
			a.trail.Leave(&a.desk, id)
			a.desk.Remove(id)
		}
	}
	a.arranged()
}

// hearDesk does what the desk and its tabs ask, and reports whether they asked it.
func (a *app) hearDesk(in gunim.Intent) bool {
	switch in := in.(type) {
	case shell.OpenTab:
		a.openTab(in)
	case dock.Detach:
		a.detach(in)
	case dock.Change:
		next := a.desk.Clone()
		if c, ok := in.(dock.Close); ok {
			a.trail.Leave(&next, c.ID)
		}
		if !next.Apply(in) {
			break
		}
		if w, ok := next.Where(shell.ProjectsTab); !ok || w != 0 {
			_ = a.publish() // the projects stay in the main window
			break
		}
		a.desk = next
		a.arranged()
	case homeui.Look:
		a.look(in)
	case homeui.Arrange:
		if a.home != nil {
			a.unkept("the layout", a.home.Arrange(in.Layout))
		}
	case issuesui.Save:
		a.save(in)
	case issuesui.Read:
		a.toTalk(in.Project, in.IID, in)
	case issuesui.Talk:
		a.toTalk(in.Project, in.IID, in.In)
	case issuesui.Sync:
		a.toBoard(in.Project, in)
	case issuesui.Show:
		a.toBoard(in.Project, in)
	case issuesui.Move:
		a.toBoard(in.Project, in)
	case issuesui.AddLane:
		a.toBoard(in.Project, in)
	case issuesui.HideLane:
		a.toBoard(in.Project, in)
	default:
		return false
	}
	return true
}

// save has an issue written in GitLab, also if its tab closes meanwhile.
func (a *app) save(in issuesui.Save) {
	p, ok := a.project(in.Project)
	l := a.lab
	if !ok || l == nil {
		a.saved(issuesui.Saved{Project: in.Project, IID: in.IID, Failed: "The project isn't followed any more"})
		return
	}
	a.apart(a.ctx, func() func() {
		out := board.Save(a.ctx, l.Client, p, in)
		return func() {
			a.saved(out)
			a.toBoard(in.Project, issuesui.Sync{Project: in.Project})
			a.toTalk(in.Project, in.IID, issuesui.Read{Project: in.Project, IID: in.IID})
		}
	})
}

// saved notes how a save went, and tells the window whose tab it was written in.
func (a *app) saved(s issuesui.Saved) {
	a.kept.Settle(s)
	if w, ok := a.desk.Where(shell.IssueTab(s.Project, s.IID)); ok {
		s.Win = w
	}
	a.clients.patch(s)
}

func (a *app) toTalk(project string, iid int, in gunim.Intent) {
	if t := a.talks[shell.IssueTab(project, iid)]; t != nil {
		t.Hear(in)
	}
}

func (a *app) toBoard(project string, in gunim.Intent) {
	if b := a.boards[project]; b != nil {
		b.Hear(in)
	}
}

// openTab opens a tab by the one the keys were in, or brings it to the front where it is.
func (a *app) openTab(in shell.OpenTab) {
	l := &a.desk
	switch {
	case in.Instead && shell.Replace(l, in.Near, in.ID):
		for by, id := range a.aside {
			if id == in.Near {
				a.aside[by] = in.ID
			}
		}
	case in.Aside && shell.PutAside(l, in.ID, in.Near, a.aside[in.Near]):
		a.aside[in.Near] = in.ID
	case l.Node(in.ID) == nil:
		to := dock.Target{At: in.Near, Index: -1}
		if in.Near == "" || in.Near == shell.ProjectsTab || l.Node(in.Near) == nil {
			to = a.tabSpot(in.Win)
		}
		if !l.Add(in.ID, to) && !l.Add(in.ID, dock.Target{Index: -1}) {
			return
		}
	}
	if in.Instead { // if it couldn't take its place
		l.Remove(in.Near)
	}
	if _, project, iid := shell.ParseTab(in.ID); in.Edit != nil {
		a.kept.Ask(project, iid, *in.Edit)
	}
	win, _ := l.Show(in.ID)
	a.arranged()
	if w := a.desks[win]; w != nil && win != in.Win {
		w.client.ToFront()
	} else if win == 0 && in.Win != 0 && a.shown {
		a.client.ToFront()
	}
}

// detach opens a window for a tab dragged out of every window.
func (a *app) detach(in dock.Detach) {
	from := a.window
	if w := a.desks[in.From]; w != nil {
		from = w.window
	}
	next := a.desk.Clone()
	a.trail.Leave(&next, in.ID)
	wid, ok := next.ToWindow(in.ID, nil)
	if !ok || from == nil || !a.shown {
		_ = a.publish() // the tab goes back
		return
	}
	a.desk = next
	w, err := a.g.NewWindow(gunim.WindowOptions{Title: "granska", Size: in.Size, Root: widget.NewSurface(), Theme: a.host.Theme, Parent: from, Anchor: in.At,
		ZoomKeys: true, Icons: a.host.Icons, Class: "granska"})
	if err != nil {
		a.desk.CloseWindow(wid)
		a.say(kit.Told{Title: "Couldn't open a window", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastError})
		a.arranged()
		return
	}
	shell.RegisterDesk(w, wid, &a.kept)
	d := &deskWindow{client: w.Client(), window: w, id: gunim.ID("desk" + strconv.Itoa(wid))}
	if err := d.client.Mount(gunim.Root, d.id, "desk", a.list(), "desk"); err != nil {
		d.client.Close()
		a.unwindow(wid)
		a.arranged()
		return
	}
	a.desks[wid] = d
	go func() {
		for e := range d.client.Intents() {
			select {
			case a.later <- func() { _ = a.hear(a.ctx, e.Intent) }:
			case <-a.ctx.Done():
				return
			}
		}
		a.do(func() { a.deskClosed(wid, d) })
	}()
	a.arranged()
	for _, b := range a.boards {
		b.Again()
	}
	for _, t := range a.talks {
		if t.Shown {
			t.Again()
		}
	}
}

// deskClosed closes the tabs of a window that the user closed.
func (a *app) deskClosed(wid int, d *deskWindow) {
	if a.desks[wid] != d {
		return
	}
	delete(a.desks, wid)
	for _, id := range a.desk.CloseWindow(wid) { // closing a window closes its tabs, but the projects stay
		if id == shell.ProjectsTab {
			a.desk.Add(id, dock.Target{Win: 0, Side: dock.Left})
		}
	}
	a.arranged()
}
