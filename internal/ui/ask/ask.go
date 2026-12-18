// Package ask is the pane where the user asks an assistant about the change.
package ask

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// State is the conversation, and who to ask next.
type State struct {
	ask.View
	Mind  ask.Mind
	URL   string // the merge request's, or nothing
	Draft string // what was typed before and not asked
}

// Which answers Elsewhere when it isn't known which thread made the change.
type Which struct{}

// Again gives a question back that can't be asked now.
type Again struct{ Question }

// DraftKey is what a [kit.Draft] of a question goes by.
const DraftKey = "ask"

// What the pane asks of the application.
type (
	// Question asks something, perhaps about some lines.
	Question struct {
		Text string
		ask.Mind
		About *model.Quote
	}
	// Stop ends the answer.
	Stop struct{}
	// Clear begins a new conversation.
	Clear struct{}
	// Elsewhere has the question typed be a draft in the T3 Code thread that made the change. Link is the thread's, if the
	// user has just given it, and Other has them asked for it again.
	Elsewhere struct {
		Text, Link string
		About      *model.Quote
		Other      bool
	}
)

// Pane shows the conversation.
//
// Keys: Enter sends and Shift+Enter breaks the line. Escape leaves the lines that the question is about.
type Pane struct {
	*kit.Pane
	Field *widget.TextArea // to type in
	// Open shows a place, Find finds the file that some words name, and Tell shows a notice.
	Open func(at model.Spot, u *gunim.UI)
	Find func(words string) (model.Spot, bool)
	Tell func(kit.Told, *gunim.UI)

	state State
	turn  int // counts the conversations shown
	about *model.Quote

	list   *widget.VirtualList
	quote  *widget.Label
	quoted *widget.Fold
	doing  *widget.Label
	work   *widget.Fold
	send   *widget.Button
	llm    *widget.Dropdown
	effort *widget.Dropdown
	link   *widget.TextField
	linked *widget.Fold
}

// names are what the models are called, and efforts the efforts.
func names() []widget.MenuItem {
	items := make([]widget.MenuItem, len(ask.Models))
	for i, m := range ask.Models {
		items[i].Label = strings.ToUpper(m[:1]) + m[1:]
	}
	return items
}

func efforts() []widget.MenuItem {
	said := map[string]string{"": "Usual", "xhigh": "Extra high"}
	items := make([]widget.MenuItem, len(ask.Efforts))
	for i, e := range ask.Efforts {
		if items[i].Label = said[e]; items[i].Label == "" {
			items[i].Label = strings.ToUpper(e[:1]) + e[1:]
		}
		items[i].Label += " effort"
	}
	items[0].Break, items[1].Break = false, true
	return items
}

// New makes the pane.
func New(st State) *Pane {
	p := &Pane{Field: widget.NewTextArea(), quote: widget.NewLabel(""), doing: widget.NewLabel(""), send: widget.NewButton("Ask"), llm: widget.NewDropdown(names()), effort: widget.NewDropdown(efforts())}
	p.list = widget.NewVirtualList(p.row)
	p.list.StickToEnd = true
	p.quote.MaxLines, p.doing.MaxLines, p.doing.Color = 1, 1, widget.Placeholder
	p.Field.Placeholder, p.Field.Rows, p.Field.MaxRows = "Ask about this change", 2, 10
	p.Field.SetText(st.Draft, nil)
	p.Field.OnChange = func(text string, _ *gunim.UI) gunim.Intent { return kit.Draft{Key: DraftKey, Text: text} }
	p.Field.OnCommit = func(string, *gunim.UI) gunim.Intent { return p.ask(nil) }
	p.send.Kind, p.send.KeepFocus, p.send.OnClick = widget.ButtonPrimary, true, p.ask
	p.llm.SetSelected(max(0, slices.Index(ask.Models, st.Mind.Model)), nil)
	p.effort.SetSelected(max(0, slices.Index(ask.Efforts, st.Mind.Effort)), nil)
	p.llm.Tooltip, p.effort.Tooltip = "Who answers", "How hard it thinks. More takes longer, and uses more of your plan"

	not := widget.NewIconButton(icon.X, "Don't ask about these lines (Esc)")
	not.KeepFocus, not.OnClick = true, func(u *gunim.UI) gunim.Intent { p.Quote(nil, u); return nil }
	code := widget.NewIcon(icon.TextQuote, "")
	lines := widget.Row(code, p.quote, not)
	lines.Grow(p.quote, 1)
	lines.Gap = theme.Fixed[float32](8)
	p.quoted = widget.NewFold(lines, false)

	stop := widget.NewButton("Stop")
	stop.KeepFocus, stop.OnClick = true, widget.Sends(Stop{})
	busy := widget.NewProgressBar()
	busy.Indeterminate = true
	words := widget.Column(p.doing, busy)
	words.Cross, words.Gap = widget.CrossStretch, theme.Fixed[float32](6)
	work := widget.Row(words, stop)
	work.Grow(words, 1)
	work.Gap = theme.Fixed[float32](12)
	p.work = widget.NewFold(work, false)

	anew := widget.NewIconButton(icon.MessageSquarePlus, "Begin a new conversation")
	anew.KeepFocus, anew.OnClick = true, widget.Sends(Clear{})
	room := widget.NewLabel("")
	tools := widget.Row(anew, room, p.llm, p.effort, p.send)
	if st.URL != "" {
		tools = widget.Row(anew, p.elsewhere(st.URL), room, p.llm, p.effort, p.send)
	}
	tools.Grow(room, 1)
	tools.Gap = theme.Fixed[float32](8)
	p.link = widget.NewTextField()
	p.link.Placeholder = "The T3 Code thread's link: Copy thread, and paste it here"
	p.link.OnCommit = func(link string, u *gunim.UI) gunim.Intent {
		p.link.SetText("", u)
		p.linked.SetOpen(false, u)
		return p.over(link, false)
	}
	p.linked = widget.NewFold(p.link, false)
	foot := widget.Column(p.work, p.quoted, p.Field, p.linked, tools)
	foot.Cross, foot.Gap, foot.PartGaps = widget.CrossStretch, theme.Fixed[float32](8), true
	under := widget.NewBox(foot)
	under.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 12, Top: 10, Bottom: 10})
	under.Edge, under.Sides = widget.DividerInk, widget.EdgeTop
	all := widget.Column(p.list, under)
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	all.Grow(p.list, 1)
	p.Pane = kit.NewPane(all, nil, p.keys)
	p.Set(st.View, nil)
	return p
}

// elsewhere is the button with the ways to the chat that made the change.
func (p *Pane) elsewhere(url string) gunim.Node {
	b := widget.NewMenuButton("", []widget.MenuItem{{Label: "Write it in the T3 Code thread that made this", Icon: icon.MessageSquareShare},
		{Label: "Choose another T3 Code thread", Icon: icon.Link}, {Label: "Copy claude --from-pr", Icon: icon.SquareTerminal}})
	b.Icon, b.Ghost, b.KeepFocus = icon.MessageSquareShare, true, true
	b.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < 2 {
			return p.over("", i == 1)
		}
		u.SetClipboard("claude --from-pr " + url)
		p.Tell(kit.Told{Title: "Copied the command", Body: "Run it in a checkout of the project. It goes on with the session that made the merge request, if that was Claude Code.", Kind: widget.ToastSuccess}, u)
		return nil
	}
	return b
}

func (p *Pane) over(link string, other bool) gunim.Intent {
	return Elsewhere{Text: strings.TrimSpace(p.Field.Text()), Link: link, About: p.about, Other: other}
}

// Which asks for the link to the thread.
func (p *Pane) Which(u *gunim.UI) {
	p.linked.SetOpen(true, u)
	u.FocusFirstLaidOut(p.link)
}

func (p *Pane) keys(e input.KeyPress, u *gunim.UI) bool {
	if e.Key == input.KeyEscape && p.linked.Open() {
		p.linked.SetOpen(false, u)
		u.Focus(p.Field)
		return true
	}
	if e.Key == input.KeyEscape && p.about != nil {
		p.Quote(nil, u)
		return true
	}
	return false
}

// ask sends what is typed, unless an answer is still on its way.
func (p *Pane) ask(u *gunim.UI) gunim.Intent {
	words := strings.TrimSpace(p.Field.Text())
	if p.state.Busy || words == "" {
		return nil
	}
	q := Question{Text: words, Mind: ask.Mind{Model: ask.Models[max(0, p.llm.Selected())], Effort: ask.Efforts[max(0, p.effort.Selected())]}, About: p.about}
	p.Field.SetText("", u)
	p.Quote(nil, u)
	return q
}

// Again has the question in the field once more, unless another is begun.
func (p *Pane) Again(a Again, u *gunim.UI) {
	if p.Field.Text() == "" {
		p.Field.SetText(a.Text, u)
		p.Quote(a.About, u)
	}
}

// Quote has the next question be about some lines, or about none.
func (p *Pane) Quote(about *model.Quote, u *gunim.UI) {
	if p.about = about; about != nil {
		p.quote.Text = "About " + where(about)
	}
	p.quoted.SetOpen(about != nil, u)
}

func where(q *model.Quote) string {
	words := kit.Lines(q.First, q.Last) + " of " + path.Base(strings.ReplaceAll(q.At.Path, `\`, "/"))
	if q.At.Old {
		words += " before the change"
	}
	return words
}

// Set shows how far the conversation has come.
func (p *Pane) Set(v ask.View, u *gunim.UI) {
	if len(v.Messages) < len(p.state.Messages) {
		p.turn++
	}
	p.state.View = v
	if p.work.SetOpen(v.Busy, u); v.Busy {
		p.doing.Text = v.Doing
		if v.Doing == "" {
			p.doing.Text = "Answering"
		}
	}
	keys := []widget.Key{p.key(0)}
	for i := range v.Messages {
		k := p.key(i + 1)
		keys = append(keys, k)
		if n, ok := p.list.Row(k); ok {
			if a, ok := n.(*answer); ok {
				a.set(v.Messages[i], v.Busy && i == len(v.Messages)-1, u)
			}
		}
	}
	p.list.SetKeys(keys, kit.In(p.list, u))
	if u != nil {
		u.Invalidate()
	}
}

func (p *Pane) key(i int) widget.Key { return widget.Key(fmt.Sprintf("%d/%d", p.turn, i)) }

func (p *Pane) row(k widget.Key) gunim.Node {
	_, n, _ := strings.Cut(string(k), "/")
	i, _ := strconv.Atoi(n)
	if i == 0 || i > len(p.state.Messages) {
		hello := widget.NewLabel("Claude can read this change and the code round it, and do nothing else. Select some lines in the code and press a to ask about them. " +
			"What you ask, and the code it reads to answer, goes to Anthropic with your own login.")
		hello.Color = widget.Placeholder
		return in(hello, 14, 10)
	}
	m := p.state.Messages[i-1]
	if !m.Mine {
		return p.answer(m, p.state.Busy && i == len(p.state.Messages))
	}
	words := widget.NewLabel(m.Text)
	words.Selectable = true
	col := widget.Column(words)
	if m.About != nil {
		to := widget.NewLink(where(m.About))
		to.OnClick = func(u *gunim.UI) gunim.Intent { p.Open(m.About.At, u); return nil }
		col = widget.Column(to, words)
	}
	col.Cross, col.Gap = widget.CrossStretch, theme.Fixed[float32](4)
	card := widget.NewBox(col)
	card.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 12, Top: 8, Bottom: 8})
	card.Fill, card.Radius = codeview.CardFill, theme.Fixed[float32](8)
	return in(card, 12, 6)
}

func in(n gunim.Node, side, over float32) gunim.Node {
	b := widget.NewBox(n)
	b.Padding = theme.Fixed(geom.Insets{Left: side, Right: side, Top: over, Bottom: over})
	return b
}

// answer is an answer, which may still grow.
type answer struct {
	*widget.Box
	words  *kit.Text
	foot   *widget.Fold
	looked *widget.Label
	failed *widget.Label
	wrong  *widget.Fold
	said   string
}

func (p *Pane) answer(m ask.Message, busy bool) *answer {
	a := &answer{looked: widget.NewLabel(""), failed: widget.NewLabel("")}
	a.words = kit.Markdown("", kit.Prose{Colour: tsx.ForName, File: p.file, Open: func(at model.Spot, u *gunim.UI) { p.Open(at, u) }})
	a.looked.Color, a.looked.MaxLines = widget.Placeholder, 1
	a.failed.Color, a.failed.Selectable = widget.FieldError, true
	copied := widget.NewIconButton(icon.Copy, "Copy the answer")
	copied.KeepFocus, copied.OnClick = true, func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(a.said)
		p.Tell(kit.Told{Title: "Copied the answer", Kind: widget.ToastSuccess}, u)
		return nil
	}
	row := widget.Row(a.looked, copied)
	row.Grow(a.looked, 1)
	a.foot, a.wrong = widget.NewFold(row, false), widget.NewFold(a.failed, false)
	col := widget.Column(a.words, a.wrong, a.foot)
	col.Cross, col.Gap, col.PartGaps = widget.CrossStretch, theme.Fixed[float32](6), true
	a.Box = widget.NewBox(col)
	a.Padding = theme.Fixed(geom.Insets{Left: 16, Right: 16, Top: 6, Bottom: 6})
	a.set(m, busy, nil)
	return a
}

func (a *answer) set(m ask.Message, busy bool, u *gunim.UI) {
	if m.Text != a.said {
		a.said = m.Text
		a.words.Set(m.Text, u)
	}
	switch n := len(m.Looked); n {
	case 0:
		a.looked.Text = ""
	case 1:
		a.looked.Text = kit.Shorten(m.Looked[0], 80)
	default:
		a.looked.Text = fmt.Sprintf("Looked in %d places, last: %s", n, kit.Shorten(m.Looked[n-1], 60))
	}
	a.foot.SetOpen(!busy && m.Text != "", u)
	if a.wrong.SetOpen(m.Failed != "", u); m.Failed != "" {
		a.failed.Text = m.Failed
	}
}

// file finds a place that the answer names. The assistant sees the program in two folders, head and base.
func (p *Pane) file(words string) (model.Spot, bool) {
	if p.Find == nil {
		return model.Spot{}, false
	}
	old := strings.HasPrefix(words, "base/") || strings.Contains(words, "/base/") && strings.HasPrefix(words, "/")
	at, ok := p.Find(strings.TrimPrefix(strings.TrimPrefix(words, "head/"), "base/"))
	at.Old = old
	return at, ok
}
