package home

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// What a project's tab shows.
const (
	TabRequests = "mrs"
	TabActivity = "activity"
	TabIssues   = "issues"
)

// Projects lists the projects that the user follows, in folders for their groups as in GitLab, with what is left to
// review in each. A double click on a project opens its tabs; a right click offers them one by one.
type Projects struct {
	*kit.Pane
	// Open opens a project's tab, TabRequests, TabActivity or TabIssues, or with project "" that of all. The activity may
	// be a group's.
	Open func(project, what string, u *gunim.UI)

	tree   *widget.Tree
	menu   *widget.ContextMenu
	shut   map[string]bool // groups
	state  State
	counts map[string]int  // to review, by project and by group
	failed map[string]bool // projects that couldn't be read
	rows   []widget.Key
	acts   []func(u *gunim.UI) gunim.Intent // the menu's
}

// The tree's keys: the rows for all projects, a group, a project.
const (
	allKey    = "all"
	eventsKey = "events"
	groupOf   = "g:"
	project1  = "p:"
)

// NewProjects makes an empty list.
func NewProjects() *Projects {
	p := &Projects{tree: widget.NewTree(), shut: map[string]bool{}, counts: map[string]int{}, failed: map[string]bool{}}
	p.tree.Item, p.tree.OnActivate, p.tree.DoubleClick = p.item, p.activate, true
	p.menu = widget.NewContextMenu(p.tree, nil)
	p.tree.OnMenu = func(k widget.Key, at geom.Point, u *gunim.UI) gunim.Intent {
		if p.offer(k) {
			p.menu.Open(at, u)
		}
		return nil
	}
	p.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(p.acts) {
			return p.acts[i](u)
		}
		return nil
	}
	p.Pane = kit.NewPane(p.menu, nil, func(input.KeyPress, *gunim.UI) bool { return false })
	return p
}

// Set shows another state.
func (p *Projects) Set(st State, u *gunim.UI) {
	p.state = st
	clear(p.counts)
	clear(p.failed)
	for _, i := range st.Items {
		if i.State() != home.Reviewed {
			p.counts[allKey]++
			for at := i.MR.Project; at != "." && at != "/" && at != ""; at = path.Dir(at) {
				p.counts[at]++
			}
		}
	}
	for _, pr := range st.Projects {
		p.failed[pr.Path] = pr.Failed != ""
	}
	p.fill(u)
}

// fill gives the tree its rows: all projects first, then each group, its subgroups and its projects, by name.
func (p *Projects) fill(u *gunim.UI) {
	paths := make([]string, len(p.state.Projects))
	for i, pr := range p.state.Projects {
		paths[i] = pr.Path
	}
	slices.SortFunc(paths, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	rows := []widget.Key{allKey, eventsKey}
	seen := map[string]bool{}
	for _, full := range paths {
		parts := strings.Split(full, "/")
		hidden := false
		for d := 1; d < len(parts); d++ {
			g := strings.Join(parts[:d], "/")
			if !seen[g] && !hidden {
				rows = append(rows, widget.Key(groupOf+g))
			}
			seen[g] = true
			hidden = hidden || p.shut[g]
		}
		if !hidden {
			rows = append(rows, widget.Key(project1+full))
		}
	}
	p.rows = rows
	p.tree.SetKeys(rows, kit.In(p.tree, u))
	if _, ok := p.tree.Cursor(); !ok {
		p.tree.SetCursor(allKey, nil)
	}
	u.Invalidate()
}

func (p *Projects) item(k widget.Key) widget.TreeItem {
	s := string(k)
	n := func(at string) string {
		if c := p.counts[at]; c > 0 {
			return strconv.Itoa(c)
		}
		return ""
	}
	amber, teal, green := kit.Amber, kit.Teal, kit.Green
	switch {
	case s == allKey:
		return widget.TreeItem{Text: "To review", Icon: icon.Inbox, IconInk: &amber, Detail: n(allKey), Face: widget.MediumFont}
	case s == eventsKey:
		return widget.TreeItem{Text: "Recent activity", Icon: icon.History, IconInk: &teal, Face: widget.MediumFont}
	case strings.HasPrefix(s, groupOf):
		g := strings.TrimPrefix(s, groupOf)
		ic := icon.FolderOpen
		if p.shut[g] {
			ic = icon.Folder
		}
		return widget.TreeItem{Text: path.Base(g), Depth: strings.Count(g, "/"), Branch: true, Open: !p.shut[g], Icon: ic, IconInk: &amber, Detail: n(g)}
	}
	full := strings.TrimPrefix(s, project1)
	it := widget.TreeItem{Text: path.Base(full), Depth: strings.Count(full, "/"), Icon: icon.GitPullRequest, IconInk: &green, Detail: n(full)}
	if p.failed[full] {
		ink := widget.FieldError
		it.IconInk, it.Detail = &ink, "couldn't load"
	}
	return it
}

func (p *Projects) activate(k widget.Key, u *gunim.UI) gunim.Intent {
	s := string(k)
	switch {
	case s == allKey:
		p.open("", TabRequests, u)
	case s == eventsKey:
		p.open("", TabActivity, u)
	case strings.HasPrefix(s, groupOf):
		g := strings.TrimPrefix(s, groupOf)
		p.shut[g] = !p.shut[g]
		p.fill(u)
	default:
		full := strings.TrimPrefix(s, project1)
		p.open(full, TabActivity, u)
		p.open(full, TabIssues, u)
		p.open(full, TabRequests, u) // in front
	}
	return nil
}

func (p *Projects) open(project, what string, u *gunim.UI) {
	if p.Open != nil {
		p.Open(project, what, u)
	}
}

// offer sets the menu's items for a row, and reports whether it has any.
func (p *Projects) offer(k widget.Key) bool {
	s := string(k)
	var items []widget.MenuItem
	p.acts = nil
	add := func(it widget.MenuItem, do func(u *gunim.UI) gunim.Intent) {
		items, p.acts = append(items, it), append(p.acts, do)
	}
	opens := func(full, what string) func(u *gunim.UI) gunim.Intent {
		return func(u *gunim.UI) gunim.Intent { p.open(full, what, u); return nil }
	}
	switch {
	case s == allKey:
		add(widget.MenuItem{Label: "Open", Icon: icon.Inbox}, opens("", TabRequests))
	case s == eventsKey:
		add(widget.MenuItem{Label: "Open", Icon: icon.History}, opens("", TabActivity))
	case strings.HasPrefix(s, groupOf):
		add(widget.MenuItem{Label: "Open recent activity", Icon: icon.History}, opens(strings.TrimPrefix(s, groupOf), TabActivity))
	case strings.HasPrefix(s, project1):
		full := strings.TrimPrefix(s, project1)
		add(widget.MenuItem{Label: "Open merge requests", Icon: icon.GitPullRequest}, opens(full, TabRequests))
		add(widget.MenuItem{Label: "Open recent activity", Icon: icon.History}, opens(full, TabActivity))
		add(widget.MenuItem{Label: "Open issues", Icon: icon.Kanban}, opens(full, TabIssues))
		add(widget.MenuItem{Label: "Open in GitLab", Icon: icon.ExternalLink, Break: true}, func(*gunim.UI) gunim.Intent {
			return kit.Link{URL: p.state.Server + "/" + full, Sure: true}
		})
		add(widget.MenuItem{Label: "Stop following", Icon: icon.Trash2, Danger: true, Break: true}, func(*gunim.UI) gunim.Intent { return Drop{full} })
	default:
		return false
	}
	p.menu.SetItems(items)
	return true
}

// Key implements [kit.Keyed]: nothing of its own.
func (p *Projects) Focus() gunim.Node { return p.tree }
