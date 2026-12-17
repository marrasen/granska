package review

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// What the screen asks of the application.
type (
	// Viewed says that a file was marked as viewed, or no longer is.
	Viewed struct {
		File int
		On   bool
	}
	// Leave asks for the start screen.
	Leave struct{}
	// Browse asks for the merge request's page in the browser.
	Browse struct{}
)

// Screen shows one change.
//
// Keys, while no field has the keyboard: j and k go to the next and the previous file, n and Shift+N to the next and the
// previous change, v marks the file as viewed and goes on to the next that isn't, x shows all of the file, y copies a
// reference to the lines selected, and Ctrl+F finds.
type Screen struct {
	kit.Page
	change review.Change
	files  []codeview.File
	shown  []shown
	dirs   [][]string      // the folders each file is listed under, the outermost first
	closed map[string]bool // folders shut in the list

	view     *codeview.View
	tree     *widget.Tree
	progress *widget.Label
	bar      *widget.ProgressBar
	find     *widget.TextField
	found    *widget.Label
	toasts   *widget.Toasts
	rest     gunim.Node
}

// New makes the screen for a change.
func New(c review.Change) *Screen {
	s := &Screen{change: c, closed: map[string]bool{}, view: codeview.New(), tree: widget.NewTree(), bar: widget.NewProgressBar(),
		progress: widget.NewLabel(""), find: widget.NewTextField(), found: widget.NewLabel(""), toasts: widget.NewToasts()}
	for _, f := range c.Files {
		n := codeview.File{Name: f.Path(), Added: f.Added, Deleted: f.Deleted, Note: f.Note, Ticked: f.Viewed, Folded: f.Viewed || f.Generated}
		if f.Old != f.New {
			n.From = f.Old
		}
		if f.Note == "" {
			n.Old, n.New = codeview.NewSource(f.OldText), codeview.NewSource(f.NewText)
		}
		s.files = append(s.files, n)
		s.shown = append(s.shown, shown{folded: n.Folded, open: map[int]int{}})
	}
	for i := range s.files {
		s.dirs = append(s.dirs, s.folders(i))
	}
	s.view.OnFold = func(file int, u *gunim.UI) gunim.Intent { s.fold(file, !s.shown[file].folded, u); return nil }
	s.view.OnTick = func(file int, u *gunim.UI) gunim.Intent { return s.tick(file, !s.files[file].Ticked, u) }
	s.view.OnGap = func(row int, all bool, u *gunim.UI) gunim.Intent { s.open(row, all, u); return nil }
	s.view.OnFile = func(file int, u *gunim.UI) gunim.Intent { s.tree.SetCursor(s.row(file), u); return nil }
	s.tree.Item, s.tree.OnActivate = s.item, s.pick
	all := widget.Column(s.header(), s.body())
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	all.Grow(s.rest, 1)
	s.Page = kit.NewPage(all)
	s.Set(nil)
	s.list(nil)
	if len(s.files) > 0 {
		s.tree.SetCursor(s.row(0), nil)
	}
	return s
}

func quiet(words string) *widget.Label {
	l := widget.NewLabel(words)
	l.Color, l.MaxLines = widget.Placeholder, 1
	return l
}

func (s *Screen) header() gunim.Node {
	mr := s.change.MR
	back := widget.NewIconButton(icon.ArrowLeft, "Open another merge request")
	back.KeepFocus = true
	back.OnClick = widget.Sends(Leave{})
	title := widget.NewLabel(mr.Title)
	title.Face, title.MaxLines = widget.MediumFont, 1
	about := fmt.Sprintf("%.12s to %.12s in %s", mr.Base, mr.Head, mr.Project)
	if mr.URL != "" {
		title.Text = fmt.Sprintf("!%d  %s", mr.IID, mr.Title)
		about = fmt.Sprintf("%s  ·  %s  ·  %s  →  %s  ·  %s", mr.State, mr.Author, mr.Source, mr.Target, mr.Project)
	}
	words := widget.Column(title, quiet(about))
	words.Gap = theme.Fixed[float32](2)

	s.find.Placeholder, s.find.Icon, s.find.KeyHint, s.find.Clearable = "Find in the lines shown", icon.Search, "Ctrl F", true
	s.find.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		s.view.Find(text, u)
		s.showFound(u)
		return nil
	}
	s.found.Color = widget.Placeholder
	s.progress.Color = widget.Placeholder

	row := widget.Row(back, words, s.progress, widget.NewSized(s.bar, 90, 0), s.found, widget.NewSized(s.find, 290, 0))
	row.Grow(words, 1)
	if mr.URL != "" {
		web := widget.NewIconButton(icon.ExternalLink, "Open in GitLab")
		web.KeepFocus = true
		web.OnClick = widget.Sends(Browse{})
		row = widget.Row(back, words, s.progress, widget.NewSized(s.bar, 90, 0), s.found, widget.NewSized(s.find, 290, 0), web)
		row.Grow(words, 1)
	}
	row.Gap = theme.Fixed[float32](12)
	box := widget.NewBox(row)
	box.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 12, Top: 8, Bottom: 8})
	box.Fill, box.Edge, box.Sides = widget.PanelFill, widget.DividerInk, widget.EdgeBottom
	return box
}

func (s *Screen) body() gunim.Node {
	split := widget.NewSplit(s.tree, widget.NewScrollBars(s.view))
	split.Fixed = true
	split.SetShare(320, nil)
	over := widget.NewOverlay(split)
	over.Add(s.toasts, widget.AtBottomRight, geom.Pt(-16, -16))
	s.rest = over
	return over
}

// Set works out the rows anew and shows them, keeping the one at the top.
func (s *Screen) Set(u *gunim.UI) { s.set(-1, u) }

func (s *Screen) set(keep int, u *gunim.UI) {
	var all []codeview.Row
	viewed := 0
	for i, f := range s.change.Files {
		s.files[i].Folded = s.shown[i].folded
		all = rows(all, i, f, s.shown[i], s.files[i].New.Lines())
		if s.files[i].Ticked {
			viewed++
		}
	}
	s.view.Set(s.files, all, keep, u)
	s.progress.Text = fmt.Sprintf("%d of %d viewed", viewed, len(s.files))
	if len(s.files) == 0 {
		s.progress.Text = "Nothing changed"
	}
	s.bar.SetValue(float32(viewed)/float32(max(1, len(s.files))), u)
	s.showFound(u)
}

// SetColours shows a file in colour.
func (s *Screen) SetColours(c Coloured, u *gunim.UI) { s.view.SetColours(c.File, c.Old, c.New, u) }

// head is the row of a file's heading.
func (s *Screen) head(file int) int {
	for i, r := range s.view.RowsShown() {
		if int(r.File) == file {
			return i
		}
	}
	return -1
}

func (s *Screen) fold(file int, on bool, u *gunim.UI) {
	s.shown[file].folded = on
	s.set(s.head(file), u)
}

// tick marks a file as viewed and folds it, or takes both back.
func (s *Screen) tick(file int, on bool, u *gunim.UI) gunim.Intent {
	s.files[file].Ticked = on
	s.fold(file, on, u)
	return Viewed{file, on}
}

func (s *Screen) open(row int, all bool, u *gunim.UI) {
	r := s.view.RowsShown()[row]
	k := before(s.change.Files[r.File], int(r.New))
	by := more
	if n := len(s.change.Files[r.File].Hunks); k == 0 || k == n {
		by = 2 * more // only one end of the gap is next to a change
	}
	if all {
		by = whole
	}
	s.shown[r.File].open[k] = min(whole, s.shown[r.File].open[k]+by)
	s.set(row-1, u)
}

// next is the first file after one that isn't viewed, round the end, or -1.
func (s *Screen) next(file int) int {
	for i := range s.files {
		if k := (file + 1 + i) % len(s.files); !s.files[k].Ticked {
			return k
		}
	}
	return -1
}

func (s *Screen) showFound(u *gunim.UI) {
	s.found.Text = ""
	if s.find.Text() != "" {
		s.found.Text = "Nothing found"
		if at, of := s.view.Found(); of > 0 {
			s.found.Text = strconv.Itoa(of) + " found"
			if at > 0 {
				s.found.Text = fmt.Sprintf("%d of %d", at, of)
			}
		}
	}
	u.Invalidate()
}

// KeyFirst implements [gunim.KeyFirst]: the screen's own keys.
func (s *Screen) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	shift := e.Mods.Has(input.ModShift)
	if e.Mods.Has(input.ModControl) && !e.Mods.Has(input.ModAlt) {
		if e.Key == input.KeyF {
			u.Focus(s.find)
			return true
		}
		return false
	}
	if u.HasFocus(s.find) {
		switch e.Key {
		case input.KeyEnter, input.KeyF3:
			s.view.FindNext(!shift, u)
			s.showFound(u)
			return true
		case input.KeyEscape:
			s.find.SetText("", u)
			s.view.Find("", u)
			s.showFound(u)
			u.Focus(s.view)
			return true
		}
		return false
	}
	if e.Mods.Has(input.ModAlt) || u.FocusTakesText() {
		return false
	}
	file := s.view.TopFile()
	if file < 0 {
		return false
	}
	switch e.Key {
	case input.KeyJ:
		s.view.ShowFile(min(file+1, len(s.files)-1), u)
	case input.KeyK:
		s.view.ShowFile(max(file-1, 0), u)
	case input.KeyN:
		s.view.NextChange(!shift, u)
	case input.KeyV:
		on := !s.files[file].Ticked
		u.Send(s, s.tick(file, on, u))
		if !on {
			break
		}
		if to := s.next(file); to >= 0 {
			s.view.ShowFile(to, u)
		} else {
			s.toasts.Show(widget.Toast{Title: "You have viewed every file", Kind: widget.ToastSuccess, Key: "viewed"}, u)
		}
	case input.KeyX:
		s.shown[file].folded = false
		for k := range len(s.change.Files[file].Hunks) + 1 {
			s.shown[file].open[k] = whole
		}
		s.set(s.view.Caret().Row, u)
	case input.KeyY:
		s.copy(u)
	case input.KeyF3:
		s.view.FindNext(!shift, u)
		s.showFound(u)
	default:
		return false
	}
	u.Focus(s.view)
	return true
}

// copy puts a reference to the lines selected on the clipboard.
func (s *Screen) copy(u *gunim.UI) {
	file, old, first, last, ok := s.view.Selected()
	if !ok {
		s.toasts.Show(widget.Toast{Title: "Select some lines first", Kind: widget.ToastInfo, Key: "copied"}, u)
		return
	}
	src := s.files[file].New
	if old {
		src = s.files[file].Old
	}
	u.SetClipboard(s.change.Reference(file, old, first, last, src.Text(first, last)))
	lines := "line " + strconv.Itoa(first+1)
	if last > first {
		lines = fmt.Sprintf("lines %d to %d", first+1, last+1)
	}
	name := s.files[file].Name
	s.toasts.Show(widget.Toast{Title: "Copied a reference", Body: lines + " of " + name[strings.LastIndexByte(name, '/')+1:], Kind: widget.ToastSuccess, Key: "copied"}, u)
}

// Register makes the screen known to a window under the name review.
func Register(w *gunim.Window) {
	gunim.RegisterView(w, "review", New, func(s *Screen, c review.Change, u *gunim.UI) {
		title := c.MR.Title
		if c.MR.URL != "" {
			title = fmt.Sprintf("!%d %s", c.MR.IID, title)
		}
		u.SetTitle(title)
		u.FocusFirstLaidOut(s.view)
	})
	gunim.RegisterPatch(w, "review", func(s *Screen, c Coloured, u *gunim.UI) { s.SetColours(c, u) })
}
