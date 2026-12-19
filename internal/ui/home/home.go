// Package home is what the main window shows of the merge requests in the projects that the user follows: the
// projects, grouped as in GitLab, and tables of merge requests and of what happened. Package shell sets them in tabs.
package home

import (
	"fmt"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim/widget"
)

// State is what the panes show.
type State struct {
	home.View
	Now     time.Time
	Opening kit.Progress // of signing in, or nothing
}

// What the panes ask of the application.
type (
	// Open asks for a merge request, by its address.
	Open struct{ Address string }
	// Sync asks for the server to be asked again.
	Sync struct{}
	// Choose asks for the projects there are to follow. It is answered with [Choices].
	Choose struct{}
	// Add follows a project, and Drop no longer does.
	Add  struct{ Project model.Project }
	Drop struct{ Path string }
	// Clear leaves out what was merged up to and with a time, in a project or, with "", in all.
	Clear struct {
		Project string
		Until   time.Time
	}
	// Look asks what happened from one time to another, for the activity tab of a project. It is answered with [Happened].
	Look struct {
		Tab string
		home.Scope
		From, To time.Time
	}
	// Arrange keeps the layout of what happened for the next time.
	Arrange struct{ Layout home.Layout }
	// Settings asks for the start screen, for another server, token or folder.
	Settings struct{}
)

// Happened answers [Look].
type Happened struct {
	Look
	home.Past
}

// Choices answers [Choose].
type Choices struct {
	List   []model.Project
	Failed string
}

// Filter is what the tables let through: words to find, whose merge requests, and in which state.
type Filter struct {
	Words string
	Whose int // 0 everyone's, 1 the user's own, 2 others'
	State int // 0 open and merged, 1 open, 2 merged
}

// fits reports whether the words let a merge request through.
func (f Filter) fits(mr model.MR) bool {
	words := strings.ToLower(f.Words)
	if strings.Contains(words, "://") {
		return true
	}
	all := strings.ToLower(fmt.Sprintf("!%d %s %s %s %s %s", mr.IID, mr.Title, mr.Author, mr.Source, mr.Project, strings.Join(mr.Labels, " ")))
	for _, w := range strings.Fields(words) {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

// takes reports whether the filter lets an item through.
func (f Filter) takes(i home.Item) bool {
	merged := i.MR.State == "merged"
	whose := f.Whose == 0 || (f.Whose == 1) == i.Mine
	state := f.State == 0 || (f.State == 2) == merged
	return whose && state && f.fits(i.MR)
}

// Address is a merge request's on the server.
func Address(server, project string, iid int) string {
	return fmt.Sprintf("%s/%s/-/merge_requests/%d", server, project, iid)
}

var ago, count = kit.Ago, kit.Count

func label(words string, quiet bool) *widget.Label {
	l := widget.NewLabel(words)
	if l.MaxLines = 1; quiet {
		l.Color = widget.Placeholder
	}
	return l
}
