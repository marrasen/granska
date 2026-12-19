// Package home keeps the list of merge requests to review: those of the projects that the user follows, what they have
// marked as reviewed, and what has changed since. It also sets the mark.
package home

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/mark"
	"github.com/marrasen/granska/internal/model"
)

// Found is a merge request as the server lists it. Its Base isn't known.
type Found struct {
	MR   model.MR
	Mine bool
}

// Noted is the user's own mark in a comment.
type Noted struct {
	mark.Mark
	Note int // the comment's number
}

// Server is GitLab, with the user's token.
type Server interface {
	// Projects are all that the user could follow.
	Projects(ctx context.Context) ([]model.Project, error)
	// Open are a project's open merge requests, and Merged those merged since a time.
	Open(ctx context.Context, p model.Project) ([]Found, error)
	Merged(ctx context.Context, p model.Project, since time.Time) ([]Found, error)
	// Updated are those that something has happened to since a time, of any state.
	Updated(ctx context.Context, p model.Project, since time.Time) ([]Found, error)
	// Reacted are the numbers of those, updated since a time, that have the user's reaction.
	Reacted(ctx context.Context, p model.Project, since time.Time) ([]int, error)
	// Mark finds the user's mark among the comments, or nil.
	Mark(ctx context.Context, p model.Project, iid int) (*Noted, error)
	// Same reports whether two heads of a merge request make the same change to their bases.
	Same(ctx context.Context, p model.Project, iid int, a, b string) (bool, error)
	// Events are the newest things that happened in a project. Happened are those from one time to another, at most most of
	// them, and whether there were more; with the zero project it is what the user did in any, perhaps without what they
	// did to merge requests.
	Events(ctx context.Context, p model.Project) ([]model.Event, error)
	Happened(ctx context.Context, p model.Project, from, to time.Time, most int) ([]model.Event, bool, error)

	// Write writes the mark: in the comment note, or a new one if that is 0. It returns the comment's number.
	Write(ctx context.Context, p model.Project, iid, note int, m mark.Mark) (int, error)
	React(ctx context.Context, p model.Project, iid int) error
	// Erase takes the comment and the reaction away.
	Erase(ctx context.Context, p model.Project, iid, note int) error
}

// Keeper keeps what the flow knows between two runs.
type Keeper interface {
	Home(server string, v any) error
	SetHome(server string, v any) error
}

// Item is a merge request in the list.
type Item struct {
	MR      model.MR `json:"mr"`
	Mine    bool     `json:"mine,omitempty"`
	Mark    *Noted   `json:"mark,omitempty"`
	Reacted bool     `json:"reacted,omitempty"`
	Same    string   `json:"same,omitempty"`  // a head that makes the same change as the one marked
	Other   string   `json:"other,omitempty"` // and one that doesn't
}

// State is how far the review of a merge request has come.
type State int

// The states.
const (
	Unseen   State = iota // not marked
	Changed               // changed since it was marked
	Reviewed              // marked
)

// State is the item's.
func (i Item) State() State {
	switch {
	case i.Mark == nil:
		return Unseen
	case i.Mark.Head == i.MR.Head || i.Same == i.MR.Head:
		return Reviewed
	}
	return Changed
}

// Project is one that the user follows.
type Project struct {
	model.Project
	From   time.Time `json:"from"`            // merged ones from before this time are left out
	Newest time.Time `json:"newest,omitzero"` // the last change known of
	Failed string    `json:"-"`               // why it could not be read the last time
	Silent string    `json:"-"`               // why what happened in it could not

	whole bool // the open ones have all been read since the start
}

// Left is a merge request that the user was reading.
type Left struct {
	MR     model.MR   `json:"mr"`
	At     model.Spot `json:"at"`
	When   time.Time  `json:"when"`
	Viewed int        `json:"viewed"`
	Files  int        `json:"files"`
}

// kept is the flow's state as it is kept.
type kept struct {
	Projects []Project     `json:"projects"`
	Items    []Item        `json:"items"`
	Left     []Left        `json:"left"`
	Events   []model.Event `json:"events"`
	Layout   Layout        `json:"layout,omitempty"`
}

// View is what the screen shows. It isn't changed once made.
type View struct {
	Server   string
	Projects []Project
	Items    []Item // the one that something happened to last first
	Left     []Left // the one read last first
	Events   []model.Event
	Layout   Layout    // of what happened, as the user chose it last
	Synced   time.Time // when the server was last asked, or zero
	Syncing  bool
}

// Flow is the work behind the screen. Its methods may be called at the same time.
type Flow struct {
	server string
	from   Server
	keep   Keeper
	now    func() time.Time

	mu      sync.Mutex
	kept    kept
	synced  time.Time
	running bool
	marked  map[place]bool // marked, or the mark taken back, since the server was last begun to be asked
	aside   map[place]Item // those not in the list whose marks are known all the same
	past    map[month]*stretch
}

// place is a merge request's, among all of a server's.
type place struct {
	project string
	iid     int
}

// New reads what is known about a server's merge requests. now tells the time.
func New(server string, from Server, keep Keeper, now func() time.Time) (*Flow, error) {
	f := &Flow{server: server, from: from, keep: keep, now: now, marked: map[place]bool{}, aside: map[place]Item{}, past: map[month]*stretch{}}
	if err := keep.Home(server, &f.kept); err != nil {
		return nil, fmt.Errorf("reading the merge request list: %w", err)
	}
	return f, nil
}

// View is the state now.
func (f *Flow) View() View {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := View{Server: f.server, Projects: slices.Clone(f.kept.Projects), Items: slices.Clone(f.kept.Items), Left: slices.Clone(f.kept.Left),
		Events: slices.Clone(f.kept.Events), Layout: f.kept.Layout, Synced: f.synced, Syncing: f.running}
	return v
}

// ErrKeep is in the answer of everything that was done and can't be written down on this computer.
var ErrKeep = errors.New("couldn't save the merge request list")

func (f *Flow) save() error {
	if err := f.keep.SetHome(f.server, f.kept); err != nil {
		return fmt.Errorf("%w: %w", ErrKeep, err)
	}
	return nil
}

func (f *Flow) project(path string) *Project {
	for i := range f.kept.Projects {
		if f.kept.Projects[i].Path == path {
			return &f.kept.Projects[i]
		}
	}
	return nil
}

func (f *Flow) item(project string, iid int) *Item {
	for i := range f.kept.Items {
		if m := &f.kept.Items[i]; m.MR.IID == iid && m.MR.Project == project {
			return m
		}
	}
	return nil
}

// Choices are the projects that the user could follow and doesn't.
func (f *Flow) Choices(ctx context.Context) ([]model.Project, error) {
	all, err := f.from.Projects(ctx)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(all, func(p model.Project) bool { return f.project(p.Path) != nil }), nil
}

// start is how long before a project is followed its merged merge requests are listed from.
const start = 14 * 24 * time.Hour

// Add follows a project.
func (f *Flow) Add(p model.Project) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.project(p.Path) != nil {
		return nil
	}
	f.kept.Projects = append(f.kept.Projects, Project{Project: p, From: f.now().Add(-start)})
	slices.SortFunc(f.kept.Projects, func(a, b Project) int { return strings.Compare(a.Path, b.Path) })
	return f.save()
}

// Drop stops following a project. Nothing changes on the server.
func (f *Flow) Drop(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept.Projects = slices.DeleteFunc(f.kept.Projects, func(p Project) bool { return p.Path == path })
	f.kept.Items = slices.DeleteFunc(f.kept.Items, func(i Item) bool { return i.MR.Project == path })
	f.kept.Events = slices.DeleteFunc(f.kept.Events, func(e model.Event) bool { return e.Project == path })
	return f.save()
}

// Clear leaves out the merge requests merged up to and with a time, in one project or, with "", in all. Nothing changes on
// the server. It returns how many there were.
func (f *Flow) Clear(project string, until time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.kept.Projects {
		if p := &f.kept.Projects[i]; (project == "" || p.Path == project) && p.From.Before(until) {
			p.From = until.Add(time.Nanosecond)
		}
	}
	return f.prune(), f.save()
}

// prune drops what is no longer to be listed.
func (f *Flow) prune() int {
	n := len(f.kept.Items)
	old := f.now().Add(-60 * 24 * time.Hour) // of what is done there is no need to know for ever
	f.kept.Items = slices.DeleteFunc(f.kept.Items, func(i Item) bool {
		p := f.project(i.MR.Project)
		return p == nil || i.MR.State == "closed" || i.MR.State == "merged" && (i.MR.Merged.Before(p.From) || i.State() == Reviewed && i.MR.Merged.Before(old))
	})
	slices.SortStableFunc(f.kept.Items, func(a, b Item) int { return b.MR.Updated.Compare(a.MR.Updated) })
	return n - len(f.kept.Items)
}

// Leave notes where the user is in a merge request. One read to its end, or marked, isn't listed as one to go on with.
func (f *Flow) Leave(l Left) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	same := func(o Left) bool { return o.MR.Project == l.MR.Project && o.MR.IID == l.MR.IID }
	f.kept.Left = slices.DeleteFunc(f.kept.Left, same)
	if i := f.item(l.MR.Project, l.MR.IID); l.Viewed < l.Files && (i == nil || i.State() != Reviewed) {
		l.When = f.now()
		f.kept.Left = slices.Insert(f.kept.Left, 0, l)
		f.kept.Left = f.kept.Left[:min(len(f.kept.Left), 5)]
	}
	return f.save()
}

// Spot is where the user was in a merge request, or nothing.
func (f *Flow) Spot(mr model.MR) (model.Spot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.kept.Left {
		if l.MR.Project == mr.Project && l.MR.IID == mr.IID {
			return l.At, l.At.Path != ""
		}
	}
	return model.Spot{}, false
}

// Item is a merge request in the list, or one beside it that [Flow.Look] or [Flow.Mark] was about.
func (f *Flow) Item(project string, iid int) (Item, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.item(project, iid); i != nil {
		return *i, true
	}
	i, ok := f.aside[place{project, iid}]
	return i, ok
}

// Look finds out how a merge request that isn't in the list stands, such as one merged long ago.
func (f *Flow) Look(ctx context.Context, p model.Project, mr model.MR) error {
	f.mu.Lock()
	listed := f.item(mr.Project, mr.IID) != nil
	f.mu.Unlock()
	if listed {
		return nil
	}
	i, err := Item{MR: mr}, error(nil)
	if i.Mark, err = f.from.Mark(ctx, p, mr.IID); err != nil {
		return err
	}
	if err := f.compare(ctx, p, &i); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if at := (place{mr.Project, mr.IID}); !f.marked[at] {
		f.aside[at] = i
	}
	return nil
}

// compare finds out whether a version that came after the one marked makes the same change.
func (f *Flow) compare(ctx context.Context, p model.Project, i *Item) error {
	if i.State() != Changed || i.Other == i.MR.Head {
		return nil
	}
	same, err := f.from.Same(ctx, p, i.MR.IID, i.Mark.Head, i.MR.Head)
	switch {
	case err != nil && ctx.Err() != nil:
		return ctx.Err()
	case err == nil && same:
		i.Same = i.MR.Head
	case err == nil:
		i.Other = i.MR.Head
	}
	return nil
}

// Mark says on the server that the user has reviewed a merge request as it was when they read it, which is mr's Head and
// Base. The comment comes first: a reaction without one would say nothing. The next [Flow.Sync] mends a reaction that fails.
func (f *Flow) Mark(ctx context.Context, p model.Project, mr model.MR, tested bool) error {
	m := mark.Mark{Head: mr.Head, Base: mr.Base, Tested: tested}
	old, err := f.from.Mark(ctx, p, mr.IID)
	if err != nil {
		return err
	}
	note := 0
	if old != nil {
		note = old.Note
	}
	if note, err = f.from.Write(ctx, p, mr.IID, note, m); err != nil {
		return err
	}
	reacted := f.from.React(ctx, p, mr.IID) == nil
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.item(mr.Project, mr.IID)
	if i == nil {
		f.kept.Items = append(f.kept.Items, Item{MR: mr})
		i = f.item(mr.Project, mr.IID)
	}
	i.Mark, i.Reacted, i.Same, i.Other = &Noted{m, note}, reacted, "", ""
	at := place{mr.Project, mr.IID}
	f.marked[at], f.aside[at] = true, *i // the list may not take it, as one merged long ago
	f.kept.Left = slices.DeleteFunc(f.kept.Left, func(o Left) bool { return o.MR.Project == mr.Project && o.MR.IID == mr.IID })
	f.prune()
	return f.save()
}

// Unmark takes the mark back.
func (f *Flow) Unmark(ctx context.Context, p model.Project, mr model.MR) error {
	old, err := f.from.Mark(ctx, p, mr.IID)
	if err != nil {
		return err
	}
	if old != nil {
		if err := f.from.Erase(ctx, p, mr.IID, old.Note); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.item(mr.Project, mr.IID); i != nil {
		i.Mark, i.Reacted, i.Same, i.Other = nil, false, "", ""
	}
	at := place{mr.Project, mr.IID}
	f.marked[at], f.aside[at] = true, Item{MR: mr}
	return f.save()
}

// Sync asks the server what has happened. What can't be read of one project is told with it, and stops none of the others.
// The error is for what can't be kept.
func (f *Flow) Sync(ctx context.Context) error {
	f.mu.Lock()
	if f.running {
		f.mu.Unlock()
		return nil
	}
	f.running = true
	clear(f.marked)
	all := slices.Clone(f.kept.Projects)
	f.mu.Unlock()

	type news struct {
		items  []Item
		newest time.Time
		events []model.Event
		err    error
		silent error
	}
	got := make([]news, len(all))
	var wait sync.WaitGroup
	few := make(chan struct{}, 4) // requests at a time are enough for a small server
	for n, p := range all {
		wait.Go(func() {
			few <- struct{}{}
			defer func() { <-few }()
			g := &got[n]
			if g.items, g.newest, g.err = f.read(ctx, p); g.err == nil {
				g.events, g.silent = f.from.Events(ctx, p.Project)
			}
		})
	}
	wait.Wait()

	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = false
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.synced = f.now()
	for n, g := range got {
		p := f.project(all[n].Path)
		if p == nil || !p.Newest.Equal(all[n].Newest) {
			continue // dropped meanwhile, and perhaps followed again: then what came isn't all there is to know
		}
		if p.Failed, p.Silent = "", ""; g.err != nil {
			p.Failed = g.err.Error()
		} else if g.silent != nil {
			p.Silent = g.silent.Error()
		}
		if g.items == nil {
			continue
		}
		if !p.whole { // an open one that the server no longer lists is gone
			f.kept.Items = slices.DeleteFunc(f.kept.Items, func(i Item) bool {
				return i.MR.Project == p.Path && i.MR.State != "merged" && !slices.ContainsFunc(g.items, func(j Item) bool { return j.MR.IID == i.MR.IID })
			})
		}
		p.whole, p.Newest = true, g.newest
		for _, i := range g.items {
			was := f.item(p.Path, i.MR.IID)
			if f.marked[place{p.Path, i.MR.IID}] { // while the server was being asked, so what came is out of date
				if was != nil {
					was.MR = i.MR
					continue
				}
				mr, mine := i.MR, i.Mine
				i = f.aside[place{p.Path, mr.IID}]
				i.MR, i.Mine = mr, mine
			}
			if was != nil {
				*was = i
			} else {
				f.kept.Items = append(f.kept.Items, i)
			}
		}
		if g.silent == nil {
			f.kept.Events = append(slices.DeleteFunc(f.kept.Events, func(e model.Event) bool { return e.Project == p.Path }), g.events...)
		}
	}
	slices.SortStableFunc(f.kept.Events, func(a, b model.Event) int { return b.At.Compare(a.At) })
	f.prune()
	return f.save()
}

// read finds what has changed in a project, with the marks. Its items aren't nil unless there is an error.
func (f *Flow) read(ctx context.Context, p Project) ([]Item, time.Time, error) {
	since := p.Newest.Add(-5 * time.Minute) // the server writes the time down a little before it can be seen
	var found []Found
	if !p.whole || p.Newest.IsZero() {
		open, err := f.from.Open(ctx, p.Project)
		if err != nil {
			return nil, p.Newest, err
		}
		found = open
	}
	if p.Newest.IsZero() {
		merged, err := f.from.Merged(ctx, p.Project, p.From)
		if err != nil {
			return nil, p.Newest, err
		}
		found = append(found, merged...)
		since = p.From
	} else {
		updated, err := f.from.Updated(ctx, p.Project, since)
		if err != nil {
			return nil, p.Newest, err
		}
		found = append(found, updated...)
	}
	slices.SortStableFunc(found, func(a, b Found) int {
		return cmp.Or(a.MR.IID-b.MR.IID, b.MR.Updated.Compare(a.MR.Updated))
	})
	found = slices.CompactFunc(found, func(a, b Found) bool { return a.MR.IID == b.MR.IID })
	for _, g := range found { // the oldest open one may be older than any merged one
		if g.MR.Updated.Before(since) {
			since = g.MR.Updated
		}
	}
	items, newest := []Item{}, p.Newest
	for _, i := range f.View().Items { // a reaction that failed when the mark was made
		listed := slices.ContainsFunc(found, func(g Found) bool { return g.MR.IID == i.MR.IID })
		if i.MR.Project == p.Path && i.Mark != nil && !i.Reacted && !listed && f.from.React(ctx, p.Project, i.MR.IID) == nil {
			i.Reacted = true
			items = append(items, i)
		}
	}
	if len(found) == 0 {
		return items, newest, nil
	}
	reacted, err := f.from.Reacted(ctx, p.Project, since)
	if err != nil {
		return nil, newest, fmt.Errorf("finding your reviewed marks: %w", err)
	}
	for _, g := range found {
		if g.MR.Updated.After(newest) {
			newest = g.MR.Updated
		}
		i := Item{MR: g.MR, Mine: g.Mine}
		was, known := f.Item(p.Path, g.MR.IID)
		if known {
			i = was
			i.MR, i.Mine = g.MR, g.Mine
		}
		if i.MR.State == "closed" || i.MR.State == "merged" && i.MR.Merged.Before(p.From) {
			items = append(items, i)
			continue
		}
		has := slices.Contains(reacted, g.MR.IID)
		if (has || i.Mark != nil) && (!known || !was.MR.Updated.Equal(g.MR.Updated) || i.Mark == nil) {
			if i.Mark, err = f.from.Mark(ctx, p.Project, g.MR.IID); err != nil {
				return nil, p.Newest, fmt.Errorf("reading the comments on !%d: %w", g.MR.IID, err)
			}
		}
		if i.Reacted = has; i.Mark != nil && !has {
			i.Reacted = f.from.React(ctx, p.Project, g.MR.IID) == nil
		}
		if err := f.compare(ctx, p.Project, &i); err != nil {
			return nil, p.Newest, err
		}
		items = append(items, i)
	}
	return items, newest, nil
}

// ErrProject is the answer about a merge request whose project is unknown.
var ErrProject = errors.New("this merge request isn't from GitLab")

// Project is one that the user follows, by its path.
func (f *Flow) Project(path string) (model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.project(path); p != nil {
		return p.Project, nil
	}
	return model.Project{}, ErrProject
}
