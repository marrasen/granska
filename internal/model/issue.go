package model

import "time"

// Issue is one of a project's issues.
type Issue struct {
	ID          int // among all of the server's, as GitLab moves one after another by it
	IID         int
	Title       string
	State       string // opened or closed
	Labels      []string
	Assignees   []Person
	Milestone   *Milestone // or nil
	Author      string
	URL         string
	Description string
	Updated     time.Time
	Closed      time.Time // or zero
	Task        bool      // a smaller piece of work, mostly a child item of an issue
}

// Relative is an issue's parent or child item.
type Relative struct {
	Issue
	Elsewhere string // its full name, such as group/app#12, if it isn't in the same project
}

// Family is where an issue stands in the hierarchy.
type Family struct {
	Parent *Relative // or nil
	Kids   []Relative
	Failed string // why it isn't known
}

// Person is a user of the server.
type Person struct {
	ID       int
	Name     string
	Username string
}

// Label is one that issues may carry.
type Label struct {
	ID    int
	Name  string
	Color string // such as #6699cc
}

// Milestone is one that issues may be in.
type Milestone struct {
	ID    int
	Title string
	Due   string // a date such as 2026-12-31, or ""
}

// Board is one of the project's issue boards in GitLab: its lists, in order.
type Board struct {
	ID    int
	Name  string
	Lists []List
}

// List is a list of a board: of the issues with a label, an assignee or in a milestone. Only one of them is set.
type List struct {
	ID        int
	Label     string
	Assignee  *Person
	Milestone *Milestone
}
