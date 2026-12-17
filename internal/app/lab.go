package app

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/mark"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/review"
)

// lab is GitLab as the flows want it.
type lab struct {
	*gitlab.Client
	server string

	mu sync.Mutex
	id int // the user's, once asked for
}

func newLab(server, token string) (*lab, error) {
	c, err := gitlab.New(server, token, http.DefaultTransport)
	return &lab{Client: c, server: server}, err
}

// me is the user's number.
func (l *lab) me(ctx context.Context) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.id == 0 {
		u, err := l.Me(ctx)
		if err != nil {
			return 0, fmt.Errorf("asking who you are: %w", err)
		}
		l.id = u.ID
	}
	return l.id, nil
}

func (l *lab) model(project string, m gitlab.MR) model.MR {
	out := model.MR{Server: l.server, Project: project, IID: m.IID, Title: m.Title, State: m.State, Author: m.Author.Name, Source: m.Source, Target: m.Target,
		URL: m.URL, Base: m.Refs.Base, Head: m.Refs.Head, Draft: m.Draft, Updated: m.Updated}
	if out.Head == "" {
		out.Head = m.SHA
	}
	if m.MergedAt != nil {
		out.Merged = *m.MergedAt
	}
	return out
}

// Projects implements [home.Server].
func (l *lab) Projects(ctx context.Context) ([]model.Project, error) {
	all, err := l.Client.Projects(ctx)
	out := make([]model.Project, len(all))
	for i, p := range all {
		out[i] = model.Project{ID: p.ID, Path: p.Path}
	}
	return out, err
}

// most is how many merge requests a list may have.
const most = 2000

func (l *lab) find(ctx context.Context, p model.Project, query url.Values) ([]home.Found, error) {
	me, err := l.me(ctx)
	if err != nil {
		return nil, err
	}
	all, err := l.MRs(ctx, p.ID, query, most)
	if err != nil {
		return nil, err
	}
	out := make([]home.Found, len(all))
	for i, m := range all {
		out[i] = home.Found{MR: l.model(p.Path, m), Mine: m.Author.ID == me}
	}
	return out, nil
}

// Open implements [home.Server].
func (l *lab) Open(ctx context.Context, p model.Project) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"opened"}})
}

// Merged implements [home.Server].
func (l *lab) Merged(ctx context.Context, p model.Project, since time.Time) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"merged"}, "merged_after": {since.UTC().Format(time.RFC3339)}})
}

// Updated implements [home.Server].
func (l *lab) Updated(ctx context.Context, p model.Project, since time.Time) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"all"}, "updated_after": {since.UTC().Format(time.RFC3339)}})
}

// Reacted implements [home.Server].
func (l *lab) Reacted(ctx context.Context, p model.Project, since time.Time) ([]int, error) {
	all, err := l.MRs(ctx, p.ID, url.Values{"state": {"all"}, "my_reaction_emoji": {mark.Emoji}, "updated_after": {since.UTC().Format(time.RFC3339)}}, most)
	out := make([]int, len(all))
	for i, m := range all {
		out[i] = m.IID
	}
	return out, err
}

// Mark implements [home.Server].
func (l *lab) Mark(ctx context.Context, p model.Project, iid int) (*home.Noted, error) {
	me, err := l.me(ctx)
	if err != nil {
		return nil, err
	}
	notes, err := l.Notes(ctx, p.ID, iid)
	if err != nil {
		return nil, err
	}
	for _, n := range notes { // the newest first
		if n.Author.ID == me && !n.System {
			if m, ok := mark.Parse(n.Body); ok {
				return &home.Noted{Mark: m, Note: n.ID}, nil
			}
		}
	}
	return nil, nil
}

// Same implements [home.Server].
func (l *lab) Same(ctx context.Context, p model.Project, iid int, a, b string) (bool, error) {
	all, err := l.Versions(ctx, p.ID, iid)
	if err != nil {
		return false, err
	}
	patch := func(head string) string {
		if i := slices.IndexFunc(all, func(v gitlab.Version) bool { return v.Head == head }); i >= 0 {
			return all[i].Patch
		}
		return ""
	}
	return patch(a) != "" && patch(a) == patch(b), nil
}

// Events implements [home.Server].
func (l *lab) Events(ctx context.Context, p model.Project) ([]model.Event, error) {
	all, err := l.ProjectEvents(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for _, e := range all {
		m := model.Event{At: e.At, Who: e.Author.Name, What: e.Action, Project: p.Path}
		switch {
		case e.Push != nil:
			switch {
			case strings.HasPrefix(e.Action, "deleted"):
				m.What = "deleted the branch " + e.Push.Ref
			case e.Push.Commits == 1:
				m.What = "pushed a commit to " + e.Push.Ref
			case e.Push.Commits > 0:
				m.What = fmt.Sprintf("pushed %d commits to %s", e.Push.Commits, e.Push.Ref)
			default:
				m.What = "made the branch " + e.Push.Ref
			}
			m.Title = e.Push.Title
		case e.Note != nil:
			if e.Note.Type != "MergeRequest" {
				continue
			}
			if _, ours := mark.Parse(e.Note.Body); ours {
				m.What = "reviewed"
			} else {
				m.What = "commented on"
			}
			m.IID, m.Title = e.Note.IID, e.Title
		case strings.EqualFold(e.Type, "MergeRequest"):
			m.IID, m.Title = e.IID, e.Title
			if m.What == "accepted" {
				m.What = "merged"
			}
		default:
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// Write implements [home.Server].
func (l *lab) Write(ctx context.Context, p model.Project, iid, note int, m mark.Mark) (int, error) {
	if note != 0 {
		return note, l.EditNote(ctx, p.ID, iid, note, m.Format())
	}
	return l.AddNote(ctx, p.ID, iid, m.Format())
}

// React implements [home.Server].
func (l *lab) React(ctx context.Context, p model.Project, iid int) error {
	_, err := l.Client.React(ctx, p.ID, iid, mark.Emoji)
	return err
}

// Erase implements [home.Server]. The reaction goes first, as the comment is what counts.
func (l *lab) Erase(ctx context.Context, p model.Project, iid, note int) error {
	me, err := l.me(ctx)
	if err != nil {
		return err
	}
	all, err := l.Reactions(ctx, p.ID, iid)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.User.ID == me && r.Name == mark.Emoji {
			if err := l.Unreact(ctx, p.ID, iid, r.ID); err != nil {
				return err
			}
		}
	}
	return l.DeleteNote(ctx, p.ID, iid, note)
}

// about reads what there is to read about a merge request besides its code.
func (l *lab) about(ctx context.Context, project, iid int) (a review.About) {
	m, err := l.MR(ctx, project, iid)
	if err != nil {
		a.Failed = "The description can't be read. " + err.Error()
	}
	a.Description = m.About
	all, err := l.Discussions(ctx, project, iid)
	if err != nil {
		a.Failed = strings.TrimSpace(a.Failed + "\nThe comments can't be read. " + err.Error())
	}
	for _, d := range all {
		var t model.Thread
		for _, n := range d.Notes {
			if n.System {
				continue
			}
			if p := n.Position; p != nil && len(t.Notes) == 0 {
				t.Head = p.Head
				if t.Path, t.Line = p.NewPath, p.NewLine-1; p.NewLine == 0 {
					t.Path, t.Line, t.Old = p.OldPath, p.OldLine-1, true
				}
				t.Line = max(0, t.Line)
			}
			t.Resolved = n.Resolved
			t.Notes = append(t.Notes, model.Note{Author: n.Author.Name, At: n.Created, Body: n.Body})
		}
		if len(t.Notes) > 0 {
			a.Threads = append(a.Threads, t)
		}
	}
	return a
}
