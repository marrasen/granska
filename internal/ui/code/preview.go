package code

import (
	"path"
	"strings"

	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/markdown"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Preview shows a Markdown file as it reads.
type Preview struct {
	*kit.Pane
	// Follow goes where a link leads that isn't to the web, nor to a heading of the file shown.
	Follow func(link string, u *gunim.UI)

	from   string // the pane of the file shown
	name   *widget.Label
	view   *markdown.View
	scroll *widget.Scroll
	u      *gunim.UI
	left   map[string]float32 // how far each pane's file was scrolled when another came
	goal   struct{ pane, heading string }
}

// NewPreview makes an empty preview.
func NewPreview() *Preview {
	p := &Preview{name: label("Press m in a Markdown file to preview it here", true), view: markdown.New(""), left: map[string]float32{}}
	p.name.MaxLines = 2
	p.view.Density, p.view.Highlight = markdown.Document, tsx.ForLang
	p.view.OnLink = func(url string) gunim.Intent {
		if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
			return kit.Link{URL: url} // the file is somebody else's, so the user is asked first
		}
		p.Follow(url, p.u)
		return nil
	}
	middle := widget.Column(widget.NewSized(p.view, 860, 0)) // wider lines are hard to read
	middle.Cross = widget.CrossCenter
	body := widget.NewBox(middle)
	body.Padding = theme.Fixed(geom.Insets{Left: 28, Right: 28, Top: 16, Bottom: 40})
	top := widget.NewBox(p.name)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	p.scroll = widget.NewScroll(body)
	p.Pane = kit.NewPane(p.scroll, top, func(input.KeyPress, *gunim.UI) bool { return false })
	return p
}

// From is the pane of the file shown, or "".
func (p *Preview) From() string { return p.from }

// Set shows a file of a pane.
func (p *Preview) Set(from, name, text string, u *gunim.UI) {
	if p.from == from && p.view.Text() == text {
		return
	}
	if p.u = u; p.from != from {
		p.left[p.from] = p.scroll.Offset()
		p.scroll.JumpTo(p.left[from])
	}
	p.from, p.name.Text = from, name
	p.view.SetText(text)
	if p.goal.pane == from {
		p.view.ShowHeading(p.goal.heading, u)
	}
	p.goal.pane = ""
	u.Invalidate()
}

// Show goes to a heading of a pane's file, by its name in a link, now or when the file comes. It reports false if the file
// is the one shown and has no such heading.
func (p *Preview) Show(pane, heading string, u *gunim.UI) bool {
	if pane == p.from {
		return p.view.ShowHeading(heading, u)
	}
	p.goal.pane, p.goal.heading = pane, heading
	return true
}

// IsMarkdown reports whether a file's name says that it is Markdown.
func IsMarkdown(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// Markdown is the text of the file in the pane, if it is Markdown.
func (p *Pane) Markdown() (name, text string, ok bool) {
	if p.file == nil || !IsMarkdown(p.file.At.Path) {
		return "", "", false
	}
	return Name(p.file.At), p.file.Text, true
}
