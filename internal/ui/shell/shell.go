// Package shell is the window while a change is open: its panes, in tabs that the user arranges as they like.
package shell

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/code"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/project"
	"github.com/marrasen/granska/internal/ui/review"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"
)

// What the shell asks of the application, besides what its panes do.
type (
	// Leave asks for the start screen.
	Leave struct{}
	// Browse asks for the merge request's page in the browser.
	Browse struct{}
	// Mark says in GitLab that the user has reviewed the version on screen, and Unmark takes that back.
	Mark   struct{ Tested bool }
	Unmark struct{}
	// Approve approves the version on screen in GitLab, or takes that back.
	Approve struct{ On bool }
	// Since asks for only what changed after the review, or for the whole change again.
	Since struct{ On bool }
	// Renew asks for the newest version.
	Renew struct{}
	// Reading says where in the diff the user is, and how many of its files they have viewed.
	Reading struct {
		At            model.Spot
		Viewed, Files int
	}
	// Arranged says how the panes stand now, to have them so the next time.
	Arranged struct{ Layout []byte }
)

// State is what the shell opens with.
type State struct {
	Change review.Change
	Layout []byte     // as Arranged gave it, or nothing
	Mine   bool       // whether the layout is of this change, so that its files are wanted too
	At     model.Spot // where in the diff to start, or nothing
	Split  bool       // the diff's two sides stand beside each other
	Chat   ask.State
	Drafts map[string]string // the comments begun before, as [kit.Draft] told of them
	Going  map[string]string // those on their way to GitLab
	Standing
}

// Standing is how the merge request stands with the user.
type Standing struct {
	Reviewed bool // they have reviewed the version on screen
	Tested   bool // and tried it
	Changed  bool // they have reviewed an earlier one
	Newer    bool // there is a newer one
	Busy     bool // the mark is being changed
}

// Goto shows a spot in a tab of its file.
type Goto struct{ At model.Spot }

// The panes that aren't a file's, by the names the layout knows them by.
const (
	diffPane    = "change"
	listPane    = "files"
	projectPane = "project"
	usesPane    = "uses"
	searchPane  = "search"
	aboutPane   = "about"
	askPane     = "ask"
	historyPane = "history"
	previewPane = "preview"
)

// paneOf names the pane of a spot's file: each file has one as it is now, and one as it was before the change.
func paneOf(at model.Spot) string {
	switch {
	case at.Outside:
		return "lib " + at.Path
	case at.Old:
		return "was " + at.Path
	}
	return "file " + at.Path
}

// fileOf is the file that a pane shows, and false if it shows none.
func fileOf(pane string) (at model.Spot, ok bool) {
	kind, name, ok := strings.Cut(pane, " ")
	return model.Spot{Path: name, Outside: kind == "lib", Old: kind == "was"}, ok && name != ""
}

// reads reports whether a pane is one to read code in.
func reads(pane string) bool { return pane == diffPane || strings.Contains(pane, " ") }

// Shell holds the panes.
//
// Its keys are in [kit.Key]'s list, as are those of its panes.
type Shell struct {
	kit.Page
	change review.Change
	layout dock.Layout
	dock   *dock.Dock
	sent   string

	diff  *review.Diff
	about *review.Overview
	chat  *ask.Pane
	stand stand
	still func() // stops the wait for the reader to stay in a place
	tree  *project.Pane
	uses  *code.Uses
	found *code.Uses
	steps *code.Uses // the list that j and k go through: the one filled last
	story *code.Commits
	md    *code.Preview // a Markdown file as it reads
	files map[string]*code.Pane
	homes map[string]home // where panes put away stood
	trail Trail

	last string  // the pane read in last
	way  []place // read before and after the place at hand
	at   int     // the place at hand in way, or -1

	busy          *kit.Doing
	back, forward *widget.IconButton
	toasts        *widget.Toasts
	palette       *widget.Palette
	names         *code.Finder
}

// New makes the shell.
func New(st State) *Shell {
	s := &Shell{change: st.Change, dock: dock.NewDock(0), files: map[string]*code.Pane{}, homes: map[string]home{}, last: diffPane, at: -1,
		busy: kit.NewDoing(false), toasts: widget.NewToasts(), palette: widget.NewPalette()}
	s.palette.Placeholder = "Go to file"

	s.diff = review.New(diffPane, st.Change)
	s.diff.SetSplit(st.Split, nil)
	s.diff.Tell = s.tell
	s.diff.Front = func(u *gunim.UI) { s.show(diffPane, nil, u) }
	s.diff.Pick = func(goThere func(), u *gunim.UI) { s.going(diffPane, goThere, nil, u) }
	s.diff.Open = func(at model.Spot, u *gunim.UI) { s.jump(paneOf(at), &at, u) }
	s.diff.Moved, s.still = s.moved, func() {}
	s.diff.Over = func(u *gunim.UI) {
		t := kit.Told{Title: "All files viewed", Kind: widget.ToastSuccess}
		if st.Change.MR.Server != "" && !s.stand.now.Reviewed {
			t.Button, t.Do = "Mark as reviewed", Mark{s.stand.tested.Checked()}
		}
		s.tell(t, u)
	}
	there := func(at model.Spot, u *gunim.UI) { s.jump(paneOf(at), &at, u) }
	inDiff := func(at model.Spot, u *gunim.UI) {
		if s.diff.Holds(at) {
			s.jump(diffPane, &at, u)
			return
		}
		there(at, u)
	}
	s.about, s.chat = review.NewOverview(st.Change.MR), ask.New(st.Chat)
	s.about.Open, s.chat.Open = inDiff, inDiff
	s.diff.Question, s.chat.Tell = s.ask, s.tell
	write := func(t kit.Topic, u *gunim.UI) { s.Compose(s, t, u) }
	s.diff.Comment, s.about.Comment = write, write
	touched := map[string]byte{}
	for _, f := range st.Change.Files {
		if f.Status != 'D' {
			touched[f.New] = f.Status
		}
	}
	s.tree = project.New(touched)
	s.tree.OnPick = func(path string, u *gunim.UI) { s.jump(paneOf(model.Spot{Path: path}), nil, u) }
	s.about.File, s.chat.Find = s.tree.Find, s.tree.Find
	s.uses, s.found, s.names = code.NewUses(), code.NewSearch(), code.NewFinder()
	s.steps = s.uses
	s.uses.OnPick, s.found.OnPick, s.names.OnPick = there, there, there
	s.story = code.NewCommits()
	s.md = code.NewPreview()
	s.md.Follow = s.link
	s.story.Tell = s.tell

	s.dock.Content, s.dock.Face, s.dock.OnChange = s.pane, s.face, s.changed
	s.dock.Keys, s.dock.Maximize, s.dock.TabMenu, s.dock.CloseKey = true, true, true, "Ctrl+W"
	s.layout = arranged(st)
	s.trail.Note(&s.layout)
	s.dock.SetLayout(s.layout, nil)

	ground := widget.NewBox(s.dock)
	ground.Padding = theme.Fixed(geom.Insets{Left: 6, Right: 6, Top: 6, Bottom: 6})
	over := widget.NewOverlay(ground)
	over.Add(s.toasts, widget.AtBottomRight, geom.Pt(-16, -16))
	all := widget.Column(s.header(), over)
	s.stand.set(st.Standing, nil)
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	all.Grow(over, 1)
	s.Page = kit.NewPage(all)
	s.Drafts(st.Drafts, st.Going)
	return s
}

func (s *Shell) header() gunim.Node {
	mr := s.change.MR
	button := func(ic *icon.Icon, tip string, do func(u *gunim.UI) gunim.Intent) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, do
		return b
	}
	toggles := func(pane string) func(u *gunim.UI) gunim.Intent {
		return func(u *gunim.UI) gunim.Intent { s.toggle(pane, s.layout.Shows(pane), u); return nil }
	}
	s.back = button(icon.ArrowLeft, kit.KeyBack.Tip(), func(u *gunim.UI) gunim.Intent { s.step(false, u); return nil })
	s.forward = button(icon.ArrowRight, kit.KeyForward.Tip(), func(u *gunim.UI) gunim.Intent { s.step(true, u); return nil })
	s.arrows()
	title := widget.NewLabel(mr.Title)
	title.Face, title.MaxLines = widget.MediumFont, 1
	about := widget.NewLabel(fmt.Sprintf("%.12s to %.12s in %s", mr.Base, mr.Head, mr.Project))
	about.Color, about.MaxLines = widget.Placeholder, 1
	if mr.URL != "" {
		title.Text = fmt.Sprintf("!%d  %s", mr.IID, mr.Title)
		about.Text = fmt.Sprintf("%s  ·  %s  ·  %s  →  %s  ·  %s", mr.State, mr.Author, mr.Source, mr.Target, mr.Project)
	}
	words := widget.Column(title, about)
	words.Gap = theme.Fixed[float32](2)
	tools := widget.Row(s.diff.Sides, button(icon.ScrollText, kit.KeyAbout.Tip(), toggles(aboutPane)), button(icon.FolderTree, kit.KeyProject.Tip(), toggles(projectPane)),
		button(icon.GitCompare, kit.KeyChanged.Tip(), toggles(listPane)),
		button(icon.Search, kit.KeyFile.Tip(), func(u *gunim.UI) gunim.Intent { s.find(u); return nil }),
		button(icon.TextSearch, kit.KeyFind.Tip(), func(u *gunim.UI) gunim.Intent { s.search(u); return nil }),
		button(icon.MessageSquare, kit.KeyChat.Tip(), toggles(askPane)))
	if mr.URL != "" {
		tools = widget.Row(tools, button(icon.ExternalLink, "Open in GitLab", widget.Sends(Browse{})))
	}
	tools = widget.Row(tools, kit.HelpButton(s.help))
	tools.Gap = theme.Fixed[float32](2)
	ways := widget.Row(button(icon.House, "Back to the merge request list", func(u *gunim.UI) gunim.Intent { s.still(); u.Send(s, s.place()); return Leave{} }), s.back, s.forward)
	ways.Gap = theme.Fixed[float32](2)
	row := widget.Row(ways, words, s.busy, s.diff.Viewed, tools)
	if mr.Server != "" {
		row = widget.Row(ways, words, s.busy, s.diff.Viewed, s.marks(), tools)
	}
	row.Grow(words, 1)
	row.Gap = theme.Fixed[float32](12)
	box := widget.NewBox(row)
	box.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 12, Top: 8, Bottom: 8})
	box.Fill, box.Edge, box.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom
	return box
}

func (s *Shell) tell(t kit.Told, u *gunim.UI) { kit.Tell(s.toasts, t, u) }

// pane is the node of a pane. Those of files are made as they are asked for.
func (s *Shell) pane(id string) gunim.Node {
	switch id {
	case diffPane:
		return s.diff.Pane
	case listPane:
		return s.diff.List
	case projectPane:
		return s.tree
	case usesPane:
		return s.uses
	case historyPane:
		return s.story
	case previewPane:
		return s.md
	case searchPane:
		return s.found
	case aboutPane:
		return s.about
	case askPane:
		return s.chat
	}
	return s.file(id)
}

func (s *Shell) file(id string) *code.Pane {
	p := s.files[id]
	if at, ok := fileOf(id); ok && p == nil {
		p = code.NewPane(id, at)
		p.Question, p.Comment = s.ask, func(at model.Spot, last int, u *gunim.UI) {
			if !s.diff.Holds(at) {
				s.tell(kit.Told{Title: "This file isn't part of the change, so you can't comment on it", Kind: widget.ToastInfo}, u)
				return
			}
			s.diff.CommentOn(at, last, u)
		}
		p.Tell, p.Step = s.tell, func(forward bool, u *gunim.UI) { s.steps.Step(forward, u) }
		p.Preview = func(u *gunim.UI) { s.preview(id, u) }
		p.Other = func(at model.Spot, u *gunim.UI) {
			if !s.diff.Holds(at) {
				s.tell(kit.Told{Title: "This file isn't part of the change", Kind: widget.ToastInfo}, u)
				return
			}
			s.jump(diffPane, &at, u)
		}
		s.files[id] = p
	}
	return p
}

// face is how a pane's tab looks.
func (s *Shell) face(n *dock.Node) dock.Face {
	switch n.ID {
	case diffPane:
		return dock.Face{Title: "Diff", Icon: icon.FileDiff, IconInk: &kit.Blue}
	case listPane:
		return dock.Face{Title: "Changed files", Icon: icon.GitCompare, IconInk: &kit.Amber, Closable: true}
	case projectPane:
		return dock.Face{Title: "Project", Icon: icon.FolderTree, IconInk: &kit.Amber, Closable: true}
	case usesPane:
		return dock.Face{Title: "Usages", Icon: icon.ListTree, IconInk: &kit.Violet, Closable: true}
	}
	switch n.ID {
	case searchPane:
		return dock.Face{Title: "Search", Icon: icon.TextSearch, IconInk: &kit.Blue, Closable: true}
	case aboutPane:
		return dock.Face{Title: "Overview", Icon: icon.ScrollText, IconInk: &kit.Teal, Closable: true}
	case askPane:
		return dock.Face{Title: "Ask", Icon: icon.MessageSquare, IconInk: &kit.Pink, Closable: true}
	case historyPane:
		return dock.Face{Title: "History", Icon: icon.History, IconInk: &kit.Teal, Closable: true}
	case previewPane:
		return dock.Face{Title: "Preview", Icon: icon.BookOpen, IconInk: &kit.Green, Closable: true}
	}
	at, _ := fileOf(n.ID)
	name := code.Name(at)
	ink := kit.FileInk(name)
	f := dock.Face{Title: path.Base(name), Icon: kit.FileIcon(name), IconInk: &ink, Closable: true}
	for _, other := range s.layout.Items() { // as much of the folders as tells two of one name apart
		if o, ok := fileOf(other); ok && o.Path != at.Path {
			if more := apart(name, code.Name(o)); len(more) > len(f.More) {
				f.More = more
			}
		}
	}
	switch {
	case at.Outside:
		f.Icon = icon.Library
	case at.Old:
		f.More = strings.TrimSpace(f.More + " before")
	}
	return f
}

// apart is the end of a file's folder that tells it from another file of the same name, or "" if that has another name.
func apart(name, other string) string {
	if path.Base(name) != path.Base(other) {
		return ""
	}
	dir := strings.Split(path.Dir(name), "/")
	for i := len(dir) - 1; i >= 0; i-- {
		if end := strings.Join(dir[i:], "/"); !strings.HasSuffix("/"+path.Dir(other), "/"+end) {
			return end
		}
	}
	return path.Dir(name)
}

// find opens the list of files to go to one by its name.
func (s *Shell) find(u *gunim.UI) {
	at, _ := u.Bounds(s)
	s.palette.Open(s, geom.Rc(0, 90, at.Size().W, 0), u)
}

// search shows the search, ready to type in.
func (s *Shell) search(u *gunim.UI) { s.show(searchPane, nil, u) }

// ask has the user ask about some lines, or about the change as a whole.
func (s *Shell) ask(about *model.Quote, u *gunim.UI) {
	s.chat.Quote(about, u)
	s.show(askPane, nil, u)
}

// list takes the project's files.
func (s *Shell) list(f project.Files, u *gunim.UI) {
	s.tree.Set(f, u)
	s.about.Renew(u)
	s.reveal(u)
	names := make([]string, 0, len(f.List))
	for _, c := range s.change.Files { // the changed ones first, as they are the likeliest
		if c.Status != 'D' {
			names = append(names, c.New)
		}
	}
	first := map[string]bool{}
	for _, n := range names {
		first[n] = true
	}
	for _, n := range s.tree.Names() {
		if !first[n] {
			names = append(names, n)
		}
	}
	items := make([]widget.PaletteItem, len(names))
	for i, n := range names {
		items[i] = widget.PaletteItem{Title: path.Base(n), Also: []string{n}, Icon: kit.FileIcon(n), Detail: strings.TrimPrefix(path.Dir(n), "."), Key: widget.Key(n)}
		if i < len(first) {
			items[i].Hint = "changed"
		}
	}
	s.palette.Items = items
	s.palette.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		s.jump(paneOf(model.Spot{Path: names[i]}), nil, u)
		return nil
	}
}

// keys are the shell's own. Panes leave them alone, and it leaves theirs.
func (s *Shell) keys(e input.KeyPress, u *gunim.UI) bool {
	ctrl, alt := e.Mods.Has(input.ModControl), e.Mods.Has(input.ModAlt)
	panel := map[input.Key]string{input.Key1: projectPane, input.Key2: listPane, input.Key3: usesPane, input.Key4: searchPane, input.Key5: aboutPane, input.Key6: askPane}[e.Key]
	switch {
	case ctrl && alt: // AltGr types letters
		return false
	case alt && (e.Key == input.KeyLeft || e.Key == input.KeyRight):
		s.step(e.Key == input.KeyRight, u)
	case alt && panel != "":
		s.toggle(panel, s.dock.Active() == panel, u)
	case e.Key == input.KeyF1:
		s.help(u)
	case ctrl && e.Key == input.KeyP:
		s.find(u)
	case ctrl && e.Key == input.KeyT:
		at, _ := u.Bounds(s)
		s.names.Open(s, geom.Rc(0, 90, at.Size().W, 0), u)
	case ctrl && e.Key == input.KeyF && e.Mods.Has(input.ModShift):
		s.search(u)
	case ctrl && (e.Key == input.KeyW || e.Key == input.KeyF4):
		s.close(s.dock.Active(), u)
	case !ctrl && !alt && e.Key == input.KeyS && reads(s.dock.Active()) && !u.FocusTakesText():
		s.beside(s.dock.Active(), u)
	default:
		return false
	}
	return true
}

// KeyFirst implements [gunim.KeyFirst].
func (s *Shell) KeyFirst(e input.KeyPress, u *gunim.UI) bool { return s.keys(e, u) }

// CatchKey implements [gunim.KeyCatcher], for when nothing has the keyboard.
func (s *Shell) CatchKey(e input.Event, u *gunim.UI) bool {
	k, ok := e.(input.KeyPress)
	return ok && s.keys(k, u) || s.Handle(e, u)
}

func (s *Shell) help(u *gunim.UI) { s.Help(s, kit.Review, u) }

// Handle implements [gunim.Handler]: a mouse's side buttons, and what is typed where nothing takes it.
func (s *Shell) Handle(e input.Event, u *gunim.UI) bool {
	if kit.Types(e) == "?" {
		s.help(u)
		return true
	}
	h, ok := e.(input.HistoryStep)
	if ok {
		s.step(h.Forward, u)
	}
	return ok
}

// Overhear implements [gunim.Overhearer]: before each press it notes which pane was read in until now.
func (s *Shell) Overhear(e input.Event, _ *gunim.UI) {
	switch e.(type) {
	case input.PointerDown, input.KeyPress:
		s.note()
	}
}

// Register makes the shell known to a window under the name shell.
func Register(w *gunim.Window) {
	const name = "shell"
	gunim.RegisterView(w, name, New, func(s *Shell, st State, u *gunim.UI) {
		mr := s.change.MR
		if mr.URL != "" {
			mr.Title = fmt.Sprintf("!%d %s", mr.IID, mr.Title)
		}
		u.SetTitle(mr.Title)
		s.arrange(u)
		s.focus(diffPane, u)
		if st.At.Path != "" {
			s.show(diffPane, &st.At, u)
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, c ask.State, u *gunim.UI) { s.chat.Set(c.View, u) })
	gunim.RegisterPatch(w, name, func(s *Shell, _ ask.Which, u *gunim.UI) { s.chat.Which(u) })
	gunim.RegisterPatch(w, name, func(s *Shell, a ask.Again, u *gunim.UI) { s.chat.Again(a, u) })
	gunim.RegisterPatch(w, name, func(s *Shell, st Standing, u *gunim.UI) { s.stand.set(st, u) })
	gunim.RegisterPatch(w, name, func(s *Shell, a review.About, u *gunim.UI) {
		s.about.Set(a, u)
		s.stand.setApproval(a.Approval, u)
		s.diff.SetThreads(a.Threads, u)
	})
	gunim.RegisterPatch(w, name, func(s *Shell, g Goto, u *gunim.UI) { s.jump(paneOf(g.At), &g.At, u) })
	gunim.RegisterPatch(w, name, func(s *Shell, l code.Listed, u *gunim.UI) {
		if s.steps = s.uses; l.Found() {
			s.steps = s.found
			s.found.Set(l.Uses, u)
			return
		}
		s.uses.Set(l.Uses, u)
		s.show(usesPane, nil, u)
	})
	gunim.RegisterPatch(w, name, func(s *Shell, h code.Historied, u *gunim.UI) {
		s.story.Set(h, u)
		s.show(historyPane, nil, u)
	})
	gunim.RegisterPatch(w, name, func(s *Shell, b code.Blamed, u *gunim.UI) {
		if p := s.files[b.In]; p != nil {
			p.SetBlame(b, u)
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, l code.Loaded, u *gunim.UI) {
		if p := s.files[l.In]; p != nil {
			p.Set(l, u)
			if l.In == s.last {
				s.follow(l.In, u)
			}
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, k code.Peeked, u *gunim.UI) {
		show := k.Show(func(at model.Spot, u *gunim.UI) { s.jump(paneOf(at), &at, u) })
		if p := s.files[k.In]; p != nil {
			p.Peek(k.From, show, u)
		} else if k.In == diffPane {
			s.diff.Peek(k.From, show, u)
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, a code.About, u *gunim.UI) {
		if p := s.files[a.In]; p != nil {
			p.About(a, u)
		} else if a.In == diffPane {
			s.diff.About(a.At, a.Code, a.Doc, a.Colours, u)
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, c review.Coloured, u *gunim.UI) { s.diff.SetColours(c, u) })
	gunim.RegisterPatch(w, name, (*Shell).list)
	gunim.RegisterPatch(w, name, func(s *Shell, n code.Names, u *gunim.UI) { s.names.Set(n, u) })
	gunim.RegisterPatch(w, name, (*Shell).tell)
	gunim.RegisterPatch(w, name, func(s *Shell, d kit.Said, u *gunim.UI) {
		if !s.Said(d, u) && d.Failed != "" && !d.There {
			s.tell(kit.Told{Title: "Couldn't post the comment", Body: d.Failed + ". Your text is kept as a draft for these lines.", Kind: widget.ToastError}, u)
		}
	})
	gunim.RegisterPatch(w, name, func(s *Shell, b kit.Busy, u *gunim.UI) { s.busy.Set(b.Words, u) })
	gunim.RegisterPatch(w, name, func(s *Shell, p kit.Progress, u *gunim.UI) { s.Wait(s, p, u) })
}

// marshal is the layout as the application keeps it.
func marshal(l dock.Layout) string {
	b, _ := json.Marshal(l) // plain data, so it can't fail
	return string(b)
}
