package issues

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
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Read asks for an issue as it is now, with its comments. It is answered with [Thread].
type Read struct {
	Project string
	IID     int
}

// Thread answers [Read].
type Thread struct {
	Project string
	IID     int
	Issue   model.Issue
	Notes   []model.Note // the oldest first, without what GitLab notes by itself
	Failed  string
	Now     time.Time
}

// Detail shows an issue and its comments.
type Detail struct {
	*kit.Pane
	project string
	issue   model.Issue
	now     time.Time

	title  *widget.Label
	about  *widget.Label
	labels *stack
	body   *kit.Text
	notes  *stack
	count  *widget.Label
	asking *kit.Doing
	failed *widget.Label
	scroll *widget.Scroll
}

// NewDetail makes the tab of an issue, which shows what is known of it until [Detail.Set].
func NewDetail(project string, is model.Issue) *Detail {
	d := &Detail{project: project, issue: is, title: widget.NewLabel(""), about: label("", true), labels: &stack{}, body: kit.Markdown("", kit.Prose{}),
		notes: &stack{gap: 14}, count: label("", false), asking: kit.NewDoing(false), failed: label("", false)}
	d.title.Face, d.title.MaxLines, d.title.Selectable = widget.MediumFont, 3, true
	d.failed.Color, d.failed.MaxLines = widget.FieldError, 3
	d.count.Face = widget.MediumFont
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	tools := widget.Row(d.asking, button(icon.RefreshCw, kit.KeySync.Tip(), func(*gunim.UI) gunim.Intent { return Read{d.project, d.issue.IID} }),
		button(icon.ExternalLink, "Open in GitLab", func(*gunim.UI) gunim.Intent { return kit.Link{URL: d.issue.URL, Sure: true} }))
	head := widget.Row(d.title, tools)
	head.Grow(d.title, 1)
	col := widget.Column(head, d.about, d.labels, d.failed, widget.NewDivider(), d.body, widget.NewDivider(), d.count, d.notes)
	col.Cross, col.Gap = widget.CrossStretch, theme.Fixed[float32](10)
	box := widget.NewBox(col)
	box.Padding = theme.Fixed(geom.Insets{Left: 24, Right: 24, Top: 18, Bottom: 24})
	d.scroll = widget.NewScroll(box)
	d.Pane = kit.NewPane(d.scroll, nil, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyF5 && e.Mods == 0 {
			u.Send(d, Read{d.project, d.issue.IID})
			return true
		}
		return false
	})
	d.show(nil)
	d.asking.Set("Loading comments", nil)
	return d
}

// Focus is what takes the keyboard as the tab shows.
func (d *Detail) Focus() gunim.Node { return d.scroll }

// Key is the tab's: the project and the issue's number.
func (d *Detail) Key() (string, int) { return d.project, d.issue.IID }

// Set shows the issue as GitLab has it now.
func (d *Detail) Set(t Thread, u *gunim.UI) {
	u = kit.In(d, u)
	if t.Issue.IID != 0 {
		d.issue = t.Issue
	}
	d.now = t.Now
	d.failed.Text = t.Failed
	d.asking.Set("", u)
	d.show(u)
	var kids []gunim.Node
	for _, n := range t.Notes {
		who := label(n.Author+" · "+kit.Ago(t.Now.Sub(n.At)), true)
		who.Face = widget.BadgeFont
		c := widget.Column(who, kit.Markdown(n.Body, kit.Prose{}))
		c.Cross, c.Gap = widget.CrossStretch, theme.Fixed[float32](4)
		box := widget.NewBox(c)
		box.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 12, Top: 8, Bottom: 10})
		box.Fill, box.Edge = widget.PanelFill, widget.DividerInk
		kids = append(kids, box)
	}
	d.count.Text = kit.Count(len(t.Notes), "comment")
	if len(t.Notes) == 0 && t.Failed == "" {
		d.count.Text = "No comments"
	}
	d.notes.set(kids, u)
}

// show shows what is known of the issue itself.
func (d *Detail) show(u *gunim.UI) {
	is := d.issue
	d.title.Text = is.Title + "  #" + strconv.Itoa(is.IID)
	state := "Open"
	if is.State == "closed" {
		state = "Closed"
	}
	about := []string{state, "opened by " + is.Author}
	var who []string
	for _, p := range is.Assignees {
		who = append(who, p.Name)
	}
	if len(who) > 0 {
		about = append(about, "assigned to "+strings.Join(who, ", "))
	}
	if is.Milestone != nil {
		about = append(about, "milestone "+is.Milestone.Title)
	}
	if !is.Updated.IsZero() && !d.now.IsZero() {
		about = append(about, "updated "+kit.Ago(d.now.Sub(is.Updated)))
	}
	d.about.Text = strings.Join(about, " · ")
	d.about.MaxLines = 2
	var chips []gunim.Node
	for _, name := range is.Labels {
		chips = append(chips, widget.NewBadge(name))
	}
	d.labels.set([]gunim.Node{widget.NewWrap(chips...)}, u)
	words := is.Description
	if strings.TrimSpace(words) == "" {
		words = "*No description*"
	}
	d.body.Set(words, u)
}

// stack lays nodes one under another, and they may change.
type stack struct {
	kids []gunim.Node
	gap  float32
}

func (s *stack) set(kids []gunim.Node, u *gunim.UI) {
	u = kit.In(s, u)
	if u != nil {
		for _, k := range s.kids {
			u.Remove(k)
		}
	}
	s.kids = kids
	if u != nil {
		for _, k := range kids {
			u.Insert(s, k)
		}
		u.Invalidate()
	}
}

// Children implements [gunim.Composite].
func (s *stack) Children() []gunim.Node { return s.kids }

// Layout implements [gunim.Node].
func (s *stack) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	var y float32
	for i := range kids.Len() {
		if i > 0 {
			y += s.gap
		}
		kids.At(i).Place(geom.Pt(0, y))
		y += kids.At(i).Layout(gunim.Constraints{Min: geom.Sz(c.Max.W, 0), Max: c.Max}).H
	}
	return geom.Sz(c.Max.W, y)
}

// Paint implements [gunim.Node].
func (s *stack) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for i := range kids.Len() {
		kids.At(i).Paint(p)
	}
}
