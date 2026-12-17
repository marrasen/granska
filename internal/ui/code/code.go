// Package code is the screen that shows any file of the project or its libraries, and where a name is used.
package code

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/reference"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// What the screen asks of the application, beside what every screen with code does.
type (
	// Back asks for where the reader was before.
	Back struct{}
	// Leave asks for the change, however far away it is.
	Leave struct{}
	// Show asks for one of the usages listed.
	Show struct{ Use int }
	// About answers [kit.Rest] about a spot.
	About struct {
		At        model.Spot
		Code, Doc string
		Colours   *codeview.Colours
	}
)

// Page is what the screen shows.
type Page struct {
	browse.State
	Colours *codeview.Colours
}

// Screen shows one file, and beside it the usages of a name when those were asked for.
//
// Keys: Escape, Backspace and Alt+Left go back, Enter follows the name the keys are on, as a click with Ctrl held does, u
// lists where it is used, j and k go to the next and the previous usage, y copies a reference, and Ctrl+F finds.
type Screen struct {
	kit.Page
	page Page
	shut map[string]bool // files shut in the list

	view   *codeview.View
	find   *codeview.Finder
	tree   *widget.Tree
	split  *widget.Split
	title  *widget.Label
	trail  *widget.Label
	busy   *widget.Label
	count  *widget.Label
	short  *widget.Label // says that the list may lack some
	toasts *widget.Toasts
	new    bool
}

func label(words string, quiet bool) *widget.Label {
	l := widget.NewLabel(words)
	if l.MaxLines = 1; quiet {
		l.Color = widget.Placeholder
	}
	return l
}

// New makes the screen.
func New(Page) *Screen {
	s := &Screen{view: codeview.New(), tree: widget.NewTree(), toasts: widget.NewToasts(), new: true,
		title: label("", false), trail: label("", true), busy: label("", true), count: label("", false), short: label("", true)}
	s.title.Face, s.count.Face = widget.MediumFont, widget.MediumFont
	s.short.MaxLines = 3
	s.find = codeview.NewFinder(s.view)
	s.tree.Item, s.tree.OnActivate = s.item, s.pick
	s.view.OnName = func(at codeview.Pos, u *gunim.UI) gunim.Intent {
		return s.named(at, u, func(m model.Spot, name string) gunim.Intent { return kit.Follow{At: m, Name: name} })
	}
	s.view.OnRest = func(at codeview.Pos, _ *gunim.UI) gunim.Intent {
		m, _, ok := s.spot(at)
		if !ok {
			return nil
		}
		return kit.Rest{At: m}
	}

	back := widget.NewIconButton(icon.ArrowLeft, "Back")
	back.KeepFocus = true
	back.OnClick = widget.Sends(Back{})
	words := widget.Column(s.title, s.trail)
	words.Gap = theme.Fixed[float32](2)
	home := widget.NewButton("Back to the change")
	home.KeepFocus = true
	home.OnClick = widget.Sends(Leave{})
	row := widget.Row(back, words, s.busy, s.find.Found, widget.NewSized(s.find.Field, 290, 0), home)
	row.Grow(words, 1)
	row.Gap = theme.Fixed[float32](12)
	head := widget.NewBox(row)
	head.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 12, Top: 8, Bottom: 8})
	head.Fill, head.Edge, head.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom

	about := widget.Column(s.count, s.short)
	about.Gap = theme.Fixed[float32](4)
	top := widget.NewBox(about)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 10, Bottom: 8})
	list := widget.Column(top, s.tree)
	list.Cross, list.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	list.Grow(s.tree, 1)

	s.split = widget.NewSplit(list, widget.NewScrollBars(s.view))
	s.split.Fixed = true
	s.split.SetShare(0, nil)
	ground := widget.NewBox(s.split) // the screen under this one is still there
	ground.Fill = gunim.WindowBackground
	over := widget.NewOverlay(ground)
	over.Add(s.toasts, widget.AtBottomRight, geom.Pt(-16, -16))
	all := widget.Column(head, over)
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	all.Grow(over, 1)
	s.Page = kit.NewPage(all)
	return s
}

const listWide = 400

// Set shows a page.
func (s *Screen) Set(p Page, u *gunim.UI) {
	was := s.page
	s.page = p
	at := p.At
	s.title.Text = browse.Name(at)
	switch {
	case at.Outside:
		s.title.Text += "   (a library)"
	case at.Old:
		s.title.Text += "   (before the change)"
	}
	var way []string
	for _, t := range p.Trail {
		way = append(way, t.Short())
	}
	s.trail.Text = "The change  ›  " + strings.Join(way, "  ›  ")
	if s.new || was.At.Path != at.Path || was.At.Old != at.Old {
		src := codeview.NewSource(p.Text)
		f := codeview.File{Name: browse.Name(at), Old: src, New: src, Plain: true}
		rows := rows(src.Lines(), p.Changed, at.Old)
		s.view.Open(f, rows, codeview.Pos{Row: at.Line + 1, Col: at.Col}, at.Len, u)
		s.view.SetColours(0, p.Colours, p.Colours, u)
	} else {
		s.view.Select(codeview.Pos{Row: at.Line + 1, Col: at.Col}, at.Len, u)
	}
	s.list(was.Uses, u)
	s.find.Show(u)
	if s.new {
		u.FocusFirstLaidOut(s.view)
		s.new = false
	}
}

// rows are a whole file's: its heading, and each line, marked if the change touched it.
func rows(lines int, changed [][2]int, old bool) []codeview.Row {
	out := make([]codeview.Row, 0, lines+1)
	out = append(out, codeview.Row{Old: -1, New: -1, Op: codeview.Head})
	for i := range int32(lines) {
		r := codeview.Row{Old: -1, New: i, Op: codeview.Same}
		for len(changed) > 0 && int(i) >= changed[0][1] {
			changed = changed[1:]
		}
		if len(changed) > 0 && int(i) >= changed[0][0] {
			if r.Op = codeview.Add; old {
				r = codeview.Row{Old: i, New: -1, Op: codeview.Del}
			}
		}
		out = append(out, r)
	}
	return out
}

// list shows the usages, or puts the list away.
func (s *Screen) list(was *browse.Uses, u *gunim.UI) {
	uses := s.page.Uses
	if uses == nil {
		s.split.SetShare(0, u)
		return
	}
	s.split.SetShare(listWide, u)
	if uses != was {
		s.shut = map[string]bool{}
		files := 0
		for i, x := range uses.List {
			if i == 0 || uses.List[i-1].At.Path != x.At.Path {
				files++
			}
		}
		s.count.Text = fmt.Sprintf("%s is used in %s, in %s", uses.Of, count(uses.Total, "place"), count(files, "file"))
		if uses.Total > len(uses.List) {
			s.count.Text = fmt.Sprintf("%s is used in %d places. The first %d:", uses.Of, uses.Total, len(uses.List))
		}
		s.short.Text = ""
		if m := uses.Missing; len(m.Packages)+len(m.Lost) > 0 { // in the past, as the list may be shown again after a download
			s.short.Text = fmt.Sprintf("There may be more: %s not found, such as %s", count(len(m.Packages)+len(m.Lost), "package"), slices.Concat(m.Packages, m.Lost)[0])
		}
		s.keys(u)
	}
	for i, x := range uses.List {
		if x.At == s.page.At {
			s.tree.SetCursor(useKey(i), u)
		}
	}
}

func count(n int, of string) string {
	if n == 1 {
		return "1 " + of
	}
	return fmt.Sprintf("%d %ss", n, of)
}

func useKey(i int) widget.Key { return widget.Key("u" + strconv.Itoa(i)) }

func (s *Screen) keys(u *gunim.UI) {
	var keys []widget.Key
	for i, x := range s.page.Uses.List {
		if i == 0 || s.page.Uses.List[i-1].At.Path != x.At.Path {
			keys = append(keys, widget.Key("f"+strconv.Itoa(i)))
		}
		if !s.shut[x.At.Path] {
			keys = append(keys, useKey(i))
		}
	}
	s.tree.SetKeys(keys, u)
}

func (s *Screen) item(k widget.Key) widget.TreeItem {
	i, _ := strconv.Atoi(string(k[1:]))
	if s.page.Uses == nil || i >= len(s.page.Uses.List) {
		return widget.TreeItem{}
	}
	x := s.page.Uses.List[i]
	if k[0] == 'f' {
		n := 0
		for _, y := range s.page.Uses.List[i:] {
			if y.At.Path != x.At.Path {
				break
			}
			n++
		}
		name := browse.Name(x.At)
		return widget.TreeItem{Text: path.Base(name) + "   " + strings.TrimPrefix(path.Dir(name), "."), Branch: true, Open: !s.shut[x.At.Path], Icon: icon.File, Detail: strconv.Itoa(n)}
	}
	it := widget.TreeItem{Text: kit.Shorten(x.Line, 120), Depth: 1, Detail: strconv.Itoa(x.At.Line + 1), Face: widget.MonoFont, Icon: icon.Dot}
	if x.Changed {
		ink := codeview.AddInk
		it.Icon, it.IconInk = icon.Pencil, &ink
	}
	return it
}

func (s *Screen) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	i, _ := strconv.Atoi(string(k[1:]))
	if k[0] == 'f' {
		at := s.page.Uses.List[i].At.Path
		s.shut[at] = !s.shut[at]
		s.keys(u)
		return nil
	}
	return Show{i}
}

// spot is the name at a place in the view, as the application knows it.
func (s *Screen) spot(at codeview.Pos) (m model.Spot, name string, ok bool) {
	name, _, _, line, col := s.view.Name(at)
	m = s.page.At
	m.Line, m.Col, m.Len = line, col, len(name)
	return m, name, name != ""
}

func (s *Screen) named(at codeview.Pos, u *gunim.UI, ask func(model.Spot, string) gunim.Intent) gunim.Intent {
	m, name, ok := s.spot(at)
	if !ok {
		kit.Tell(s.toasts, kit.Told{Title: "Click a name first", Kind: widget.ToastInfo}, u)
		return nil
	}
	return ask(m, name)
}

// KeyFirst implements [gunim.KeyFirst]: the screen's own keys.
func (s *Screen) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	if taken, typing := s.find.Key(e, u); taken || typing {
		return taken
	}
	if e.Key == input.KeyLeft && e.Mods.Has(input.ModAlt) {
		u.Send(s, Back{})
		return true
	}
	if e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModAlt) || u.FocusTakesText() {
		return false
	}
	switch e.Key {
	case input.KeyEscape, input.KeyBackspace:
		u.Send(s, Back{})
	case input.KeyU:
		if in := s.named(s.view.Here(), u, func(m model.Spot, name string) gunim.Intent { return kit.Usages{At: m, Name: name} }); in != nil {
			u.Send(s, in)
		}
	case input.KeyJ, input.KeyK:
		if s.page.Uses == nil {
			return false
		}
		for i, x := range s.page.Uses.List {
			if x.At != s.page.At {
				continue
			}
			if e.Key == input.KeyJ {
				i++
			} else {
				i--
			}
			if i >= 0 && i < len(s.page.Uses.List) {
				u.Send(s, Show{i})
			}
			break
		}
	case input.KeyY:
		s.copy(u)
	default:
		return false
	}
	return true
}

// copy puts a reference to the lines selected on the clipboard.
func (s *Screen) copy(u *gunim.UI) {
	_, _, first, last, ok := s.view.Selected()
	if !ok {
		return
	}
	at := s.page.At
	p := model.Place{Commit: s.page.MR.Head, Path: at.Path, First: first + 1, Last: last + 1, Code: codeview.NewSource(s.page.Text).Text(first, last)}
	if at.Old {
		p.Commit = s.page.MR.Base
	}
	if at.Outside {
		p.Commit, p.Path, p.Library = "", browse.Name(at), true
	}
	u.SetClipboard(reference.Text(s.page.MR, p))
	kit.Tell(s.toasts, kit.Told{Title: "Copied a reference", Body: fmt.Sprintf("line %d of %s", first+1, path.Base(filepath.ToSlash(at.Path))), Kind: widget.ToastSuccess}, u)
}

// Register makes the screen known to a window under the name code.
func Register(w *gunim.Window) {
	gunim.RegisterView(w, "code", New, (*Screen).Set)
	gunim.RegisterPatch(w, "code", func(s *Screen, a About, u *gunim.UI) {
		if a.At.Path == s.page.At.Path && a.At.Old == s.page.At.Old {
			s.view.ShowCard(codeview.Pos{Row: a.At.Line + 1, Col: a.At.Col}, a.Code, a.Doc, a.Colours, u)
		}
	})
	gunim.RegisterPatch(w, "code", func(s *Screen, t kit.Told, u *gunim.UI) { kit.Tell(s.toasts, t, u) })
	gunim.RegisterPatch(w, "code", func(s *Screen, b kit.Busy, _ *gunim.UI) { s.busy.Text = b.Words })
}
