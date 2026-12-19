package issues

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// Kind is what the lanes of a board stand for.
type Kind string

// The kinds. A board of labels comes from GitLab; the others are granska's own, made from the issues.
const (
	Labels     Kind = "labels"
	Assignees  Kind = "assignees"
	Milestones Kind = "milestones"
)

// The keys of the lanes that every board has: the open issues that no other lane takes, and the closed ones.
const (
	Open   = "open"
	Closed = "closed"
)

// Lane is a column of a board. Its key is Open, Closed, or "l:" and a label, "a:" and a person's number, or "m:" and a
// milestone's.
type Lane struct {
	Key    string
	Title  string
	Color  string // of a label, or ""
	Issues []model.Issue
}

// lane says which open issues a lane takes.
type lane struct {
	key, title, color string
	takes             func(model.Issue) bool
}

// lanesOf are a board's lanes for the open issues, in order, not counting Open.
func lanesOf(k Kind, b model.Board, labels []model.Label, people []model.Person, stones []model.Milestone, open []model.Issue) []lane {
	var out []lane
	switch k {
	case Labels:
		colour := map[string]string{}
		for _, l := range labels {
			colour[l.Name] = l.Color
		}
		for _, l := range b.Lists {
			switch {
			case l.Label != "":
				out = append(out, lane{"l:" + l.Label, l.Label, colour[l.Label], func(i model.Issue) bool { return slices.Contains(i.Labels, l.Label) }})
			case l.Assignee != nil:
				out = append(out, personLane(*l.Assignee))
			case l.Milestone != nil:
				out = append(out, stoneLane(*l.Milestone))
			}
		}
	case Assignees:
		// Those who have an issue, and those added by hand, by name.
		seen := map[int]model.Person{}
		for _, p := range people {
			seen[p.ID] = p
		}
		for _, i := range open {
			for _, p := range i.Assignees {
				seen[p.ID] = p
			}
		}
		all := slices.Collect(func(yield func(model.Person) bool) {
			for _, p := range seen {
				if !yield(p) {
					return
				}
			}
		})
		slices.SortFunc(all, func(a, b model.Person) int {
			return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), a.ID-b.ID)
		})
		for _, p := range all {
			out = append(out, personLane(p))
		}
	case Milestones:
		all := slices.Clone(stones)
		slices.SortStableFunc(all, func(a, b model.Milestone) int {
			switch {
			case a.Due == "" && b.Due != "":
				return 1
			case a.Due != "" && b.Due == "":
				return -1
			}
			return cmp.Or(strings.Compare(a.Due, b.Due), strings.Compare(a.Title, b.Title))
		})
		for _, m := range all {
			out = append(out, stoneLane(m))
		}
	}
	return out
}

func personLane(p model.Person) lane {
	return lane{"a:" + strconv.Itoa(p.ID), p.Name, "", func(i model.Issue) bool {
		return slices.ContainsFunc(i.Assignees, func(q model.Person) bool { return q.ID == p.ID })
	}}
}

func stoneLane(m model.Milestone) lane {
	return lane{"m:" + strconv.Itoa(m.ID), m.Title, "", func(i model.Issue) bool { return i.Milestone != nil && i.Milestone.ID == m.ID }}
}

// lay puts the open issues, in the board's order, and the closed ones in their lanes. An issue that two lanes take
// shows in both, as in GitLab, and one that no lane shown takes is in Open. Tasks aren't on boards, as in GitLab: they show
// in the issue they are child items of.
func lay(ls []lane, open, closed []model.Issue, hidden map[string]bool) []Lane {
	task := func(i model.Issue) bool { return i.Task }
	open, closed = slices.DeleteFunc(slices.Clone(open), task), slices.DeleteFunc(slices.Clone(closed), task)
	out := []Lane{{Key: Open, Title: "Open"}}
	for _, l := range ls {
		if !hidden[l.key] {
			out = append(out, Lane{Key: l.key, Title: l.title, Color: l.color})
		}
	}
	for _, i := range open {
		taken := false
		for _, l := range ls {
			if l.takes(i) && !hidden[l.key] { // one that only hidden lanes take is in Open, as GitLab's are in no list
				taken = true
				k := slices.IndexFunc(out, func(o Lane) bool { return o.Key == l.key })
				out[k].Issues = append(out[k].Issues, i)
			}
		}
		if !taken {
			out[0].Issues = append(out[0].Issues, i)
		}
	}
	return append(out, Lane{Key: Closed, Title: "Closed", Issues: closed})
}

// Change is what a move, or the form, does to an issue in GitLab.
type Change struct {
	IID          int
	Title        *string // or nil to leave it, as is the description
	Description  *string
	AddLabels    []string
	RemoveLabels []string
	Assignees    []int // all of them, or nil to leave them
	Milestone    *int  // 0 for none, or nil to leave it
	Close        bool
	Reopen       bool
	// Above and Below are the issues, by ID, that the moved one comes between in the board's order, or 0. With
	// both 0 the order is left.
	Above, Below int
}

// move works out the change that moving an issue from one lane to another, as the index-th of it, makes. lanes
// are as [lay] made them, and the issue is in from.
func move(lanes []Lane, iid int, from, to string, index int) (Change, bool) {
	src := slices.IndexFunc(lanes, func(l Lane) bool { return l.Key == from })
	dst := slices.IndexFunc(lanes, func(l Lane) bool { return l.Key == to })
	if src < 0 || dst < 0 {
		return Change{}, false
	}
	at := slices.IndexFunc(lanes[src].Issues, func(i model.Issue) bool { return i.IID == iid })
	if at < 0 {
		return Change{}, false
	}
	is := lanes[src].Issues[at]
	c := Change{IID: iid}
	// Where it lands among the others of the lane it goes to.
	others := slices.DeleteFunc(slices.Clone(lanes[dst].Issues), func(i model.Issue) bool { return i.IID == iid })
	index = max(0, min(index, len(others)))
	if to != Closed {
		if index > 0 {
			c.Above = others[index-1].ID
		}
		if index < len(others) {
			c.Below = others[index].ID
		}
	}
	if from == to {
		return c, c.Above != 0 || c.Below != 0
	}
	switch {
	case to == Closed:
		c.Close = true
	case from == Closed:
		c.Reopen = true
	}
	kind, what, _ := strings.Cut(to, ":")
	was, whatWas, _ := strings.Cut(from, ":")
	if was == "l" {
		c.RemoveLabels = []string{whatWas}
	}
	if to == Open || to == Closed { // as GitLab does, it leaves every list of the board
		for _, l := range lanes {
			if name, ok := strings.CutPrefix(l.Key, "l:"); ok && slices.Contains(is.Labels, name) && !slices.Contains(c.RemoveLabels, name) {
				c.RemoveLabels = append(c.RemoveLabels, name)
			}
		}
	}
	if kind == "l" && !slices.Contains(is.Labels, what) {
		c.AddLabels = []string{what}
	}
	if was == "a" || kind == "a" {
		var ids []int
		for _, p := range is.Assignees {
			if strconv.Itoa(p.ID) != whatWas {
				ids = append(ids, p.ID)
			}
		}
		if id, err := strconv.Atoi(what); kind == "a" && err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		c.Assignees = append([]int{}, ids...)
	}
	if kind == "m" || was == "m" && to != Closed {
		none := 0
		c.Milestone = &none
		if id, err := strconv.Atoi(what); kind == "m" && err == nil {
			c.Milestone = &id
		}
	}
	if to == Closed { // a closed issue keeps its person and milestone, as GitLab does
		c.Assignees, c.Milestone = nil, nil
	}
	return c, true
}

// apply makes a change to the issues as GitLab will: open ones in the board's order, and the closed ones.
func apply(c Change, open, closed []model.Issue, people []model.Person, stones []model.Milestone) ([]model.Issue, []model.Issue) {
	open, closed = slices.Clone(open), slices.Clone(closed)
	var is model.Issue
	was := -1
	if i := slices.IndexFunc(open, func(i model.Issue) bool { return i.IID == c.IID }); i >= 0 {
		is, was = open[i], i // apart from the Delete, which moves what open[i] reads
		open = slices.Delete(open, i, i+1)
	} else if i := slices.IndexFunc(closed, func(i model.Issue) bool { return i.IID == c.IID }); i >= 0 {
		is = closed[i]
		closed = slices.Delete(closed, i, i+1)
	} else {
		return open, closed
	}
	is.Labels = slices.DeleteFunc(slices.Clone(is.Labels), func(l string) bool { return slices.Contains(c.RemoveLabels, l) })
	for _, l := range c.AddLabels {
		if !slices.Contains(is.Labels, l) {
			is.Labels = append(is.Labels, l)
		}
	}
	if c.Assignees != nil {
		var who []model.Person
		for _, id := range c.Assignees {
			p := model.Person{ID: id}
			if k := slices.IndexFunc(is.Assignees, func(q model.Person) bool { return q.ID == id }); k >= 0 {
				p = is.Assignees[k]
			} else if k := slices.IndexFunc(people, func(q model.Person) bool { return q.ID == id }); k >= 0 {
				p = people[k]
			}
			who = append(who, p)
		}
		is.Assignees = who
	}
	if c.Milestone != nil {
		is.Milestone = nil
		if k := slices.IndexFunc(stones, func(m model.Milestone) bool { return m.ID == *c.Milestone }); k >= 0 {
			m := stones[k]
			is.Milestone = &m
		}
	}
	switch {
	case c.Close || is.State == "closed" && !c.Reopen:
		is.State = "closed"
		return open, append([]model.Issue{is}, closed...)
	case c.Reopen:
		is.State = "opened"
	}
	at := len(open)
	if c.Above == 0 && c.Below == 0 && was >= 0 {
		at = was // GitLab leaves its place
	}
	if k := slices.IndexFunc(open, func(i model.Issue) bool { return i.ID == c.Below }); c.Below != 0 && k >= 0 {
		at = k
	} else if k := slices.IndexFunc(open, func(i model.Issue) bool { return i.ID == c.Above }); c.Above != 0 && k >= 0 {
		at = k + 1
	}
	return slices.Insert(open, at, is), closed
}
