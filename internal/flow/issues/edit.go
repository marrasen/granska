package issues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// Fields are what the form of an issue holds.
type Fields struct {
	Title, Description string
	Labels             []string
	Assignees          []int
	Milestone          int // or 0
}

// FieldsOf are those of an issue as it is.
func FieldsOf(is model.Issue) Fields {
	f := Fields{Title: is.Title, Description: lines(is.Description), Labels: slices.Clone(is.Labels)}
	for _, p := range is.Assignees {
		f.Assignees = append(f.Assignees, p.ID)
	}
	if is.Milestone != nil {
		f.Milestone = is.Milestone.ID
	}
	return f
}

// lines has the line ends as a text area has them.
func lines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// In are the fields a new issue starts with, to be in a lane.
func In(lane string) (f Fields) {
	c, _ := move([]Lane{{Key: Open, Issues: []model.Issue{{}}}, {Key: lane}}, 0, Open, lane, 0)
	f.Labels, f.Assignees = c.AddLabels, c.Assignees
	if c.Milestone != nil {
		f.Milestone = *c.Milestone
	}
	return f
}

// Editor is GitLab, for changing the issues of a project.
type Editor interface {
	One(ctx context.Context, iid int) (model.Issue, error)
	Change(ctx context.Context, c Change) (model.Issue, error)
	// Add makes an issue, and Newest is the one made last, or none.
	Add(ctx context.Context, f Fields) (model.Issue, error)
	Newest(ctx context.Context) (model.Issue, error)
}

// ChangedError says that the description isn't what the user began with any more.
type ChangedError struct{ Description string }

func (*ChangedError) Error() string {
	return "Someone changed the description in GitLab after you opened it. Your text is still here. Save again to replace theirs, or open the issue in GitLab to see it first"
}

// Save changes an issue from what it was to what the user made of it. Only what they changed is sent, so that what others
// changed meanwhile stays.
func Save(ctx context.Context, e Editor, iid int, was, now Fields) error {
	c := Change{IID: iid}
	if now.Title = strings.TrimSpace(now.Title); now.Title != was.Title {
		c.Title = &now.Title
	}
	if now.Description != was.Description {
		c.Description = &now.Description
		is, err := e.One(ctx, iid)
		if err != nil {
			return err
		}
		if d := lines(is.Description); d != was.Description && d != now.Description {
			return &ChangedError{d}
		}
	}
	for _, l := range now.Labels {
		if !slices.Contains(was.Labels, l) {
			c.AddLabels = append(c.AddLabels, l)
		}
	}
	for _, l := range was.Labels {
		if !slices.Contains(now.Labels, l) {
			c.RemoveLabels = append(c.RemoveLabels, l)
		}
	}
	if !slices.Equal(now.Assignees, was.Assignees) {
		c.Assignees = append([]int{}, now.Assignees...)
	}
	if now.Milestone != was.Milestone {
		c.Milestone = &now.Milestone
	}
	if c.Title == nil && c.Description == nil && c.AddLabels == nil && c.RemoveLabels == nil && c.Assignees == nil && c.Milestone == nil {
		return nil
	}
	is, err := e.Change(ctx, c)
	if err != nil {
		return err
	}
	return refused(c, is)
}

// Create makes an issue. If the answer gets lost, it looks whether the issue is there, so that it isn't made twice. With
// both an issue and an error, the issue is there, but not all that was asked for.
func Create(ctx context.Context, e Editor, f Fields) (model.Issue, error) {
	f.Title = strings.TrimSpace(f.Title)
	before, err := e.Newest(ctx)
	if err != nil {
		return model.Issue{}, err
	}
	is, err := e.Add(ctx, f)
	if err != nil {
		last, e2 := e.Newest(ctx)
		if e2 != nil || last.ID <= before.ID || last.Title != f.Title {
			return model.Issue{}, err
		}
		is = last
	}
	c := Change{IID: is.IID, AddLabels: f.Labels}
	if len(f.Assignees) > 0 {
		c.Assignees = f.Assignees
	}
	if f.Milestone != 0 {
		c.Milestone = &f.Milestone
	}
	return is, refused(c, is)
}

// refused says what of a change isn't in the issue that GitLab answered with. GitLab leaves out, without a word, what the
// user's role doesn't allow.
func refused(c Change, is model.Issue) error {
	if is.IID == 0 { // nothing but the order was asked for
		return nil
	}
	var left []string
	for _, l := range c.AddLabels {
		if !slices.ContainsFunc(is.Labels, func(o string) bool { return strings.EqualFold(o, l) }) {
			left = append(left, "the label "+l+" wasn't added")
		}
	}
	for _, l := range c.RemoveLabels {
		if slices.Contains(is.Labels, l) {
			left = append(left, "the label "+l+" wasn't removed")
		}
	}
	now := FieldsOf(is)
	if c.Assignees != nil && !slices.Equal(slices.Sorted(slices.Values(c.Assignees)), slices.Sorted(slices.Values(now.Assignees))) {
		left = append(left, "the assignee wasn't changed")
	}
	if c.Milestone != nil && *c.Milestone != now.Milestone {
		left = append(left, "the milestone wasn't changed")
	}
	if c.Close && is.State != "closed" || c.Reopen && is.State == "closed" {
		left = append(left, "the issue wasn't closed or reopened")
	}
	if len(left) == 0 {
		return nil
	}
	what := strings.Join(left, ", ")
	return fmt.Errorf("%s%s on #%d, though GitLab said yes. Is your role in the project at least Planner or Reporter?", strings.ToUpper(what[:1]), what[1:], c.IID)
}

// undone says what of a move that GitLab has answered isn't so in what it says afterwards.
func undone(c Change, open, closed []model.Issue) error {
	for _, is := range slices.Concat(open, closed) {
		if is.IID != c.IID {
			continue
		}
		if err := refused(c, is); err != nil {
			return fmt.Errorf("#%d was changed back in GitLab, by another user or an automation", c.IID)
		}
	}
	return misplaced(c, open)
}

// misplaced says that a moved issue isn't between those it was to come between.
func misplaced(c Change, open []model.Issue) error {
	at := slices.IndexFunc(open, func(i model.Issue) bool { return i.IID == c.IID })
	above, below := place(open, c.Above), place(open, c.Below)
	if at >= 0 && (above > at || below >= 0 && below < at) {
		return fmt.Errorf("GitLab said yes but left #%d where it was. Try another place in the list", c.IID)
	}
	return nil
}

// place is where in the board's order the issue with an ID is, or -1.
func place(open []model.Issue, id int) int {
	return slices.IndexFunc(open, func(i model.Issue) bool { return i.ID == id })
}

// settle sees to it that GitLab keeps the order a move asked for. GitLab 19.7 works out a number between those of the two
// neighbours, and says yes but saves nothing if an old column, which it no longer reads, happens to have that number. It
// is then asked for the same place in the lane between other neighbours, which makes another number.
func settle(ctx context.Context, from World, c Change) error {
	if c.Above == 0 && c.Below == 0 {
		return nil
	}
	for tried := 1; ; tried++ {
		open, err := from.Open(ctx)
		if err != nil {
			return nil // the move itself went well, and the next sync looks at it again
		}
		lost := misplaced(c, open)
		if lost == nil {
			return nil
		}
		others := slices.DeleteFunc(slices.Clone(open), func(i model.Issue) bool { return i.IID == c.IID })
		above, below := place(others, c.Above), place(others, c.Below)
		lo, hi := below-tried, below // one further up each time, as far as the one it goes below
		if below < 0 {
			lo, hi = above, above+tried
		}
		if tried > 3 || lo < 0 || hi >= len(others) || below >= 0 && lo <= above {
			return lost
		}
		if _, err := from.Change(ctx, Change{IID: c.IID, Above: others[lo].ID, Below: others[hi].ID}); err != nil {
			return err
		}
	}
}

// Undone is what became of a move that GitLab took and didn't keep, once.
func (f *Flow) Undone() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := errors.Join(f.undone...)
	f.undone = nil
	return err
}
