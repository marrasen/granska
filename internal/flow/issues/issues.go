// Package issues keeps a project's issues: as a list, or as a board whose lanes are labels, as GitLab's boards have,
// or assignees, or milestones. The order of the issues and what a lane means are GitLab's own, so every copy of
// granska, and GitLab's own boards, show the same.
package issues

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// World is GitLab, for one project.
type World interface {
	// Open are the open issues in the boards' order, and Closed the latest closed, the last closed first.
	Open(ctx context.Context) ([]model.Issue, error)
	Closed(ctx context.Context) ([]model.Issue, error)
	Boards(ctx context.Context) ([]model.Board, error)
	Labels(ctx context.Context) ([]model.Label, error)
	Milestones(ctx context.Context) ([]model.Milestone, error)
	// People are those who may be assigned.
	People(ctx context.Context) ([]model.Person, error)
	// Change changes an issue as a move on a board does. It returns the issue as GitLab then has it, or none if only its
	// place changed.
	Change(ctx context.Context, c Change) (model.Issue, error)
	// AddList puts a list of a label at the end of a board, and DropList takes one away.
	AddList(ctx context.Context, board, label int) error
	DropList(ctx context.Context, board, list int) error
}

// Keeper keeps how the issues are shown, between two runs.
type Keeper interface {
	Board(v any) error
	SetBoard(v any) error
}

// Shown is how the issues are shown. It is kept on this computer only: all that the issues are, and their order, is
// in GitLab.
type Shown struct {
	AsBoard bool            `json:"board,omitempty"`
	Kind    Kind            `json:"kind,omitempty"`
	Board   int             `json:"of,omitempty"` // the GitLab board of a board of labels, or 0 for its first
	People  []model.Person  `json:"people,omitempty"`
	Hidden  map[string]bool `json:"hidden,omitempty"` // lanes, by key
}

// View is what the screen shows.
type View struct {
	Project string
	Shown
	Boards  []model.Board // GitLab's
	Lanes   []Lane        // with AsBoard
	Open    []model.Issue // in the boards' order
	Closed  []model.Issue // the last closed first
	Labels  []model.Label
	People  []model.Person // who may be assigned
	Stones  []model.Milestone
	Synced  time.Time // zero until it has been asked
	Syncing bool
	Failed  string
}

// Flow is the work behind the screen. Its methods may be called at the same time.
type Flow struct {
	project string
	from    World
	keep    Keeper
	now     func() time.Time

	mu      sync.Mutex
	shown   Shown
	open    []model.Issue
	closed  []model.Issue
	boards  []model.Board
	labels  []model.Label
	people  []model.Person
	stones  []model.Milestone
	synced  time.Time
	running bool
	again   bool // asked for meanwhile, so once more
	failed  string
	syncs   int      // counts the times GitLab was asked
	moves   int      // counts the moves
	undone  []error  // moves that GitLab took and didn't keep
	moving  []moving // laid over what GitLab says, until it is asked after they were answered
}

// moving is a change sent to GitLab.
type moving struct {
	Change
	id    int
	after int // the syncs started before it was answered, or -1 while it isn't
}

// New reads how a project's issues were last shown.
func New(project string, from World, keep Keeper, now func() time.Time) (*Flow, error) {
	f := &Flow{project: project, from: from, keep: keep, now: now, shown: Shown{Kind: Labels}}
	if err := keep.Board(&f.shown); err != nil {
		return nil, fmt.Errorf("reading the view settings: %w", err)
	}
	if f.shown.Kind == "" {
		f.shown.Kind = Labels
	}
	return f, nil
}

// View is the state now.
func (f *Flow) View() View {
	f.mu.Lock()
	defer f.mu.Unlock()
	shown := f.shown // its map and slice are changed in place
	shown.Hidden, shown.People = maps.Clone(shown.Hidden), slices.Clone(shown.People)
	v := View{Project: f.project, Shown: shown, Boards: slices.Clone(f.boards), Open: slices.Clone(f.open), Closed: slices.Clone(f.closed), Labels: slices.Clone(f.labels),
		People: slices.Clone(f.people), Stones: slices.Clone(f.stones), Synced: f.synced, Syncing: f.running, Failed: f.failed}
	v.Lanes = f.lanes() // also for the list, so that the board is ready when it is turned to
	return v
}

// board is the GitLab board shown, or one with no lists.
func (f *Flow) board() model.Board {
	for _, b := range f.boards {
		if b.ID == f.shown.Board {
			return b
		}
	}
	if len(f.boards) > 0 {
		return f.boards[0]
	}
	return model.Board{}
}

func (f *Flow) lanes() []Lane {
	return lay(lanesOf(f.shown.Kind, f.board(), f.labels, f.shown.People, f.stones, f.open), f.open, f.closed, f.shown.Hidden)
}

// Sync asks GitLab for all of it. One at a time asks: called meanwhile, it returns, and the one asking asks once more
// when it is done, for what was changed meanwhile.
func (f *Flow) Sync(ctx context.Context) error {
	f.mu.Lock()
	if f.running {
		f.again = true
		f.mu.Unlock()
		return nil
	}
	f.running = true
	f.mu.Unlock()
	for {
		err := f.sync(ctx)
		f.mu.Lock()
		again := f.again && ctx.Err() == nil
		f.again, f.running = false, again
		f.mu.Unlock()
		if !again {
			return err
		}
	}
}

func (f *Flow) sync(ctx context.Context) error {
	f.mu.Lock()
	f.syncs++
	n := f.syncs
	f.mu.Unlock()
	var (
		open, closed []model.Issue
		boards       []model.Board
		labels       []model.Label
		people       []model.Person
		stones       []model.Milestone
	)
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i, ask := range []func() error{
		func() (err error) { open, err = f.from.Open(ctx); return err },
		func() (err error) { closed, err = f.from.Closed(ctx); return err },
		func() (err error) { boards, err = f.from.Boards(ctx); return err },
		func() (err error) { labels, err = f.from.Labels(ctx); return err },
		func() (err error) { people, err = f.from.People(ctx); return err },
		func() (err error) { stones, err = f.from.Milestones(ctx); return err },
	} {
		wg.Go(func() { errs[i] = ask() })
	}
	wg.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if errs[0] != nil { // without the open issues there is nothing to show
		f.failed = errs[0].Error()
		return errs[0]
	}
	// What can't be read is left as it was: a token may lack the right to read boards, and still read issues.
	keep := func(err error, set func()) {
		if err == nil {
			set()
		}
	}
	f.open, f.synced, f.failed = open, f.now(), ""
	keep(errs[1], func() { f.closed = closed })
	keep(errs[2], func() { f.boards = boards })
	keep(errs[3], func() { f.labels = labels })
	keep(errs[4], func() { f.people = people })
	keep(errs[5], func() { f.stones = stones })
	// A change answered before GitLab was asked is in what it said; the others are laid over it.
	f.moving = slices.DeleteFunc(f.moving, func(m moving) bool {
		done := m.after >= 0 && m.after < n
		if done && m.id == f.moves && errs[1] == nil { // a later move may well have changed what an earlier one did
			if err := undone(m.Change, f.open, f.closed); err != nil {
				f.undone = append(f.undone, err)
			}
		}
		return done
	})
	for _, m := range f.moving {
		f.open, f.closed = apply(m.Change, f.open, f.closed, f.people, f.stones)
	}
	return errors.Join(errs[1:]...)
}

// ErrKeep is in the answer of what was done and can't be written down on this computer.
var ErrKeep = errors.New("couldn't save the view settings")

// Show changes how the issues are shown.
func (f *Flow) Show(change func(*Shown)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.shown)
	if err := f.keep.SetBoard(f.shown); err != nil {
		return fmt.Errorf("%w: %w", ErrKeep, err)
	}
	return nil
}

// Move moves an issue on the board, from one lane to another or within one, to be the index-th of the lane it goes to.
// It shows at once. It returns the sending of it to GitLab, to be done in turn with the other moves, or nil when the
// move changes nothing. If GitLab says no, the board is asked for again, and the error returned.
func (f *Flow) Move(iid int, from, to string, index int) func(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := move(f.lanes(), iid, from, to, index)
	if !ok {
		return nil
	}
	f.moves++
	id := f.moves
	f.open, f.closed = apply(c, f.open, f.closed, f.people, f.stones)
	f.moving = append(f.moving, moving{c, id, -1})
	return func(ctx context.Context) error {
		is, err := f.from.Change(ctx, c)
		if err == nil {
			err = refused(c, is)
		}
		if err == nil {
			err = settle(ctx, f.from, c)
		}
		f.mu.Lock()
		if i := slices.IndexFunc(f.moving, func(m moving) bool { return m.id == id }); i >= 0 {
			if f.moving[i].after = f.syncs; err != nil {
				f.moving = slices.Delete(f.moving, i, i+1)
			}
		}
		f.mu.Unlock()
		if err != nil {
			return errors.Join(err, f.Sync(ctx))
		}
		return nil
	}
}

// AddLane adds a lane: of a label, to the GitLab board shown, or of a person, to the board of assignees.
func (f *Flow) AddLane(ctx context.Context, key string) error {
	kind, what, _ := strings.Cut(key, ":")
	f.mu.Lock()
	b, hidden := f.board(), f.shown.Hidden[key]
	var p *model.Person
	if id, err := strconv.Atoi(what); err == nil {
		if i := slices.IndexFunc(f.people, func(q model.Person) bool { return q.ID == id }); i >= 0 {
			p = &f.people[i]
		}
	}
	var label int
	if i := slices.IndexFunc(f.labels, func(l model.Label) bool { return l.Name == what }); i >= 0 {
		label = f.labels[i].ID
	}
	f.mu.Unlock()
	switch {
	case hidden:
		return f.Show(func(s *Shown) { delete(s.Hidden, key) })
	case kind == "a" && p != nil:
		person := *p
		return f.Show(func(s *Shown) {
			if !slices.ContainsFunc(s.People, func(q model.Person) bool { return q.ID == person.ID }) {
				s.People = append(s.People, person)
			}
		})
	case kind == "l" && label != 0:
		if b.ID == 0 {
			return errors.New("the project has no issue board in GitLab yet. Open Issues > Boards in GitLab once to create one")
		}
		if err := f.from.AddList(ctx, b.ID, label); err != nil {
			return err
		}
		return f.Sync(ctx)
	}
	return nil
}

// HideLane takes a lane away: a label's from the GitLab board, so it goes for everybody, and any other from this
// computer's board only.
func (f *Flow) HideLane(ctx context.Context, key string) error {
	kind, what, _ := strings.Cut(key, ":")
	f.mu.Lock()
	b, kindShown := f.board(), f.shown.Kind
	f.mu.Unlock()
	if kind == "l" && kindShown == Labels {
		i := slices.IndexFunc(b.Lists, func(l model.List) bool { return l.Label == what })
		if i < 0 {
			return nil
		}
		if err := f.from.DropList(ctx, b.ID, b.Lists[i].ID); err != nil {
			return err
		}
		f.mu.Lock() // gone at once, and not asked to go twice
		for j := range f.boards {
			if f.boards[j].ID == b.ID {
				f.boards[j].Lists = slices.DeleteFunc(slices.Clone(f.boards[j].Lists), func(l model.List) bool { return l.ID == b.Lists[i].ID })
			}
		}
		f.mu.Unlock()
		return f.Sync(ctx)
	}
	return f.Show(func(s *Shown) {
		if s.Hidden == nil {
			s.Hidden = map[string]bool{}
		}
		s.Hidden[key] = true
		s.People = slices.DeleteFunc(s.People, func(p model.Person) bool { return "a:"+strconv.Itoa(p.ID) == key })
	})
}
