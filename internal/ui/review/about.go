package review

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// About is what there is to read about the change besides its code.
type About struct {
	Description string
	Commits     []model.Commit
	Threads     []model.Thread
	Approval    *model.Approval // nil once it is merged, or if it can't be read
	Failed      string          // why some of it is missing
}

// Overview shows the description, the commits and what was said.
type Overview struct {
	*kit.Pane
	// Open shows the line that a thread is about.
	Open func(at model.Spot, u *gunim.UI)
	// File finds the file of the project that some words name.
	File func(words string) (model.Spot, bool)
	// Comment has the user write about the merge request, or in a thread.
	Comment func(about kit.Topic, u *gunim.UI)

	mr    model.MR
	about *About
	list  *widget.VirtualList
	turn  int // counts what was shown
}

// NewOverview makes the pane for a merge request, with nothing in it yet.
func NewOverview(mr model.MR) *Overview {
	o := &Overview{mr: mr}
	o.list = widget.NewVirtualList(o.part)
	o.list.SetKeys([]widget.Key{"d"}, nil)
	o.Pane = kit.NewPane(o.list, nil, func(input.KeyPress, *gunim.UI) bool { return false })
	return o
}

// Focusable implements [gunim.Focusable], for the keys that scroll.
func (o *Overview) Focusable() bool { return true }

// Handle implements [gunim.Handler].
func (o *Overview) Handle(e input.Event, u *gunim.UI) bool {
	_, key := e.(input.KeyPress)
	return key && o.list.Handle(e, u)
}

// Set shows what is known.
func (o *Overview) Set(a About, u *gunim.UI) {
	o.about = &a
	o.turn++
	keys := []widget.Key{"D"}
	if a.Failed != "" {
		keys = append(keys, "f")
	}
	if a.Approval != nil && len(a.Approval.By) > 0 {
		keys = append(keys, "a")
	}
	keys = append(keys, "c")
	for i := range a.Commits {
		keys = append(keys, widget.Key("c"+strconv.Itoa(i)))
	}
	if len(a.Threads) > 0 || o.mr.Server != "" {
		keys = append(keys, "t")
	}
	for i := range a.Threads {
		keys = append(keys, widget.Key("t"+strconv.Itoa(i)))
	}
	for i := range keys { // a row is made once for each key
		keys[i] += widget.Key("/" + strconv.Itoa(o.turn))
	}
	o.list.SetKeys(keys, kit.In(o.list, u))
}

// Renew shows the same again, now that more may be known of what its words name.
func (o *Overview) Renew(u *gunim.UI) {
	if o.about != nil {
		o.Set(*o.about, u)
	}
}

func quiet(words string) *widget.Label {
	l := widget.NewLabel(words)
	l.Color = widget.Placeholder
	return l
}

func padded(n gunim.Node, top, bottom float32) gunim.Node {
	b := widget.NewBox(n)
	b.Padding = theme.Fixed(geom.Insets{Left: 18, Right: 18, Top: top, Bottom: bottom})
	return b
}

func heading(words string) gunim.Node {
	l := widget.NewLabel(words)
	l.Face = widget.MediumFont
	return padded(l, 16, 2)
}

// part is the node of a row of the list.
func (o *Overview) part(k widget.Key) gunim.Node {
	if k == "d" {
		d := kit.NewDoing(true)
		d.Set("Asking GitLab", nil)
		return padded(d, 24, 8)
	}
	a := o.about
	words, _, _ := strings.Cut(string(k), "/")
	k = widget.Key(words)
	i, err := strconv.Atoi(words[1:])
	switch {
	case k == "D":
		if strings.TrimSpace(a.Description) == "" {
			return padded(quiet("It has no description"), 16, 8)
		}
		return padded(kit.Markdown(a.Description, o.prose(false)), 16, 8)
	case k == "f":
		l := widget.NewLabel(a.Failed)
		l.Color, l.Selectable = widget.FieldError, true
		return padded(l, 4, 4)
	case k == "a":
		return padded(quiet("Approved by "+strings.Join(a.Approval.By, ", ")), 4, 4)
	case k == "c":
		return heading(count(len(a.Commits), "commit"))
	case k == "t":
		return o.said()
	case k[0] == 'c' && err == nil:
		c := a.Commits[i]
		title := widget.NewLabel(c.Title)
		title.MaxLines = 1
		sha := quiet(fmt.Sprintf("%.8s", c.SHA))
		sha.Face = widget.MonoFont
		row := widget.Row(sha, title, quiet(c.Author+" · "+day(c.At)))
		row.Grow(title, 1)
		row.Gap = theme.Fixed[float32](12)
		return padded(row, 3, 3)
	case k[0] == 't' && err == nil:
		return o.thread(a.Threads[i])
	}
	return widget.NewLabel("")
}

func (o *Overview) prose(quiet bool) kit.Prose {
	return kit.Prose{Open: o.Open, File: o.File, Colour: tsx.ForName, Quiet: quiet}
}

// said is the heading of the threads, with a way to begin one.
func (o *Overview) said() gunim.Node {
	words := widget.NewLabel("What was said")
	words.Face = widget.MediumFont
	if o.mr.Server == "" {
		return padded(words, 16, 2)
	}
	write := widget.NewLink("Write a comment")
	write.OnClick = func(u *gunim.UI) gunim.Intent {
		o.Comment(kit.Topic{Title: "Comment on the merge request", About: o.mr.Title}, u)
		return nil
	}
	row := widget.Row(words, write)
	row.Gap = theme.Fixed[float32](14)
	return padded(row, 16, 2)
}

func (o *Overview) thread(t model.Thread) gunim.Node {
	var parts []gunim.Node
	if t.Path != "" {
		name := path.Base(t.Path)
		if !t.Whole {
			name = fmt.Sprintf("%s:%d", name, t.Line+1)
		}
		l := widget.NewLink(name)
		l.OnClick = func(u *gunim.UI) gunim.Intent {
			o.Open(model.Spot{Path: t.Path, Old: t.Old, Line: t.Line}, u)
			return nil
		}
		words := ""
		switch {
		case t.Resolved:
			words = "resolved"
		case t.Head != o.mr.Head:
			words = "about an earlier version"
		}
		row := widget.Row(l, quiet(words))
		row.Gap = theme.Fixed[float32](10)
		parts = append(parts, row)
	}
	for _, n := range t.Notes {
		who := widget.NewLabel(n.Author)
		who.Face = widget.MediumFont
		row := widget.Row(who, quiet(day(n.At)))
		row.Gap = theme.Fixed[float32](10)
		parts = append(parts, row, kit.Markdown(n.Body, o.prose(t.Resolved)))
	}
	if t.ID != "" {
		l := widget.NewLink("Answer")
		l.OnClick = func(u *gunim.UI) gunim.Intent { o.Comment(reply(&t), u); return nil }
		row := widget.Row(l)
		parts = append(parts, row)
	}
	col := widget.Column(parts...)
	col.Gap, col.Cross = theme.Fixed[float32](4), widget.CrossStretch
	card := widget.NewBox(col)
	card.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 14, Top: 10, Bottom: 10})
	card.Fill, card.Edge, card.Sides = codeview.CardFill, widget.DividerInk, widget.EdgeTop|widget.EdgeRight|widget.EdgeBottom|widget.EdgeLeft
	return padded(card, 5, 5)
}

// day writes a time the way a reader wants it.
func day(t time.Time) string { return t.Local().Format("2 Jan 2006 15:04") }

func count(n int, of string) string {
	if n == 1 {
		return "1 " + of
	}
	return fmt.Sprintf("%d %ss", n, of)
}

// wide is how many letters of a conversation stand on a line in the diff.
const wide = 100

// SetThreads shows what was said about lines of the version on screen under those lines.
func (s *Diff) SetThreads(all []model.Thread, u *gunim.UI) {
	s.talk, s.whose = make([]talks, len(s.files)), make([][]*model.Thread, len(s.files))
	for i := range s.files {
		s.files[i].Talk = nil
	}
	for n, t := range all {
		at := s.file(model.Spot{Path: t.Path, Old: t.Old})
		if at < 0 || t.Path == "" || t.Head != s.change.MR.Head || t.Old && s.change.Since || len(t.Notes) == 0 {
			continue
		}
		f := &s.files[at]
		from := int32(len(f.Talk))
		l, where := line{!t.Old, t.Line}, fmt.Sprintf("On line %d", t.Line+1)
		if t.Whole {
			l, where = line{false, -1}, "On the whole file"
		}
		f.Talk = append(f.Talk, codeview.Said{Text: where, Quiet: true})
		for _, n := range t.Notes {
			f.Talk = append(f.Talk, codeview.Said{Who: n.Author, Text: day(n.At), Quiet: t.Resolved})
			for l := range strings.SplitSeq(kit.Plain(n.Body), "\n") {
				for _, l := range wrap(l, wide) {
					f.Talk = append(f.Talk, codeview.Said{Text: l, Quiet: t.Resolved})
				}
			}
		}
		f.Talk[len(f.Talk)-1].End = true
		for range len(f.Talk) - int(from) {
			s.whose[at] = append(s.whose[at], &all[n])
		}
		if s.talk[at] == nil {
			s.talk[at] = talks{}
		}
		s.talk[at][l] = append(s.talk[at][l], [2]int32{from, int32(len(f.Talk))})
	}
	s.Set(u)
}

// reply is what there is to say in a thread.
func reply(t *model.Thread) kit.Topic {
	last := t.Notes[len(t.Notes)-1]
	return kit.Topic{Title: "Answer " + last.Author + ", " + day(last.At), About: kit.Plain(last.Body), Closes: t.Closes, Closed: t.Resolved, Remark: model.Remark{Thread: t.ID}}
}

// wrap breaks a text into lines of up to n letters, between words where it can.
func wrap(text string, n int) (out []string) {
	line := ""
	for _, w := range strings.Fields(text) {
		for len([]rune(w)) > n {
			out, w = append(out, strings.TrimSpace(line+" "+string([]rune(w)[:n]))), string([]rune(w)[n:])
			line = ""
		}
		if line != "" && len([]rune(line))+1+len([]rune(w)) > n {
			out, line = append(out, line), ""
		}
		line = strings.TrimSpace(line + " " + w)
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
