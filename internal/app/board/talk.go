package board

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/model"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim/chat"
	"github.com/marrasen/gunim/widget"
)

// listens is how often GitLab is asked for new comments while an issue's tab is open.
const listens = time.Minute

// Talk is the work behind an issue's tab: the issue, and what is said about it.
type Talk struct {
	*issues.Talk
	l       atomic.Pointer[lab.Lab]
	project string
	iid     int
	works   bool
	Shown   bool // a tab shows it, for the one who starts it
	show    func(issuesui.Thread)
	say     func(kit.Told)
	kick    chan struct{}
	jobs    chan job
	stop    context.CancelFunc // ends with the tab
	end     context.CancelFunc // ends all of it

	mu sync.Mutex // one state at a time to the screen
}

// NewTalk makes the work behind an issue's tab. It is started with [Talk.Start].
func NewTalk(l *lab.Lab, p model.Project, iid int) *Talk {
	t := &Talk{project: p.Path, iid: iid, stop: func() {}, end: func() {}, kick: make(chan struct{}, 1), jobs: make(chan job, 64)}
	t.l.Store(l)
	t.Talk = issues.NewTalk(&one{&t.l, p, iid}, model.Issue{IID: iid}, time.Now)
	return t
}

// Use has it ask l from now on, as after another token was given. It reports false if that is another server, which
// what was written isn't for.
func (t *Talk) Use(l *lab.Lab) bool {
	if t.l.Load().Server != l.Server {
		return false
	}
	t.l.Store(l)
	return true
}

// Start keeps what show shows up to date, and has say tell what went wrong, until Stop. They are called from other
// goroutines, one at a time. It may be started again after Stop.
func (t *Talk) Start(ctx context.Context, show func(issuesui.Thread), say func(kit.Told)) {
	if !t.works {
		t.works = true
		t.show, t.say = show, say
		all, end := context.WithCancel(ctx)
		t.end = end
		go t.work(all)
	}
	tab, stop := context.WithCancel(ctx)
	t.stop = stop
	go t.listen(tab)
}

// Stop ends the asking as the tab closes. What was sent still goes, and what was written stays, until End.
func (t *Talk) Stop() { t.stop() }

// End ends it for good.
func (t *Talk) End() { t.stop(); t.end() }

// Again shows the state once more, as for a window that has just opened.
func (t *Talk) Again() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.show(issuesui.Thread{Project: t.project, IID: t.iid, TalkView: t.View(), Now: time.Now()})
}

func (t *Talk) listen(ctx context.Context) {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-t.kick:
		}
		me, err := t.l.Load().Myself(ctx)
		if err == nil {
			t.Me(person(me))
			err = t.Sync(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		t.Again()
		wait = max(listens, tooOften(err))
	}
}

// work sends what the user wrote, in turn.
func (t *Talk) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-t.jobs:
			err := j.do(ctx)
			t.Again()
			if err != nil {
				t.mu.Lock()
				t.say(kit.Told{Title: j.failed, Body: kit.Shorten(err.Error(), 600), Kind: widget.ToastError})
				t.mu.Unlock()
			}
		}
	}
}

// Hear does what the tab asks.
func (t *Talk) Hear(in any) {
	send := func(do func(context.Context) error, failed string) {
		if do == nil {
			return
		}
		select {
		case t.jobs <- job{do, failed}:
		default: // 64 are waiting
			t.say(kit.Told{Title: failed, Body: "Too many changes at once. Wait a moment and try again", Kind: widget.ToastError})
		}
	}
	switch in := in.(type) {
	case issuesui.Read:
		select {
		case t.kick <- struct{}{}:
		default:
		}
		return
	case chat.Drafted:
		t.Write(in.Text) // the screen has it already
		return
	case chat.Submitted:
		send(t.Send(in.Text), "Couldn't send the comment")
	case chat.RetryAsked:
		send(t.Talk.Again(in.ID), "Couldn't send the comment")
	case chat.ReplyAsked:
		t.Reply(in.ID)
	case chat.EditAsked:
		t.Change(in.ID)
	case chat.Cancelled:
		t.Cancel()
	case chat.WithdrawAsked:
		send(t.Drop(in.ID), "Couldn't delete the comment")
	case chat.ReactionToggled:
		if name := issues.EmojiName(in.Emoji); name != "" {
			send(t.React(in.ID, name), "Couldn't react")
		}
	default:
		return
	}
	t.Again()
}

// one is GitLab for one issue.
type one struct {
	l   *atomic.Pointer[lab.Lab]
	p   model.Project
	iid int
}

func (o *one) Read(ctx context.Context) (model.Issue, []model.Comment, error) {
	var is gitlab.Issue
	var threads []gitlab.Discussion
	var mine []gitlab.Reaction
	var failed [2]error
	var wg sync.WaitGroup
	wg.Go(func() { is, failed[0] = o.l.Load().OneIssue(ctx, o.p.ID, o.iid) })
	wg.Go(func() { threads, failed[1] = o.l.Load().IssueThreads(ctx, o.p.ID, o.iid) })
	wg.Go(func() { mine, _ = o.l.Load().IssueReactions(ctx, o.p.ID, o.iid, 0) })
	wg.Wait()
	if err := errors.Join(failed[:]...); err != nil {
		return model.Issue{}, nil, err
	}
	out := []model.Comment{{Author: person(is.Author), At: is.Created, Body: is.Description, Reactions: reactions(mine)}}
	var ids []int
	for _, d := range threads {
		for i, n := range d.Notes {
			if n.System {
				continue
			}
			c := model.Comment{ID: n.ID, Thread: d.ID, Author: person(n.Author), At: n.Created, Body: n.Body}
			if i > 0 {
				c.Answers = d.Notes[0].ID
			}
			out, ids = append(out, c), append(ids, n.ID)
		}
	}
	extra := o.l.Load().NoteExtras(ctx, o.p.Path, o.p.ID, o.iid, ids)
	for i := range out[1:] {
		x := extra[out[i+1].ID]
		out[i+1].Edited, out[i+1].Reactions = x.Edited, reactions(x.Reactions)
	}
	issues.InTime(out[1:])
	return issuesOf([]gitlab.Issue{is})[0], out, nil
}

func reactions(all []gitlab.Reaction) (out []model.Reaction) {
	at := map[string]int{}
	for _, r := range all {
		i, ok := at[r.Name]
		if !ok {
			i = len(out)
			at[r.Name], out = i, append(out, model.Reaction{Name: r.Name})
		}
		out[i].Who = append(out[i].Who, person(r.User))
	}
	return out
}

func (o *one) Family(ctx context.Context) (model.Family, error) {
	parent, kids, err := o.l.Load().Family(ctx, o.p.Path, o.iid)
	if err != nil {
		return model.Family{}, err
	}
	var f model.Family
	here := url.Values{"per_page": {"100"}}
	relative := func(r gitlab.Relative) model.Relative {
		out := model.Relative{Issue: model.Issue{Title: r.Title, State: "opened", URL: r.URL}}
		if r.State == "CLOSED" {
			out.State = "closed"
		}
		out.IID, _ = strconv.Atoi(r.IID)
		if r.Reference != o.p.Path+"#"+r.IID {
			out.Elsewhere = r.Reference
		}
		return out
	}
	if parent != nil {
		p := relative(*parent)
		f.Parent = &p
	}
	for _, k := range kids {
		r := relative(k)
		if f.Kids = append(f.Kids, r); r.Elsewhere == "" {
			here.Add("iids[]", k.IID)
		}
	}
	if len(here["iids[]"]) > 0 { // for who has them, and their labels. Without it there is still what they are
		all, _ := o.l.Load().Issues(ctx, o.p.ID, here, len(f.Kids))
		for _, is := range issuesOf(all) {
			if i := slices.IndexFunc(f.Kids, func(k model.Relative) bool { return k.Elsewhere == "" && k.IID == is.IID }); i >= 0 {
				f.Kids[i].Issue = is
			}
		}
	}
	slices.SortStableFunc(f.Kids, func(a, b model.Relative) int { return strings.Compare(b.State, a.State) }) // the open ones first, as in GitLab
	return f, nil
}

// Labels are the colours of the project's labels, by their names.
func (o *one) Labels(ctx context.Context) (map[string]string, error) {
	all, err := o.l.Load().Labels(ctx, o.p.ID)
	out := map[string]string{}
	for _, l := range all {
		out[l.Name] = l.Color
	}
	return out, err
}

func (o *one) People(ctx context.Context) ([]model.Person, error) {
	return (&world{c: o.l.Load().Client, id: o.p.ID}).People(ctx)
}

func (o *one) Milestones(ctx context.Context) ([]model.Milestone, error) {
	return (&world{c: o.l.Load().Client, id: o.p.ID}).Milestones(ctx)
}

func (o *one) Add(ctx context.Context, thread, body string) (int, error) {
	return o.l.Load().AddIssueNote(ctx, o.p.ID, o.iid, thread, body)
}

func (o *one) Edit(ctx context.Context, id int, body string) error {
	return o.l.Load().EditIssueNote(ctx, o.p.ID, o.iid, id, body)
}

func (o *one) Delete(ctx context.Context, id int) error {
	return o.l.Load().DeleteIssueNote(ctx, o.p.ID, o.iid, id)
}

func (o *one) React(ctx context.Context, id int, emoji string, on bool) error {
	me, err := o.l.Load().MyID(ctx)
	if err != nil {
		return err
	}
	return o.l.Load().ReactIssue(ctx, o.p.ID, o.iid, id, emoji, me, on)
}
