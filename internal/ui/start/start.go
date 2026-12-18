// Package start is the screen that asks what to open, and the first time for a token and a folder.
package start

import (
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// State is what the screen shows.
type State struct {
	Address   string
	Folder    string
	NeedToken bool         // there is no token for the address's server yet, or it was turned down
	Working   kit.Progress // of what was asked for
	Error     string
	Change    bool // there is a list to go back to: this is to change the server, the token or the folder
}

// What the screen asks of the application.
type (
	// Open asks for a merge request to be opened. Token is empty when none was typed.
	Open struct{ Address, Token, Folder string }
	// Choose asks for a folder to be chosen.
	Choose struct{}
	// Back asks for the list of merge requests.
	Back struct{}
	// Tokens asks for GitLab's page where tokens are made.
	Tokens struct{ Address string }
)

// Screen asks what to open.
type Screen struct {
	kit.Page
	address, token, folder *widget.TextField
	ask                    *widget.Fold
	open, back             *widget.Button
	wrong                  *widget.Label
	shown                  State
}

// New makes the screen.
func New(s State) *Screen {
	c := &Screen{address: widget.NewTextField(), token: widget.NewTextField(), folder: widget.NewTextField(),
		open: widget.NewButton("Open"), back: widget.NewButton("Back"), wrong: widget.NewLabel("")}
	title := widget.NewLabel("Connect to GitLab")
	title.Size = widget.HeadingSize
	c.address.Placeholder = "https://gitlab.example.com or a merge request URL"
	c.address.SetText(s.Address, nil)
	c.folder.SetText(s.Folder, nil)
	c.token.Secret, c.token.EyeLabel, c.token.EyeHideLabel = true, "Show token", "Hide token"
	send := func(string, *gunim.UI) gunim.Intent { return c.ready() }
	c.address.OnCommit, c.token.OnCommit, c.folder.OnCommit = send, send, send
	c.open.Kind, c.open.OnClick = widget.ButtonPrimary, func(*gunim.UI) gunim.Intent { return c.ready() }
	c.back.OnClick = widget.Sends(Back{})
	buttons := widget.Row(c.open, kit.HelpButton(c.help))
	if s.Change {
		buttons = widget.Row(c.open, c.back, kit.HelpButton(c.help))
		c.token.Placeholder = "Leave empty to keep the current token"
	}

	browse := widget.NewIconButton(icon.FolderOpen, "Select folder…")
	browse.OnClick = widget.Sends(Choose{})
	folder := widget.Row(c.folder, browse)
	folder.Grow(c.folder, 1)
	tokens := widget.NewLink("Create one in GitLab")
	if s.Change {
		tokens.Text = "Create a new one in GitLab based on this one"
	}
	tokens.Icon, tokens.IconAfter = icon.ExternalLink, true
	tokens.OnClick = func(*gunim.UI) gunim.Intent { return Tokens{c.address.Text()} }
	c.ask = widget.NewFold(part("Token", c.token,
		"Create a fine-grained token in GitLab. For the projects you review, select Read for Project, Merge request, Commit, Event "+
			"and Work item, and Code: Download. For your user, select User: Read and Event: Read. To mark merge requests as reviewed, also "+
			"select Work item: Create, Update and Delete. To comment, select Merge request: Create and Update, and to approve, Merge request: Approve. For issue boards, select Label: Read and Member: Read. "+
			"granska shows what's missing after you paste the token. It's stored on this computer, encrypted on Windows.", tokens), s.NeedToken || s.Change)

	c.wrong.Color, c.wrong.Selectable = widget.FieldError, true

	all := gap(widget.Column(title, part("Address", c.address, "", nil), c.ask,
		part("Folder for project copies", folder, "granska clones projects here. Your own checkouts are never changed.", nil),
		buttons, c.wrong), 18)
	all.Cross, all.PartGaps = widget.CrossStretch, true
	middle := widget.NewBox(widget.NewSized(all, 620, 0))
	middle.Align = widget.AlignAt(0.5, 0.35)
	c.Page = kit.NewPage(middle)
	return c
}

func (s *Screen) help(u *gunim.UI) { s.Help(s, kit.Start, u) }

// KeyFirst implements [gunim.KeyFirst].
func (s *Screen) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	if e.Key == input.KeyF1 {
		s.help(u)
	}
	return e.Key == input.KeyF1
}

func gap(f *widget.Flex, px float32) *widget.Flex {
	f.Gap, f.Cross = theme.Fixed(px), widget.CrossStretch
	return f
}

// part is a field under its name, with some words and a link under it.
func part(name string, field gunim.Node, words string, link gunim.Node) gunim.Node {
	head := widget.NewLabel(name)
	head.Face = widget.MediumFont
	col := gap(widget.Column(head, field), 6)
	if words != "" {
		w := widget.NewLabel(words)
		w.Color = widget.Placeholder
		col = gap(widget.Column(head, field, w), 6)
		if link != nil {
			col = gap(widget.Column(head, field, w, link), 6)
			col.Align(link, widget.CrossStart)
		}
	}
	return col
}

func (s *Screen) ready() gunim.Intent {
	if s.shown.Working != (kit.Progress{}) || s.address.Text() == "" {
		return nil
	}
	return Open{s.address.Text(), s.token.Text(), s.folder.Text()}
}

// Set shows another state. What the user is typing stays, unless the application has something else to show there.
func (s *Screen) Set(now State, u *gunim.UI) {
	if now.Address != s.shown.Address {
		s.address.SetText(now.Address, u)
	}
	if now.Folder != s.shown.Folder {
		s.folder.SetText(now.Folder, u)
	}
	s.ask.SetOpen(now.NeedToken || now.Change, u)
	s.Wait(s, now.Working, u)
	s.wrong.Text = now.Error
	s.open.Disabled = now.Working != (kit.Progress{})
	if now.NeedToken && !s.shown.NeedToken && now.Address != "" {
		u.FocusFirstLaidOut(s.token)
	}
	s.shown = now
	u.Invalidate()
}

// Register makes the screen known to a window under the name start.
func Register(w *gunim.Window) {
	gunim.RegisterView(w, "start", New, func(s *Screen, now State, u *gunim.UI) {
		if s.shown == (State{}) {
			u.SetTitle("granska")
			if !now.NeedToken || now.Address == "" {
				u.FocusFirstLaidOut(s.address)
			}
		}
		s.Set(now, u)
	})
}
