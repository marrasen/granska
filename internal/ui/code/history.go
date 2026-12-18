package code

import (
	"strconv"
	"strings"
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

// Commits lists the commits that changed a file. Enter or a click opens one in GitLab, or copies its name.
type Commits struct {
	*kit.Pane
	Tell  func(kit.Told, *gunim.UI)
	shown Historied
	tree  *widget.Tree
	count *widget.Label
}

// NewCommits makes an empty list.
func NewCommits() *Commits {
	c := &Commits{tree: widget.NewTree(), count: label("Press h in a file or the diff to see the commits that changed the file", true)}
	c.count.MaxLines = 2
	c.tree.Item, c.tree.OnActivate = c.item, c.pick
	c.tree.DoubleClick = true
	top := widget.NewBox(c.count)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	c.Pane = kit.NewPane(c.tree, top, func(input.KeyPress, *gunim.UI) bool { return false })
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
		c.count.Text = count(len(h.Commits), "commit") + " changed " + name
	}
	keys := make([]widget.Key, len(h.Commits))
	for i := range keys {
		keys[i] = widget.Key("c" + strconv.Itoa(i))
	}
	c.tree.SetKeys(keys, kit.In(c.tree, u))
	if len(keys) > 0 {
		c.tree.SetCursor(keys[0], u)
	}
	u.Invalidate()
}

func (c *Commits) at(k widget.Key) (model.Commit, bool) {
	i, err := strconv.Atoi(strings.TrimPrefix(string(k), "c"))
	if err != nil || i < 0 || i >= len(c.shown.Commits) {
		return model.Commit{}, false
	}
	return c.shown.Commits[i], true
}

func (c *Commits) item(k widget.Key) widget.TreeItem {
	m, ok := c.at(k)
	if !ok {
		return widget.TreeItem{}
	}
	return widget.TreeItem{Text: m.Title, Icon: icon.GitCommitHorizontal, Detail: m.Author + "  ·  " + m.At.Format(time.DateOnly) + "  ·  " + m.SHA[:min(8, len(m.SHA))]}
}

func (c *Commits) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	m, ok := c.at(k)
	if !ok {
		return nil
	}
	if c.shown.Web != "" {
		return kit.Link{URL: c.shown.Web + m.SHA, Sure: true}
	}
	u.SetClipboard(m.SHA)
	c.Tell(kit.Told{Title: "Commit hash copied", Body: m.SHA, Kind: widget.ToastSuccess}, u)
	return nil
}
