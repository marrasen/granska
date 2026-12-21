package issues

import (
	"image/color"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/chat"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/markdown"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Read asks for an issue as it is now, with its comments. It is answered with [Thread].
type Read struct {
	Project string
	IID     int
}

// Talk is something the user did in an issue's conversation: one of package chat's intents.
type Talk struct {
	Project string
	IID     int
	In      gunim.Intent
}

// Thread is an issue and what is said about it.
type Thread struct {
	Project string
	IID     int
	issues.TalkView
	Now time.Time
}

// Detail shows an issue, and the comments on it as a conversation, with its description first.
type Detail struct {
	*kit.Pane
	// Tell shows a notice over the window.
	Tell func(t kit.Told, u *gunim.UI)
	// Drafts are what is written of issues in the window.
	Drafts *Drafts
	// Open opens the issue's parent or a child item.
	Open func(is model.Issue, u *gunim.UI)
	// Close closes the tab, as a new issue's does once it is given up.
	Close func(u *gunim.UI)

	project string
	thread  Thread
	chat    *chat.View
	shown   bool // the conversation shows thread
	pages   *widget.Pages
	ed      *editor // where the issue is written, or nil
	wants   bool    // to be written once it is known

	title   *widget.Label
	tools   *widget.Fold
	line    *widget.Fold
	state   *widget.Badge
	about   *row
	labels  *row
	family  *family
	asking  *kit.Doing
	failed  *widget.Label
	failing *widget.Fold
}

// NewDetail makes the tab of an issue, which shows what is known of it until [Detail.Set]. With no IID it is a new one,
// which is written once [Detail.Edit] says what it begins with.
func NewDetail(project string, is model.Issue) *Detail {
	d := &Detail{project: project, title: widget.NewLabel(""), state: widget.NewBadge(""), about: newRow(), labels: newRow(),
		asking: kit.NewDoing(false), failed: label("", false)}
	d.thread.Issue = is
	d.title.Face, d.title.MaxLines, d.title.Selectable = widget.MediumFont, 3, true
	d.title.Size = theme.Fixed[float32](17)
	d.state.Dot = true
	d.failed.Color, d.failed.MaxLines, d.failed.Selectable = widget.FieldError, 3, true
	d.failing = widget.NewFold(d.failed, false)
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	edit := button(icon.Pencil, "Edit issue", func(u *gunim.UI) gunim.Intent { d.Edit(Start{}, u); return nil })
	old := is.IID != 0
	tools := widget.Row(d.asking, edit, button(icon.RefreshCw, kit.KeySync.Tip(), func(u *gunim.UI) gunim.Intent { return d.read(u) }),
		button(icon.ExternalLink, "Open in GitLab", func(*gunim.UI) gunim.Intent { return kit.Link{URL: d.thread.Issue.URL, Sure: true} }))
	d.tools = widget.NewFold(tools, old)
	head := gap(widget.Row(d.title, d.tools), 8)
	head.Grow(d.title, 1)
	line := gap(widget.Row(d.state, d.about), 8)
	line.Cross = widget.CrossCenter
	line.Grow(d.about, 1)
	d.line = widget.NewFold(line, old)
	d.family = newFamily(func(r model.Relative, u *gunim.UI) gunim.Intent {
		if r.Elsewhere != "" {
			return kit.Link{URL: r.URL, Sure: true}
		}
		if d.Open != nil {
			d.Open(r.Issue, u)
		}
		return nil
	})
	col := gap(widget.Column(d.family.up, head, d.line, d.labels, d.failing, d.family), 8)
	col.Cross, col.PartGaps = widget.CrossStretch, true
	top := widget.NewBox(col)
	top.Padding = theme.Fixed(geom.Insets{Left: 18, Right: 12, Top: 12, Bottom: 10})
	top.Edge, top.Sides = widget.DividerInk, widget.EdgeBottom

	d.chat = chat.NewView(chat.Options{Placeholder: "Write a comment", Hints: []string{"Ctrl+Enter sends. Markdown works", "@ mentions someone, and : finds an emoji"},
		FromStart: true, SendCtrlEnter: true, JoinLines: true, WithdrawLabel: "Delete", Complete: d.mention,
		Tint:   func(name string) (color.NRGBA, bool) { return kit.Tint(name), true },
		Reacts: func(e string) bool { return issues.EmojiName(e) != "" }})
	d.pages = widget.NewPages(d.chat)
	d.Pane = kit.NewPane(d.pages, top, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyF5 && e.Mods == 0 && old {
			u.Send(d, d.read(u))
			return true
		}
		return false
	})
	d.show(nil)
	if old {
		d.asking.Set("Loading comments", nil)
	}
	return d
}

// Start is what a new issue begins with, and what it may be given.
type Start struct {
	was issues.Fields
	c   Choices
}

// Edit has the issue written in its tab, as it is once that is known, or a new one as s says.
func (d *Detail) Edit(s Start, u *gunim.UI) {
	k := key{d.project, d.thread.Issue.IID}
	switch t := d.thread; {
	case d.ed != nil && (k.iid != 0 || d.ed.w.going || d.Drafts.has(k)):
	case k.iid == 0:
		d.write(s.was, s.c, u)
	case t.Read:
		d.write(issues.FieldsOf(t.Issue), Choices{t.Colours, t.People, t.Stones}, u)
	default: // once it is read, unless that failed
		d.wants = t.Failed == ""
		return
	}
	if u != nil {
		u.FocusFirstLaidOut(d.ed.Focus())
	}
}

// write shows where the issue is written in place of the conversation.
func (d *Detail) write(was issues.Fields, c Choices, u *gunim.UI) {
	d.wants, d.shown = false, false
	d.ed = newEditor(d.Drafts, d.project, d.thread.Issue.IID, was, c, d.left)
	d.pages.Show(d.ed, geom.Point{}, kit.In(d, u))
}

// left shows the conversation again once the issue is written, or closes the tab of a new one.
func (d *Detail) left(u *gunim.UI) {
	d.ed = nil
	if d.thread.Issue.IID == 0 {
		if d.Close != nil && u != nil {
			d.Close(u)
		}
		return
	}
	u = kit.In(d, u)
	d.pages.Show(d.chat, geom.Point{}, u)
	if u != nil {
		d.converse(u)
		u.FocusFirstLaidOut(d.chat)
	}
}

func (d *Detail) read(u *gunim.UI) gunim.Intent {
	d.asking.Set("Updating", u)
	return Read{d.project, d.thread.Issue.IID}
}

// Focus is what takes the keyboard as the tab shows.
func (d *Detail) Focus() gunim.Node {
	if d.ed != nil {
		return d.ed.Focus()
	}
	return d.chat
}

// Key is the tab's: the project and the issue's number.
func (d *Detail) Key() (string, int) { return d.project, d.thread.Issue.IID }

// mention finds who may be mentioned, by their name or username, as GitLab knows them by the latter.
func (d *Detail) mention(trigger rune, query string) (out []widget.Completion) {
	if trigger != '@' {
		return nil
	}
	q := strings.ToLower(query)
	for _, p := range d.thread.People {
		if strings.HasPrefix(strings.ToLower(p.Username), q) || strings.Contains(" "+strings.ToLower(p.Name), " "+q) {
			out = append(out, widget.Completion{Text: "@" + p.Username, Label: p.Name + "  @" + p.Username, Swatch: kit.Tint(p.Name)})
		}
	}
	return out
}

// MapIntent implements [gunim.IntentMapper]: what the user does in the conversation says which issue it is about.
func (d *Detail) MapIntent(in gunim.Intent, u *gunim.UI) gunim.Intent {
	switch in := in.(type) {
	case chat.Submitted, chat.Drafted, chat.ReactionToggled, chat.ReplyAsked, chat.EditAsked, chat.RetryAsked, chat.Cancelled:
		return d.said(in)
	case chat.WithdrawAsked:
		d.sure(in, u)
		return nil
	case chat.ImagePasted:
		d.Tell(kit.Told{Title: "Pictures can't be pasted here yet", Body: "Add the picture in GitLab instead.", Kind: widget.ToastInfo}, u)
		return nil
	case chat.OlderAsked: // all of them are here
		return nil
	case markdown.Link:
		return kit.Link{URL: d.address(in.URL)}
	}
	return in
}

func (d *Detail) said(in gunim.Intent) gunim.Intent { return Talk{d.project, d.thread.Issue.IID, in} }

// sure asks before a comment is deleted, as GitLab can't bring it back. One that never got there goes at once.
func (d *Detail) sure(in chat.WithdrawAsked, u *gunim.UI) {
	for _, s := range d.thread.Said {
		if s.Key == in.ID && s.ID == 0 {
			u.Send(d, d.said(in))
			return
		}
	}
	box := widget.NewDialog("Delete this comment?")
	words := label("It will be deleted in GitLab for everyone. This can't be undone.", false)
	words.MaxLines = 3
	box.Body, box.Danger = words, true
	box.SetButtons("Delete", "Cancel")
	box.OnAccept = func(*gunim.UI) gunim.Intent { return d.said(in) }
	u.Insert(d.Drafts.On, box)
}

// address is where a link in what is said goes, as GitLab shortens those to itself.
func (d *Detail) address(to string) string {
	base, err := url.Parse(d.thread.Issue.URL)
	if err != nil {
		return to
	}
	if strings.HasPrefix(to, "/uploads/") {
		project, _, _ := strings.Cut(d.thread.Issue.URL, "/-/")
		return project + to
	}
	if at, err := base.Parse(to); err == nil {
		return at.String()
	}
	return to
}

// Set shows the issue and its conversation as they are now.
func (d *Detail) Set(t Thread, u *gunim.UI) {
	if t.Issue.Title == "" { // not read yet
		t.Issue = d.thread.Issue
	}
	d.thread, d.shown = t, false
	u = kit.In(d, u)
	failed := ""
	if t.Failed != "" {
		failed = "Couldn't load the issue. " + kit.Shorten(t.Failed, 300)
		d.failed.Text = failed
	}
	d.failing.SetOpen(failed != "", u)
	if t.Read || failed != "" {
		d.asking.Set("", u)
	}
	d.show(u)
	if t.Failed != "" {
		d.wants = false
	}
	if d.ed == nil && t.Read && (d.wants || d.Drafts.has(key{d.project, t.IID})) { // what was written before shows again
		d.write(issues.FieldsOf(t.Issue), Choices{t.Colours, t.People, t.Stones}, u)
	}
	if u != nil {
		d.converse(u)
	}
}

// Transition implements [gunim.Transitioner]: as the tab comes into the window, the conversation gets what came before.
func (d *Detail) Transition(p gunim.Presence, f gunim.Frame) bool {
	if p == gunim.Entering && !d.shown {
		d.shown = true
		f.UI().After(0, func(u *gunim.UI) {
			if u.Holds(d) {
				d.converse(u)
			}
		})
	}
	return true
}

// converse shows the conversation.
func (d *Detail) converse(u *gunim.UI) {
	t := d.thread
	if !t.Read && len(t.Said) == 0 || d.ed != nil {
		return
	}
	d.shown = true
	c := chat.Conversation{ID: d.project + "#" + strconv.Itoa(t.IID), Title: t.Issue.Title, Editing: t.Editing, Draft: chat.Draft{Text: t.Draft, Seq: t.Drafts}}
	msgs := make([]chat.Message, len(t.Said))
	for i, s := range t.Said {
		m := chat.Message{ID: s.Key, Author: s.Author.Name, Mine: s.Mine, At: s.At.Local(), Body: s.Body, Edited: s.Edited}
		switch {
		case s.Sending:
			m.State = chat.Pending
		case s.Failed:
			m.State = chat.Failed
		}
		if i == 0 && strings.TrimSpace(s.Body) == "" {
			m.Body = "*No description*"
		}
		if s.To != "" {
			m.Reply = d.quote(s.To)
		}
		for _, r := range s.Reactions {
			m.Reactions = append(m.Reactions, reaction(r, t.Me))
		}
		msgs[i] = m
	}
	if t.Replying != "" {
		c.Replying = d.quote(t.Replying)
	}
	c.Items = chat.Timeline(msgs, t.Now, "")
	d.chat.Set(c, u)
}

// quote is the comment of a key as an answer to it shows it.
func (d *Detail) quote(key string) chat.Quote {
	for _, s := range d.thread.Said {
		if s.Key == key {
			return chat.Quote{ID: key, Author: s.Author.Name, Text: s.Body}
		}
	}
	return chat.Quote{ID: key, Gone: true}
}

func reaction(r model.Reaction, me model.Person) chat.Reaction {
	out := chat.Reaction{Emoji: issues.Emoji(r.Name), Count: len(r.Who)}
	var who []string
	for _, p := range r.Who {
		if p.Username == me.Username {
			out.Mine = true
			who = append([]string{"You"}, who...)
		} else {
			who = append(who, p.Name)
		}
	}
	out.Who = strings.Join(who, ", ")
	return out
}

// show shows what is known of the issue itself.
func (d *Detail) show(u *gunim.UI) {
	is, now := d.thread.Issue, d.thread.Now
	if d.title.Text = is.Title; is.IID == 0 {
		d.title.Text = "New issue"
	}
	d.state.Text, d.state.Ink = "Open", kit.Green
	if is.State == "closed" {
		d.state.Text, d.state.Ink = "Closed", kit.Violet
	}
	about := []gunim.Node{label("#"+strconv.Itoa(is.IID), true)}
	if is.Author != "" {
		about = append(about, label("opened by", true), kit.Avatar(is.Author), label(is.Author, false))
	}
	if len(is.Assignees) > 0 {
		about = append(about, label("· assigned to", true))
		for _, p := range is.Assignees {
			about = append(about, kit.Avatar(p.Name), label(p.Name, false))
		}
	}
	if is.Milestone != nil {
		m := widget.NewIcon(icon.Milestone, "Milestone")
		m.Color = kit.Teal
		about = append(about, label("·", true), m, label(is.Milestone.Title, false))
	}
	if !is.Updated.IsZero() && !now.IsZero() {
		about = append(about, label("· updated "+kit.Ago(now.Sub(is.Updated)), true))
	}
	d.about.set(about, u)
	var chips []gunim.Node
	for _, name := range is.Labels {
		chips = append(chips, kit.Tag(name, d.thread.Colours[name]))
	}
	d.labels.set(chips, u)
	d.family.set(d.thread.Family, d.thread.Colours, u)
}

// row lays nodes one after another, over as many lines as they take, and they may change. With none it takes no room.
type row struct{ kids []gunim.Node }

func newRow() *row { return &row{} }

func (s *row) set(kids []gunim.Node, u *gunim.UI) {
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
func (s *row) Children() []gunim.Node { return s.kids }

// Layout implements [gunim.Node].
func (s *row) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	const space = 6
	var x, y, high float32
	line := 0 // the first of the line
	size := make([]geom.Size, kids.Len())
	at := make([]geom.Point, kids.Len())
	level := func(to int) { // each stands in the middle of its line
		for i := line; i < to; i++ {
			kids.At(i).Place(geom.Pt(at[i].X, y+(high-size[i].H)/2))
		}
	}
	for i := range kids.Len() {
		size[i] = kids.At(i).Layout(gunim.Loose(c.Max))
		if x > 0 && x+size[i].W > c.Max.W {
			level(i)
			x, y, high, line = 0, y+high+space, 0, i
		}
		at[i].X = x
		x, high = x+size[i].W+space, max(high, size[i].H)
	}
	level(kids.Len())
	return geom.Sz(c.Max.W, y+high)
}

// Paint implements [gunim.Node].
func (s *row) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for i := range kids.Len() {
		kids.At(i).Paint(p)
	}
}
