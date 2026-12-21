// Package board connects the tab of a project's issues to GitLab, and keeps it up to date while it shows.
package board

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/store"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// every is how often GitLab is asked again while the issues show, for what others moved.
const every = 30 * time.Second

// Board is the work behind a project's issues while a tab shows them.
type Board struct {
	flow *issues.Flow
	show func(issuesui.State)
	say  func(kit.Told)
	ctx  context.Context // ends with the tab
	stop context.CancelFunc
	kick chan struct{} // asks for GitLab to be asked at once
	jobs chan job      // the changes for GitLab, one at a time and in turn

	mu sync.Mutex // one state at a time to the screen, so an old one never comes after a new
}

// New makes the work behind a project's issues. It is started with [Board.Start].
func New(c *gitlab.Client, server string, p model.Project, keep store.Store) (*Board, error) {
	f, err := issues.New(p.Path, &world{c: c, id: p.ID}, keeper{keep, server, p.Path}, time.Now)
	if err != nil {
		return nil, err
	}
	return &Board{flow: f, stop: func() {}, kick: make(chan struct{}, 1), jobs: make(chan job, 64)}, nil
}

// State is what the screen shows now.
func (b *Board) State() issuesui.State { return issuesui.State{View: b.flow.View(), Now: time.Now()} }

// Start keeps what show shows up to date, and has say tell what went wrong, until Stop. They are called from other
// goroutines, one at a time.
func (b *Board) Start(ctx context.Context, show func(issuesui.State), say func(kit.Told)) {
	b.ctx, b.stop = context.WithCancel(ctx)
	b.show, b.say = show, say
	go b.poll(b.ctx)
	go b.work(ctx)
}

// job is a change for GitLab, and what to say if it fails.
type job struct {
	do     func(context.Context) error
	failed string
}

// work sends the changes in turn, so that GitLab gets them in the order they were made. Those made before the tab closed
// still go, while all lasts.
func (b *Board) work(all context.Context) {
	for {
		select {
		case j := <-b.jobs:
			b.run(all, j)
		case <-b.ctx.Done():
			for {
				select {
				case j := <-b.jobs:
					b.run(all, j)
				default:
					return
				}
			}
		}
	}
}

func (b *Board) run(all context.Context, j job) {
	err := j.do(all)
	if all.Err() != nil {
		return
	}
	if b.ctx.Err() == nil { // another may show the same project by now
		b.push()
	}
	if err != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.say(kit.Told{Title: j.failed, Body: kit.Shorten(err.Error(), 600), Kind: widget.ToastError})
	}
}

// queue sends a change in turn.
func (b *Board) queue(j job) {
	select {
	case b.jobs <- j:
	default:
		b.tell("Too many changes at once", errors.New("wait a moment and try again"))
		b.kickOff()
	}
}

// kickOff has GitLab asked at once.
func (b *Board) kickOff() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// Again shows the state once more, as for a window that has just opened.
func (b *Board) Again() { b.push() }

// Stop ends the asking.
func (b *Board) Stop() { b.stop() }

// poll asks GitLab now and every so often, and waits as long as it says when it is asked too often.
func (b *Board) poll(ctx context.Context) {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-b.kick:
		}
		b.push()
		err := b.flow.Sync(ctx)
		if ctx.Err() != nil {
			return
		}
		b.push()
		if lost := b.flow.Undone(); lost != nil {
			b.tell("The move didn't stick", lost)
		}
		wait = max(every, tooOften(err))
	}
}

// tooOften is how long GitLab asks to be left alone for, if it says it was asked too often, in one of the errors.
func tooOften(err error) time.Duration {
	if all, ok := err.(interface{ Unwrap() []error }); ok {
		longest := time.Duration(0)
		for _, e := range all.Unwrap() {
			longest = max(longest, tooOften(e))
		}
		return longest
	}
	var e *gitlab.Error
	if errors.As(err, &e) && e.Status == http.StatusTooManyRequests {
		return max(e.Wait, time.Second)
	}
	return 0
}

// push shows the state as it is now.
func (b *Board) push() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.show(b.State())
}

// tell shows a notice.
func (b *Board) tell(title string, err error) {
	if b.ctx.Err() != nil { // the tab may be gone by now
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.say(kit.Told{Title: title, Body: kit.Shorten(err.Error(), 600), Kind: widget.ToastError})
}

// Hear does what the tab asks. It reports whether it was asked anything of its own.
func (b *Board) Hear(in gunim.Intent) bool {
	switch in := in.(type) {
	case issuesui.Sync:
		b.kickOff()
	case issuesui.Show:
		err := b.flow.Show(func(s *issues.Shown) { s.AsBoard, s.Kind, s.Board = in.AsBoard, in.Kind, in.Board })
		b.push()
		if err != nil {
			b.tell("Couldn't save the view settings", err)
		}
	case issuesui.Move:
		// Shown also for a move that changes nothing, as the board waits for the lanes to settle a drop.
		send := b.flow.Move(in.IID, in.From, in.To, in.Index)
		b.push()
		if send != nil {
			b.queue(job{send, "Couldn't move the issue"})
		}
	case issuesui.AddLane:
		b.queue(job{func(ctx context.Context) error { return b.flow.AddLane(ctx, in.Key) }, "Couldn't add the list"})
	case issuesui.HideLane:
		b.queue(job{func(ctx context.Context) error { return b.flow.HideLane(ctx, in.Key) }, "Couldn't remove the list"})
	default:
		return false
	}
	return true
}

// keeper keeps how a project's issues are shown.
type keeper struct {
	store           store.Store
	server, project string
}

func (k keeper) Board(v any) error    { return k.store.Board(k.server, k.project, v) }
func (k keeper) SetBoard(v any) error { return k.store.SetBoard(k.server, k.project, v) }

// world is GitLab for one project.
type world struct {
	c  *gitlab.Client
	id int
}

// most is how many open issues a board may have.
const most = 2000

func person(u gitlab.User) model.Person {
	return model.Person{ID: u.ID, Name: u.Name, Username: u.Username}
}

func stone(m *gitlab.Milestone) *model.Milestone {
	if m == nil {
		return nil
	}
	return &model.Milestone{ID: m.ID, Title: m.Title, Due: m.Due}
}

func issuesOf(all []gitlab.Issue) []model.Issue {
	out := make([]model.Issue, len(all))
	for i, is := range all {
		o := model.Issue{ID: is.ID, IID: is.IID, Title: is.Title, State: is.State, Labels: is.Labels, Milestone: stone(is.Milestone),
			Author: is.Author.Name, URL: is.URL, Description: is.Description, Updated: is.Updated, Task: is.Type == "task"}
		for _, p := range is.Assignees {
			o.Assignees = append(o.Assignees, person(p))
		}
		if is.ClosedAt != nil {
			o.Closed = *is.ClosedAt
		}
		out[i] = o
	}
	return out
}

func (w *world) Open(ctx context.Context) ([]model.Issue, error) {
	all, err := w.c.Issues(ctx, w.id, url.Values{"state": {"opened"}, "order_by": {"relative_position"}, "sort": {"asc"}}, most)
	return issuesOf(all), err
}

func (w *world) Closed(ctx context.Context) ([]model.Issue, error) {
	all, err := w.c.Issues(ctx, w.id, url.Values{"state": {"closed"}, "order_by": {"updated_at"}, "sort": {"desc"}, "per_page": {"50"}}, 50)
	out := issuesOf(all)
	slices.SortStableFunc(out, func(a, b model.Issue) int { return b.Closed.Compare(a.Closed) })
	return out, err
}

func (w *world) Boards(ctx context.Context) ([]model.Board, error) {
	all, err := w.c.Boards(ctx, w.id)
	out := make([]model.Board, len(all))
	for i, b := range all {
		lists := slices.Clone(b.Lists)
		slices.SortStableFunc(lists, func(x, y gitlab.List) int { return cmp.Compare(x.Position, y.Position) })
		out[i] = model.Board{ID: b.ID, Name: b.Name}
		for _, l := range lists {
			m := model.List{ID: l.ID, Milestone: stone(l.Milestone)}
			if l.Label != nil {
				m.Label = l.Label.Name
			}
			if l.Assignee != nil {
				p := person(*l.Assignee)
				m.Assignee = &p
			}
			out[i].Lists = append(out[i].Lists, m)
		}
	}
	return out, err
}

func (w *world) Labels(ctx context.Context) ([]model.Label, error) {
	all, err := w.c.Labels(ctx, w.id)
	out := make([]model.Label, len(all))
	for i, l := range all {
		out[i] = model.Label{ID: l.ID, Name: l.Name, Color: l.Color}
	}
	return out, err
}

func (w *world) Milestones(ctx context.Context) ([]model.Milestone, error) {
	all, err := w.c.Milestones(ctx, w.id)
	out := make([]model.Milestone, len(all))
	for i := range all {
		out[i] = *stone(&all[i])
	}
	return out, err
}

func (w *world) People(ctx context.Context) ([]model.Person, error) {
	all, err := w.c.Members(ctx, w.id)
	out := make([]model.Person, len(all))
	for i, u := range all {
		out[i] = person(u)
	}
	return out, err
}

func (w *world) Change(ctx context.Context, c issues.Change) (model.Issue, error) {
	ch := gitlab.IssueChange{Title: c.Title, Description: c.Description, AddLabels: c.AddLabels, RemoveLabels: c.RemoveLabels, Assignees: c.Assignees, Milestone: c.Milestone}
	switch {
	case c.Close:
		ch.Event = "close"
	case c.Reopen:
		ch.Event = "reopen"
	}
	is, err := w.c.EditIssue(ctx, w.id, c.IID, ch)
	if err != nil {
		return model.Issue{}, err
	}
	return issuesOf([]gitlab.Issue{is})[0], w.c.Reorder(ctx, w.id, c.IID, c.Above, c.Below)
}

func (w *world) One(ctx context.Context, iid int) (model.Issue, error) {
	is, err := w.c.OneIssue(ctx, w.id, iid)
	return issuesOf([]gitlab.Issue{is})[0], err
}

func (w *world) Add(ctx context.Context, f issues.Fields) (model.Issue, error) {
	is, err := w.c.AddIssue(ctx, w.id, f.Title, f.Description, f.Labels, f.Assignees, f.Milestone)
	return issuesOf([]gitlab.Issue{is})[0], err
}

func (w *world) Newest(ctx context.Context) (model.Issue, error) {
	all, err := w.c.Issues(ctx, w.id, url.Values{"order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"1"}}, 1)
	if err != nil || len(all) == 0 {
		return model.Issue{}, err
	}
	return issuesOf(all)[0], nil
}

func (w *world) AddList(ctx context.Context, board, label int) error {
	return w.c.AddList(ctx, w.id, board, label)
}

func (w *world) DropList(ctx context.Context, board, list int) error {
	return w.c.DropList(ctx, w.id, board, list)
}

// Save does what the form of an issue asks.
func Save(ctx context.Context, c *gitlab.Client, p model.Project, in issuesui.Save) issuesui.Saved {
	out := issuesui.Saved{Project: in.Project, IID: in.IID}
	w := &world{c: c, id: p.ID}
	if in.IID == 0 {
		is, err := issues.Create(ctx, w, in.Now)
		switch out.Made = is.IID; {
		case err != nil && is.IID != 0:
			out.Partly = err.Error()
		case err != nil:
			out.Failed = kit.Shorten(err.Error(), 600)
		}
		return out
	}
	var changed *issues.ChangedError
	err := issues.Save(ctx, w, in.IID, in.Was, in.Now)
	if errors.As(err, &changed) {
		out.Theirs = &changed.Description
	}
	if err != nil {
		out.Failed = kit.Shorten(err.Error(), 600)
	}
	return out
}
