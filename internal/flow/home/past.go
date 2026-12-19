package home

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// Layout is how what happened is shown.
type Layout int

// The layouts: a table of the newest, and calendars of what was.
const (
	AsList Layout = iota
	AsDay
	AsWeek
	AsMonth
)

// Arrange keeps the layout for the next time.
func (f *Flow) Arrange(l Layout) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept.Layout = l
	return f.save()
}

// Scope is where something happened, and whether only what the user did counts.
type Scope struct {
	Where string // a project, a group, or "" for all projects followed and, with Mine, all others
	Mine  bool
}

// Within reports whether a project is another, or in a group. All are in "".
func Within(project, where string) bool {
	return where == "" || project == where || strings.HasPrefix(project, where+"/")
}

// Past is what happened in a stretch of time.
type Past struct {
	Events []model.Event // the newest first
	Failed []string      // why some of it is missing
}

// month is a calendar month in a project, or with "" what the user did in any.
type month struct {
	project string
	start   time.Time
}

// stretch is what is known of a month.
type stretch struct {
	events []model.Event
	cut    bool      // there was more than mostPast
	read   time.Time // when the server was asked last
}

// mostPast is how much is read of a month in a project.
const mostPast = 2000

// Past is what happened from one time to another. It reads whole months and remembers them, so that going back and forth
// asks the server once. The months that had not ended are read again once [Flow.Sync] has been.
func (f *Flow) Past(ctx context.Context, s Scope, from, to time.Time) Past {
	f.mu.Lock()
	var all []model.Project
	for _, p := range f.kept.Projects {
		if Within(p.Path, s.Where) {
			all = append(all, p.Project)
		}
	}
	f.mu.Unlock()
	if s.Mine && (len(all) != 1 || all[0].Path != s.Where) {
		// GitLab's own list of these may say nothing of merge requests, and the projects' nothing of those not followed.
		all = append(all, model.Project{})
	}
	var months []time.Time
	for m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, from.Location()); m.Before(to) && m.Before(f.now()); m = m.AddDate(0, 1, 0) {
		months = append(months, m)
	}
	got := make([]stretch, len(all)*len(months))
	errs := make([]error, len(all))
	var wait sync.WaitGroup
	few := make(chan struct{}, 4) // as in Sync
	for n, p := range all {
		wait.Go(func() {
			few <- struct{}{}
			defer func() { <-few }()
			for i, m := range months {
				if got[n*len(months)+i], errs[n] = f.month(ctx, p, m); errs[n] != nil {
					return
				}
			}
		})
	}
	wait.Wait()

	var out Past
	for n, err := range errs {
		name := all[n].Path
		if name == "" {
			name = "other projects"
		}
		if err != nil {
			out.Failed = append(out.Failed, "Couldn't load the activity in "+name+". "+err.Error())
		} else if slices.ContainsFunc(got[n*len(months):(n+1)*len(months)], func(s stretch) bool { return s.cut }) {
			out.Failed = append(out.Failed, "There was too much activity in "+name+" to load all of it, so the first days of the month may be incomplete")
		}
	}
	seen := map[int]bool{}
	for _, m := range got {
		for _, e := range m.events {
			if e.At.Before(from) || !e.At.Before(to) || s.Mine && !e.Mine || !Within(e.Project, s.Where) || e.ID != 0 && seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			out.Events = append(out.Events, e)
		}
	}
	slices.SortStableFunc(out.Events, func(a, b model.Event) int { return b.At.Compare(a.At) })
	return out
}

// month is what is known of a month, read if it has to be.
func (f *Flow) month(ctx context.Context, p model.Project, start time.Time) (stretch, error) {
	key, end := month{p.Path, start}, start.AddDate(0, 1, 0)
	f.mu.Lock()
	var was stretch
	if s := f.past[key]; s != nil {
		was = *s
	}
	synced := f.synced
	f.mu.Unlock()
	if was.read.After(end.Add(time.Hour)) || !was.read.IsZero() && was.read.After(synced) {
		return was, nil
	}
	from := start
	if !was.read.IsZero() { // only what came since, and some before that, as GitLab may be late to tell
		if from = was.read.Add(-time.Hour); from.Before(start) {
			from = start
		}
	}
	now := stretch{read: f.now(), cut: was.cut}
	news, more, err := f.from.Happened(ctx, p, from, end, mostPast)
	if err != nil {
		return was, err
	}
	now.cut = now.cut || more
	for _, e := range was.events {
		if e.At.Before(from) {
			now.events = append(now.events, e)
		}
	}
	now.events = append(now.events, news...)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.past[key] = &now
	return now, nil
}

// Work is what one person did in a project without a longer break, the first thing first.
type Work []model.Event

// Works puts together what the same person did in the same project on the same day, with no break longer than gap between
// two things. Days are those of the place at.
func Works(events []model.Event, gap time.Duration, at *time.Location) []Work {
	type who struct {
		name, project string
	}
	var out []Work
	last := map[who]int{}
	events = slices.Clone(events)
	slices.SortStableFunc(events, func(a, b model.Event) int { return a.At.Compare(b.At) })
	for _, e := range events {
		e.At = e.At.In(at)
		k := who{e.Who, e.Project}
		if i, ok := last[k]; ok {
			was := out[i][len(out[i])-1].At
			if e.At.Sub(was) <= gap && was.YearDay() == e.At.YearDay() && was.Year() == e.At.Year() {
				out[i] = append(out[i], e)
				continue
			}
		}
		last[k] = len(out)
		out = append(out, Work{e})
	}
	return out
}
