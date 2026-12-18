package code

import (
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

type (
	// Historied answers [kit.History]. Web is where GitLab shows the project's commits, or "".
	Historied struct {
		At      model.Spot
		Commits []model.Commit
		Web     string
		Failed  string
	}
)

// Commits is a table of the commits that changed a file, the newest first. A double click or Enter opens what a
// commit changed in a window of its own; with several selected, what they changed together, from before the oldest to
// the newest.
type Commits struct {
	*kit.Pane
	Tell  func(kit.Told, *gunim.UI)
	shown Historied
	grid  *widget.DataGrid
	menu  *widget.ContextMenu
	acts  []func(u *gunim.UI) gunim.Intent
	count *widget.Label
}

// NewCommits makes an empty table.
func NewCommits() *Commits {
	c := &Commits{count: label("Press h in a file or the diff to see the commits that changed the file", true)}
	c.count.MaxLines = 2
	c.grid = widget.NewDataGrid(widget.GridColumn{Title: "Commit", Width: 80, Fit: true, Face: widget.MonoFont}, widget.GridColumn{Title: "Title"},
		widget.GridColumn{Title: "Author", Width: 120, Fit: true}, widget.GridColumn{Title: "Date", Width: 90, Fit: true})
	c.grid.Multi = true
	c.grid.Row = c.row
	c.grid.OnActivate = func(int, *gunim.UI) gunim.Intent { return c.compare() }
	c.grid.Copy = func(i int) string {
		if i >= 0 && i < len(c.shown.Commits) {
			return c.shown.Commits[i].SHA
		}
		return ""
	}
	c.menu = widget.NewContextMenu(c.grid, nil)
	c.menu.Prepare = c.prepare
	c.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(c.acts) {
			return c.acts[i](u)
		}
		return nil
	}
	top := widget.NewBox(c.count)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	c.Pane = kit.NewPane(c.menu, top, func(input.KeyPress, *gunim.UI) bool { return false })
	return c
}

// Set shows another file's commits.
func (c *Commits) Set(h Historied, u *gunim.UI) {
	c.shown = h
	name := Name(h.At)
	switch {
	case h.Failed != "":
		c.count.Text = "Couldn't list the commits of " + name + ": " + h.Failed
	case len(h.Commits) == 0:
		c.count.Text = "No commits changed " + name
	default:
		c.count.Text = count(len(h.Commits), "commit") + " changed " + name + ". Double-click one to see what it changed, or select several to see them together"
	}
	u = kit.In(c.grid, u)
	c.grid.SetRows(len(h.Commits), u)
	if len(h.Commits) > 0 {
		c.grid.SetSelected(0, u)
	}
	if u != nil {
		u.Invalidate()
	}
}

func (c *Commits) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(c.shown.Commits) {
		return widget.GridRow{}, false
	}
	m := c.shown.Commits[i]
	return widget.GridRow{Cells: [][]widget.GridSpan{{{Icon: icon.GitCommitHorizontal, Text: m.SHA[:min(8, len(m.SHA))]}}, {{Text: m.Title}},
		{{Text: m.Author, Faint: true}}, {{Text: m.At.Format(time.DateOnly), Faint: true}}}}, true
}

// picked are the commits selected, the newest first.
func (c *Commits) picked() []model.Commit {
	var out []model.Commit
	for _, run := range c.grid.SelectedRows() {
		for i := run[0]; i < run[1] && i < len(c.shown.Commits); i++ {
			if i >= 0 {
				out = append(out, c.shown.Commits[i])
			}
		}
	}
	if len(out) == 0 {
		if i := c.grid.Selected(); i >= 0 && i < len(c.shown.Commits) {
			out = append(out, c.shown.Commits[i])
		}
	}
	return out
}

// compare asks for what the commits selected changed, from the parent of the oldest to the newest.
func (c *Commits) compare() gunim.Intent {
	all := c.picked()
	if len(all) == 0 {
		return nil
	}
	newest, oldest := all[0], all[len(all)-1] // as they are listed
	title := short(newest.SHA) + "  " + newest.Title
	if len(all) > 1 {
		title = short(oldest.SHA) + "^ to " + short(newest.SHA) + "  (" + count(len(all), "commit") + " selected)"
	}
	return kit.Compare{From: oldest.SHA + "^", To: newest.SHA, Title: title}
}

func short(sha string) string { return sha[:min(8, len(sha))] }

// prepare sets the menu's items for the rows right-clicked.
func (c *Commits) prepare(at geom.Point, _ *gunim.UI) bool {
	i := c.grid.RowAt(at)
	if i < 0 || i >= len(c.shown.Commits) {
		return false
	}
	all := c.picked()
	m := c.shown.Commits[i]
	c.acts = []func(u *gunim.UI) gunim.Intent{func(*gunim.UI) gunim.Intent { return c.compare() }}
	items := []widget.MenuItem{{Label: "Show what this commit changed", Icon: icon.GitCompare, Hint: "Enter"}}
	if len(all) > 1 {
		items[0].Label = "Show what the " + count(len(all), "commit") + " changed together"
	}
	if c.shown.Web != "" {
		items = append(items, widget.MenuItem{Label: "Open in GitLab", Icon: icon.ExternalLink})
		c.acts = append(c.acts, func(*gunim.UI) gunim.Intent { return kit.Link{URL: c.shown.Web + m.SHA, Sure: true} })
	}
	items = append(items, widget.MenuItem{Label: "Copy commit hash", Icon: icon.Copy, Hint: "Ctrl+C"})
	c.acts = append(c.acts, func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(m.SHA)
		c.Tell(kit.Told{Title: "Commit hash copied", Body: m.SHA, Kind: widget.ToastSuccess}, u)
		return nil
	})
	c.menu.SetItems(items)
	return true
}
