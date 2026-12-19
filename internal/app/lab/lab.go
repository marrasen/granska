// Package lab is GitLab as granska's flows want it: the client, and what the lists and the marks ask of it.
package lab

import (
	"cmp"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/mark"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/ui/review"
)

// Lab is GitLab as the flows want it.
type Lab struct {
	*gitlab.Client
	Server string
	Token  string

	mu    sync.Mutex
	me    gitlab.User    // the user, once asked for
	paths map[int]string // projects' by their numbers, once asked for
}

// TokenFile is where the token for a server is kept, in dir. One given for https is never sent where all can read it,
// as http:// with the same name would have it, so that is another server with a token of its own.
func TokenFile(dir, server string) string {
	return filepath.Join(dir, "token-"+url.QueryEscape(strings.TrimPrefix(server, "https://")))
}

// Refused reports whether another token might help.
func Refused(err error) bool {
	var e *gitlab.Error
	return errors.As(err, &e) && e.Token() || errors.Is(err, repo.ErrToken)
}

// New is GitLab at server, asked with token.
func New(server, token string) (*Lab, error) {
	c, err := gitlab.New(server, token, http.DefaultTransport)
	return &Lab{Client: c, Server: server, Token: token}, err
}

// MyID is the user's number.
func (l *Lab) MyID(ctx context.Context) (int, error) {
	me, err := l.Myself(ctx)
	return me.ID, err
}

// Myself is the user.
func (l *Lab) Myself(ctx context.Context) (gitlab.User, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.me.ID == 0 {
		u, err := l.Me(ctx)
		if err != nil {
			return gitlab.User{}, fmt.Errorf("getting your GitLab user: %w", err)
		}
		l.me = u
	}
	return l.me, nil
}

// Model is a merge request of project as granska holds it.
func (l *Lab) Model(project string, m gitlab.MR) model.MR {
	out := model.MR{Server: l.Server, Project: project, IID: m.IID, Title: m.Title, State: m.State, Author: m.Author.Name, Source: m.Source, Target: m.Target,
		URL: m.URL, Base: m.Refs.Base, Head: m.Refs.Head, Draft: m.Draft, Updated: m.Updated}
	if out.Head == "" {
		out.Head = m.SHA
	}
	if m.MergedAt != nil {
		out.Merged = *m.MergedAt
	}
	out.Created, out.Comments, out.Conflicts = m.Created, m.Comments, m.Conflicts
	for _, b := range m.Labels {
		out.Labels = append(out.Labels, b.Name)
		if b.Color != "" {
			if out.Colours == nil {
				out.Colours = map[string]string{}
			}
			out.Colours[b.Name] = b.Color
		}
	}
	for _, r := range m.Reviewers {
		out.Reviewers = append(out.Reviewers, r.Name)
	}
	return out
}

// Projects implements [home.Server].
func (l *Lab) Projects(ctx context.Context) ([]model.Project, error) {
	all, err := l.Client.Projects(ctx)
	out := make([]model.Project, len(all))
	for i, p := range all {
		out[i] = model.Project{ID: p.ID, Path: p.Path}
	}
	return out, err
}

// most is how many merge requests a list may have.
const most = 2000

func (l *Lab) find(ctx context.Context, p model.Project, query url.Values) ([]home.Found, error) {
	me, err := l.MyID(ctx)
	if err != nil {
		return nil, err
	}
	query.Set("with_labels_details", "true")
	all, err := l.MRs(ctx, p.ID, query, most)
	if err != nil {
		return nil, err
	}
	out := make([]home.Found, len(all))
	for i, m := range all {
		out[i] = home.Found{MR: l.Model(p.Path, m), Mine: m.Author.ID == me}
	}
	return out, nil
}

// Open implements [home.Server].
func (l *Lab) Open(ctx context.Context, p model.Project) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"opened"}})
}

// Merged implements [home.Server].
func (l *Lab) Merged(ctx context.Context, p model.Project, since time.Time) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"merged"}, "merged_after": {since.UTC().Format(time.RFC3339)}})
}

// Updated implements [home.Server].
func (l *Lab) Updated(ctx context.Context, p model.Project, since time.Time) ([]home.Found, error) {
	return l.find(ctx, p, url.Values{"state": {"all"}, "updated_after": {since.UTC().Format(time.RFC3339)}})
}

// Reacted implements [home.Server].
func (l *Lab) Reacted(ctx context.Context, p model.Project, since time.Time) ([]int, error) {
	all, err := l.MRs(ctx, p.ID, url.Values{"state": {"all"}, "my_reaction_emoji": {mark.Emoji}, "updated_after": {since.UTC().Format(time.RFC3339)}}, most)
	out := make([]int, len(all))
	for i, m := range all {
		out[i] = m.IID
	}
	return out, err
}

// Mark implements [home.Server].
func (l *Lab) Mark(ctx context.Context, p model.Project, iid int) (*home.Noted, error) {
	me, err := l.MyID(ctx)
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
func (l *Lab) Same(ctx context.Context, p model.Project, iid int, a, b string) (bool, error) {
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
func (l *Lab) Events(ctx context.Context, p model.Project) ([]model.Event, error) {
	me, err := l.MyID(ctx)
	if err != nil {
		return nil, err
	}
	all, err := l.ProjectEvents(ctx, p.ID)
	return l.events(all, me, func(int) string { return p.Path }), err
}

// Happened implements [home.Server].
func (l *Lab) Happened(ctx context.Context, p model.Project, from, to time.Time, most int) ([]model.Event, bool, error) {
	me, err := l.MyID(ctx)
	if err != nil {
		return nil, false, err
	}
	all, err := l.Client.Happened(ctx, p.ID, from, to, most)
	path := func(int) string { return p.Path }
	if p.ID == 0 {
		path = func(id int) string { return l.path(ctx, id) }
	}
	return l.events(all, me, path), len(all) >= most, err
}

// path is a project's, by its number, or "" if it can't be read.
func (l *Lab) path(ctx context.Context, id int) string {
	l.mu.Lock()
	path, ok := l.paths[id]
	l.mu.Unlock()
	if ok {
		return path
	}
	p, err := l.Project(ctx, strconv.Itoa(id))
	if e := (*gitlab.Error)(nil); err != nil && !errors.As(err, &e) {
		return "" // the network's fault, so ask again the next time
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.paths == nil {
		l.paths = map[int]string{}
	}
	l.paths[id] = p.Path
	return p.Path
}

// events are GitLab's as granska holds them, without those it has nothing to say of. path is a project's, by its number.
func (l *Lab) events(all []gitlab.Event, me int, path func(int) string) []model.Event {
	var out []model.Event
	for _, e := range all {
		m := model.Event{ID: e.ID, At: e.At, Who: e.Author.Name, Mine: e.Author.ID == me, What: e.Action, Title: e.Title}
		kind := e.Type
		switch {
		case e.Push != nil:
			switch {
			case strings.HasPrefix(e.Action, "deleted"):
				m.What = "deleted branch " + e.Push.Ref
			case e.Push.Commits == 1:
				m.What = "pushed a commit to " + e.Push.Ref
			case e.Push.Commits > 0:
				m.What = fmt.Sprintf("pushed %d commits to %s", e.Push.Commits, e.Push.Ref)
			case e.Push.Ref == "": // of many branches at once
				m.What = "pushed several branches"
			default:
				m.What = "created branch " + e.Push.Ref
			}
			m.Title, kind = e.Push.Title, "push"
		case e.Note != nil:
			if _, ours := mark.Parse(e.Note.Body); ours {
				m.What = "reviewed"
			} else {
				m.What = "commented on"
			}
			m.IID, kind = e.Note.IID, e.Note.Type
		default:
			m.IID = e.IID
			if m.What == "accepted" {
				m.What = "merged"
			}
		}
		switch strings.ToLower(kind) {
		case "push", "mergerequest":
		case "issue", "workitem":
			m.Issue = true
		default:
			continue
		}
		if m.Project = path(e.Project); e.Push != nil && e.Push.To != "" && m.Project != "" {
			m.Link = l.Server + "/" + m.Project + "/-/commit/" + e.Push.To
		}
		out = append(out, m)
	}
	return out
}

// Write implements [home.Server].
func (l *Lab) Write(ctx context.Context, p model.Project, iid, note int, m mark.Mark) (int, error) {
	if note != 0 {
		return note, l.EditNote(ctx, p.ID, iid, note, m.Format())
	}
	return l.AddNote(ctx, p.ID, iid, m.Format())
}

// React implements [home.Server].
func (l *Lab) React(ctx context.Context, p model.Project, iid int) error {
	_, err := l.Client.React(ctx, p.ID, iid, mark.Emoji)
	return err
}

// Erase implements [home.Server]. The reaction goes first, as the comment is what counts.
func (l *Lab) Erase(ctx context.Context, p model.Project, iid, note int) error {
	me, err := l.MyID(ctx)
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

// Say puts what the user says on the server. It returns whether the words are there, as a thread may take an answer and
// still refuse to be resolved.
func (l *Lab) Say(ctx context.Context, project int, mr model.MR, r model.Remark) (bool, error) {
	if r.Thread != "" {
		if r.Body != "" {
			if err := l.Reply(ctx, project, mr.IID, r.Thread, r.Body); err != nil {
				return false, err
			}
		}
		if r.Resolve != nil {
			return r.Body != "", l.Resolve(ctx, project, mr.IID, r.Thread, *r.Resolve)
		}
		return true, nil
	}
	if r.On == nil {
		_, err := l.AddNote(ctx, project, mr.IID, r.Body)
		return err == nil, err
	}
	all, err := l.Versions(ctx, project, mr.IID)
	if err != nil {
		return false, err
	}
	// The one on screen, which need not be the newest. One with the same head may have been compared with another base.
	i := slices.IndexFunc(all, func(v gitlab.Version) bool { return v.Head == mr.Head && v.Base == mr.Base })
	if i < 0 {
		return false, errors.New("GitLab no longer has the version you're viewing. Show the new version to comment on it")
	}
	end := func(n model.Line) gitlab.End {
		path := r.On.New
		if path == "" {
			path = r.On.Old
		}
		e := gitlab.End{Code: fmt.Sprintf("%x_%d_%d", sha1.Sum([]byte(path)), n.Old, n.New), OldLine: n.Old, NewLine: n.New}
		if n.Came {
			e.Type, e.OldLine = "new", 0
		}
		if n.Went {
			e.Type, e.NewLine = "old", 0
		}
		return e
	}
	first, last := end(r.On.First), end(r.On.Last)
	at := gitlab.Position{Type: "text", Base: all[i].Base, Start: all[i].Start, Head: all[i].Head, OldPath: cmp.Or(r.On.Old, r.On.New), NewPath: cmp.Or(r.On.New, r.On.Old),
		OldLine: last.OldLine, NewLine: last.NewLine}
	if first != last {
		at.Range = &gitlab.Range{Start: first, End: last}
	}
	err = l.AddDiscussion(ctx, project, mr.IID, r.Body, at)
	if e := (*gitlab.Error)(nil); at.Range != nil && errors.As(err, &e) && e.Status == http.StatusBadRequest { // then about the last line alone
		at.Range = nil
		err = l.AddDiscussion(ctx, project, mr.IID, r.Body, at)
	}
	return err == nil, err
}

// About reads what there is to read about a merge request besides its code. What can't be read stays as it was.
func (l *Lab) About(ctx context.Context, project, iid int, a *review.About) {
	m, err := l.MR(ctx, project, iid)
	if err != nil {
		a.Failed = "Couldn't read the description. " + err.Error()
	} else if a.Description = m.About; m.State != "opened" {
		a.Approval = nil
	}
	if m.State == "opened" {
		if got, err := l.Approvals(ctx, project, iid); err != nil {
			a.Failed = strings.TrimSpace(a.Failed + "\nCouldn't read the approvals. " + err.Error())
		} else {
			a.Approval = &model.Approval{Mine: got.Mine, May: got.May}
			for _, by := range got.By {
				a.Approval.By = append(a.Approval.By, by.User.Name)
			}
		}
	}
	all, err := l.Discussions(ctx, project, iid)
	if err != nil {
		a.Failed = strings.TrimSpace(a.Failed + "\nCouldn't read the comments. " + err.Error())
		return
	}
	a.Threads = nil
	for _, d := range all {
		t := model.Thread{ID: d.ID}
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
				if t.Whole = p.Type == "file"; t.Whole && p.NewPath != "" {
					t.Path, t.Old = p.NewPath, false
				}
			}
			t.Resolved, t.Closes = n.Resolved, t.Closes || n.Resolvable
			t.Notes = append(t.Notes, model.Note{Author: n.Author.Name, At: n.Created, Body: n.Body})
		}
		if len(t.Notes) > 0 {
			a.Threads = append(a.Threads, t)
		}
	}
}
