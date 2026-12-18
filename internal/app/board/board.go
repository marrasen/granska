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
	go b.work(b.ctx)
}

// job is a change for GitLab, and what to say if it fails.
type job struct {
	do     func(context.Context) error
	failed string
}

// work sends the changes in turn, so that GitLab gets them in the order they were made.
func (b *Board) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-b.jobs:
			err := j.do(ctx)
			if ctx.Err() != nil {
				return
			}
			b.push()
			if err != nil {
				b.tell(j.failed, err)
			}
		}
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
		if send := b.flow.Move(in.IID, in.From, in.To, in.Index); send != nil {
			b.push()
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
			Author: is.Author.Name, URL: is.URL, Description: is.Description, Updated: is.Updated}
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

func (w *world) Change(ctx context.Context, c issues.Change) error {
	ch := gitlab.IssueChange{AddLabels: c.AddLabels, RemoveLabels: c.RemoveLabels, Assignees: c.Assignees, Milestone: c.Milestone}
	switch {
	case c.Close:
		ch.Event = "close"
	case c.Reopen:
		ch.Event = "reopen"
	}
	if err := w.c.EditIssue(ctx, w.id, c.IID, ch); err != nil {
		return err
	}
	return w.c.Reorder(ctx, w.id, c.IID, c.Above, c.Below)
}

func (w *world) AddList(ctx context.Context, board, label int) error {
	return w.c.AddList(ctx, w.id, board, label)
}

func (w *world) DropList(ctx context.Context, board, list int) error {
	return w.c.DropList(ctx, w.id, board, list)
}

// Thread is an issue as GitLab has it now, with its comments.
func Thread(ctx context.Context, c *gitlab.Client, p model.Project, iid int) issuesui.Thread {
	t := issuesui.Thread{Project: p.Path, IID: iid}
	var is gitlab.Issue
	var notes []gitlab.Note
	var failed [2]error
	var wg sync.WaitGroup
	wg.Go(func() { is, failed[0] = c.OneIssue(ctx, p.ID, iid) })
	wg.Go(func() { notes, failed[1] = c.IssueNotes(ctx, p.ID, iid) })
	wg.Wait()
	if err := errors.Join(failed[:]...); err != nil {
		t.Failed = "Couldn't load the issue. " + kit.Shorten(err.Error(), 300)
	}
	if is.IID != 0 {
		t.Issue = issuesOf([]gitlab.Issue{is})[0]
	}
	for _, n := range notes {
		if !n.System {
			t.Notes = append(t.Notes, model.Note{Author: n.Author.Name, At: n.Created, Body: n.Body})
		}
	}
	t.Now = time.Now()
	return t
}
