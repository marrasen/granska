package kit

import (
	"fmt"
	"strings"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Topic is what the user is about to comment on.
type Topic struct {
	Title  string
	About  string // what it is about: some code, or what somebody said
	Code   bool   // About is code
	Remark model.Remark
	Closes bool // there is a thread to resolve, or to open again
	Closed bool // it is resolved
}

// key tells a topic from the others. A draft is kept by it.
func (t Topic) key() string {
	if t.Remark.On != nil {
		return fmt.Sprint(*t.Remark.On)
	}
	return t.Remark.Thread
}

// Say asks for the words to be written in GitLab. It is answered with [Said], with the same Key.
type Say struct {
	Key string
	model.Remark
}

// Said tells how that went. Where it Failed the words stay in the dialog, unless they got there all the same.
type Said struct {
	Key    string
	Failed string
	There  bool
}

// Draft says what is written and not sent yet, to have it again when the change is next shown.
type Draft struct{ Key, Text string }

// composing is the dialog where a comment is written.
type composing struct {
	topic  Topic
	box    *widget.Dialog // or nil
	words  *widget.TextArea
	closed *widget.Checkbox
	wrong  *widget.Label
	failed *widget.Fold
	doing  *Doing
	drafts map[string]string // what was written and not sent
	going  map[string]string // what is on its way
}

// form is the dialog's body. Ctrl+Enter in it sends.
type form struct {
	*widget.Flex
	send func(u *gunim.UI)
}

// KeyFirst implements [gunim.KeyFirst].
func (f *form) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	sends := (e.Key == input.KeyEnter || e.Key == input.KeyKPEnter) && (e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModSuper))
	if sends && !e.Repeat {
		f.send(u)
	}
	return sends
}

// Compose has the user write about a topic, in a dialog over on, which is the page as it is in the window.
func (g *Page) Compose(on gunim.Node, t Topic, u *gunim.UI) {
	c := &g.say
	if c.box != nil {
		return
	}
	if c.drafts == nil {
		c.drafts = map[string]string{}
	}
	c.topic, c.box, c.words = t, widget.NewDialog(t.Title), widget.NewTextArea()
	c.words.Rows, c.words.MaxRows, c.words.Placeholder = 5, 14, "Write here. Markdown is supported"
	c.words.SetText(c.drafts[t.key()], nil)
	c.words.OnChange = func(text string, _ *gunim.UI) gunim.Intent { c.drafts[t.key()] = text; return Draft{t.key(), text} }

	about := widget.NewLabel(t.About)
	about.MaxLines, about.Color = 8, widget.Placeholder
	if t.Code {
		about.Face = widget.MonoFont
	}
	c.closed = widget.NewCheckbox("Resolved")
	c.closed.SetChecked(t.Closed, nil)
	c.wrong = widget.NewLabel("")
	c.wrong.Color, c.wrong.Selectable = widget.FieldError, true
	c.failed, c.doing = widget.NewFold(c.wrong, false), NewDoing(false)
	parts := []gunim.Node{about, c.words}
	if t.Closes {
		parts = append(parts, c.closed)
	}
	all := widget.Column(append(parts, c.failed, c.doing)...)
	all.Cross, all.Gap, all.PartGaps = widget.CrossStretch, theme.Fixed[float32](10), true

	c.box.Body, c.box.Width, c.box.StayOpen, c.box.GrowDown = &form{all, func(u *gunim.UI) {
		if in := c.send(u); in != nil {
			u.Send(on, in)
		}
	}}, 660, true, true
	c.box.SetButtons("Send", "Cancel")
	_, going := c.going[t.key()]
	c.busy(going, nil)
	c.box.OnAccept = c.send
	c.box.OnDismiss = func(*gunim.UI) gunim.Intent { c.box = nil; return nil }
	u.Insert(on, c.box)
	u.FocusFirstLaidOut(c.words)
}

func (c *composing) busy(on bool, u *gunim.UI) {
	words := ""
	if on {
		words = "Posting to GitLab"
	}
	c.box.OK().Disabled = on
	c.doing.Set(words, u)
}

// send is what to ask of the application, or nil while it is busy with that or has nothing to send.
func (c *composing) send(u *gunim.UI) gunim.Intent {
	r := c.topic.Remark
	r.Body = strings.TrimSpace(c.words.Text())
	if on := c.closed.Checked(); c.topic.Closes && on != c.topic.Closed {
		r.Resolve = &on
	}
	if c.box == nil || c.box.OK().Disabled || r.Body == "" && r.Resolve == nil {
		return nil
	}
	if c.going == nil {
		c.going = map[string]string{}
	}
	c.going[c.topic.key()] = r.Body
	c.busy(true, u)
	c.failed.SetOpen(false, u)
	return Say{c.topic.key(), r}
}

// Drafts gives the page what was written before and not sent, and what is on its way.
func (g *Page) Drafts(all, going map[string]string) { g.say.drafts, g.say.going = all, going }

// Said tells the dialog how it went. It closes unless the words are still to be sent. The answer is false if there is no
// dialog about them any more.
func (g *Page) Said(s Said, u *gunim.UI) bool {
	c := &g.say
	newer := strings.TrimSpace(c.drafts[s.Key]) != c.going[s.Key] // written while the others were on their way
	delete(c.going, s.Key)
	if s.There && !newer {
		delete(c.drafts, s.Key)
	}
	if c.box == nil || c.topic.key() != s.Key {
		return false
	}
	c.busy(false, u)
	if (s.Failed == "" || s.There) && newer {
		return true
	}
	if s.Failed == "" || s.There {
		c.box.Close(u)
		c.box = nil
		return true
	}
	c.wrong.Text = s.Failed
	c.failed.SetOpen(true, u)
	u.Invalidate()
	return true
}
