package code

import (
	"path"
	"strings"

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
	from string // the pane of the file shown
	name *widget.Label
	view *markdown.View
}

// NewPreview makes an empty preview.
func NewPreview() *Preview {
	p := &Preview{name: label("Press m in a Markdown file to see it here as it reads", true), view: markdown.New("")}
	p.name.MaxLines = 2
	p.view.OnLink = func(url string) gunim.Intent {
		if strings.Contains(url, "://") {
			return kit.Link{URL: url} // the file is somebody else's, so the user is asked first
		}
		return nil
	}
	body := widget.NewBox(p.view)
	body.Padding = theme.Fixed(geom.Insets{Left: 18, Right: 18, Top: 10, Bottom: 18})
	top := widget.NewBox(p.name)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	p.Pane = kit.NewPane(widget.NewScroll(body), top, func(input.KeyPress, *gunim.UI) bool { return false })
	return p
}

// From is the pane of the file shown, or "".
func (p *Preview) From() string { return p.from }

// Set shows a file of a pane.
func (p *Preview) Set(from, name, text string, u *gunim.UI) {
	if p.from == from && p.view.Text() == text {
		return
	}
	p.from, p.name.Text = from, name
	p.view.SetText(text)
	u.Invalidate()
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
