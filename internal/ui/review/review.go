package review

import (
	"fmt"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Change is what the panes show.
type Change = review.Change

// Viewed says that a file was marked as viewed, or no longer is.
type Viewed struct {
	File int
	On   bool
}

// Split says that what was and what is now stand side by side, or no longer do.
type Split struct{ On bool }

// Diff shows one change. It is two panes, the diff itself and the list of changed files, and how many were viewed.
// Their keys are in [kit.Key]'s list.
type Diff struct {
	Pane   *kit.Pane
	List   *kit.Pane
	Viewed gunim.Node
	Sides  *widget.IconButton // on while what was and what is stand side by side
	// Tell shows a notice, Front has the diff show and take the keyboard, Pick does so too once it has gone to the file
	// picked in the list, and Open opens the file of a spot by itself.
	Tell  func(kit.Told, *gunim.UI)
	Front func(u *gunim.UI)
	Pick  func(goThere func(), u *gunim.UI)
	Open  func(at model.Spot, u *gunim.UI)
	// Question hears that the user wants to ask about some lines.
	Question func(about *model.Quote, u *gunim.UI)
	// Comment has the user write about some lines, or in a thread.
	Comment func(about kit.Topic, u *gunim.UI)
	// Moved hears that the reader has come to another file, or has viewed one, and Over that they have viewed the last.
	Moved func(u *gunim.UI)
	Over  func(u *gunim.UI)

	id     string
	change Change
	files  []codeview.File
	shown  []shown
	talk   []talks           // what was said about the lines of each file
	whose  [][]*model.Thread // the thread that each line of that is of
	dirs   [][]string        // the folders each file is listed under, the outermost first
	closed map[string]bool   // folders shut in the list

	view     *codeview.View
	tree     *widget.Tree
	progress *widget.Label
	bar      *widget.ProgressBar
	find     *codeview.Finder
	menu     *widget.ContextMenu
	acts     []func(u *gunim.UI) gunim.Intent
}

// New makes the panes for a change. The diff's has a name, for [kit.Rest].
func New(id string, c Change) *Diff {
	s := &Diff{id: id, change: c, closed: map[string]bool{}, view: codeview.New(), tree: widget.NewTree(), bar: widget.NewProgressBar(),
		progress: widget.NewLabel("")}
	s.Moved, s.Over = func(*gunim.UI) {}, func(*gunim.UI) {}
	s.progress.Color = widget.Placeholder
	s.find = codeview.NewFinder(s.view)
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
	s.talk = make([]talks, len(s.files))
	for i := range s.files {
		s.dirs = append(s.dirs, s.folders(i))
	}
	s.view.OnFold = func(file int, u *gunim.UI) gunim.Intent { s.fold(file, !s.shown[file].folded, u); return nil }
	s.view.OnTick = func(file int, u *gunim.UI) gunim.Intent { return s.tick(file, !s.files[file].Ticked, u) }
	s.view.OnOpen = func(file int, u *gunim.UI) gunim.Intent {
		at := s.Where()
		if s.file(at) != file {
			f := s.change.Files[file]
			at = model.Spot{Path: f.New}
			if f.New == "" || f.Status == 'D' {
				at = model.Spot{Path: f.Old, Old: true}
			}
		}
		s.Open(at, u)
		return nil
	}
	s.view.OnGap = func(row int, all bool, u *gunim.UI) gunim.Intent { s.open(row, all, u); return nil }
	if c.MR.Server != "" {
		s.view.OnTalk = func(row int, u *gunim.UI) gunim.Intent { s.answer(row, u); return nil }
		s.view.OnComment = func(_ int, u *gunim.UI) gunim.Intent {
			if file, old, first, last, ok := s.view.Selected(); ok {
				s.comment(file, old, first, last, u)
			}
			return nil
		}
	}
	s.view.OnName = func(at codeview.Pos, u *gunim.UI) gunim.Intent {
		return s.named(at, u, func(m model.Spot, name string) gunim.Intent { return kit.Follow{At: m, Name: name} })
	}
	s.view.OnRest = func(at codeview.Pos, _ *gunim.UI) gunim.Intent {
		m, _, ok := s.spot(at)
		if !ok {
			return nil
		}
		return kit.Rest{In: s.id, At: m}
	}
	s.view.OnFile = func(file int, u *gunim.UI) gunim.Intent {
		s.tree.SetCursor(s.row(file), u)
		s.Moved(u)
		return nil
	}
	s.Sides = widget.NewIconButton(icon.Columns2, kit.KeySides.Tip())
	s.Sides.KeepFocus, s.Sides.OnClick = true, func(u *gunim.UI) gunim.Intent {
		s.Front(u)
		return s.SetSplit(!s.view.Split(), u)
	}
	s.tree.Item, s.tree.OnActivate = s.item, s.pick
	s.tree.DoubleClick = true
	s.menu = widget.NewContextMenu(widget.NewScrollBars(s.view), nil)
	s.menu.Prepare = s.prepare
	s.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(s.acts) {
			return s.acts[i](u)
		}
		return nil
	}
	s.Pane = kit.NewPane(s.menu, s.find, s.keys)
	s.List = kit.NewPane(s.tree, nil, s.listKeys)
	row := widget.Row(s.progress, widget.NewSized(s.bar, 90, 0))
	row.Gap = theme.Fixed[float32](12)
	s.Viewed = row
	s.Set(nil)
	s.list(nil)
	if len(s.files) > 0 {
		s.tree.SetCursor(s.row(0), nil)
	}
	return s
}

// Set works out the rows anew and shows them, keeping the one at the top.
func (s *Diff) Set(u *gunim.UI) { s.set(-1, u) }

func (s *Diff) set(keep int, u *gunim.UI) {
	var all []codeview.Row
	viewed := 0
	for i, f := range s.change.Files {
		s.files[i].Folded = s.shown[i].folded
		all = rows(all, i, f, s.shown[i], s.files[i].New.Lines(), s.talk[i])
		if s.files[i].Ticked {
			viewed++
		}
	}
	s.view.Set(s.files, all, keep, u)
	s.progress.Text = fmt.Sprintf("%d of %d viewed", viewed, len(s.files))
	if len(s.files) == 0 {
		s.progress.Text = "No changes"
	}
	s.bar.SetValue(float32(viewed)/float32(max(1, len(s.files))), u)
	s.find.Show(u)
}

// SetColours shows a file in colour.
func (s *Diff) SetColours(c Coloured, u *gunim.UI) { s.view.SetColours(c.File, c.Old, c.New, u) }

// SetSplit puts what was and what is side by side, or under each other.
func (s *Diff) SetSplit(on bool, u *gunim.UI) gunim.Intent {
	s.view.SetSplit(on, u)
	s.Sides.Active = on
	return Split{on}
}

// Progress is how many of the files are viewed.
func (s *Diff) Progress() (viewed, all int) {
	for _, f := range s.files {
		if f.Ticked {
			viewed++
		}
	}
	return viewed, len(s.files)
}

// head is the row of a file's heading.
func (s *Diff) head(file int) int {
	for i, r := range s.view.RowsShown() {
		if int(r.File) == file {
			return i
		}
	}
	return -1
}

func (s *Diff) fold(file int, on bool, u *gunim.UI) {
	s.shown[file].folded = on
	s.set(s.head(file), u)
}

// tick marks a file as viewed and folds it, or takes both back.
func (s *Diff) tick(file int, on bool, u *gunim.UI) gunim.Intent {
	s.files[file].Ticked = on
	s.fold(file, on, u)
	s.Moved(u)
	return Viewed{file, on}
}

func (s *Diff) open(row int, all bool, u *gunim.UI) {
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
func (s *Diff) next(file int) int {
	for i := range s.files {
		if k := (file + 1 + i) % len(s.files); !s.files[k].Ticked {
			return k
		}
	}
	return -1
}

func (s *Diff) keys(e input.KeyPress, u *gunim.UI) bool {
	shift := e.Mods.Has(input.ModShift)
	if taken, typing := s.find.Key(e, u); taken || typing {
		return taken
	}
	if e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModAlt) || u.FocusTakesText() {
		return false
	}
	file := s.view.Current()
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
	case input.KeyV, input.KeyX:
		return s.onFile(e, file, u)
	case input.KeyD:
		u.Send(nil, s.SetSplit(!s.view.Split(), u))
	case input.KeyO:
		s.Open(s.Where(), u)
		return true
	case input.KeyH:
		u.Send(nil, kit.History{At: s.Where()})
	case input.KeyY:
		s.copy(u)
	case input.KeyA:
		s.question(u)
		return true
	case input.KeyC:
		file, old, first, last, ok := s.view.Selected()
		if !ok {
			file = -1
		}
		s.comment(file, old, first, last, u)
		return true
	case input.KeyR:
		s.answer(s.view.Caret().Row, u)
		return true
	case input.KeyP:
		if !s.view.Unpeek(s.view.Here(), u) {
			if in := s.named(s.view.Here(), u, func(m model.Spot, name string) gunim.Intent { return kit.Peek{In: s.id, At: m, Name: name} }); in != nil {
				u.Send(nil, in)
			}
		}
	case input.KeyU, input.KeyI:
		if in := s.named(s.view.Here(), u, kit.OnName(e)); in != nil {
			u.Send(nil, in)
		}
	default:
		return false
	}
	s.Front(u)
	return true
}

// onFile marks a file as viewed and goes to the next, or shows all of it.
func (s *Diff) onFile(e input.KeyPress, file int, u *gunim.UI) bool {
	if e.Key == input.KeyX {
		s.all(file, u)
	} else if !e.Repeat { // a key held down would mark one file after another
		on := !s.files[file].Ticked
		u.Send(nil, s.tick(file, on, u))
		if to := s.next(file); on && to >= 0 {
			s.view.ShowFile(to, u)
		} else if on {
			s.Over(u)
		}
	}
	s.Front(u)
	return true
}

// all shows every line of a file.
func (s *Diff) all(file int, u *gunim.UI) {
	s.shown[file].folded = false
	for k := range len(s.change.Files[file].Hunks) + 1 {
		s.shown[file].open[k] = whole
	}
	s.set(s.view.Reading().Row, u)
}

// spot is the name at a place in the view, as the application knows it.
func (s *Diff) spot(at codeview.Pos) (m model.Spot, name string, ok bool) {
	name, file, old, line, col := s.view.Name(at)
	if name == "" {
		return m, "", false
	}
	m = model.Spot{Path: s.change.Files[file].New, Old: old, Line: line, Col: col, Len: len(name)}
	if old {
		m.Path = s.change.Files[file].Old
	}
	return m, name, true
}

// named asks about the name at a place, or says that there is none.
func (s *Diff) named(at codeview.Pos, u *gunim.UI, ask func(model.Spot, string) gunim.Intent) gunim.Intent {
	m, name, ok := s.spot(at)
	if !ok {
		s.Tell(kit.Told{Title: "Place the cursor on a name first", Kind: widget.ToastInfo}, u)
		return nil
	}
	return ask(m, name)
}

// About shows what the name at a spot is, if the pointer is still on it.
func (s *Diff) About(at model.Spot, code, doc string, colours *codeview.Colours, u *gunim.UI) {
	if i := s.file(at); i >= 0 {
		s.view.ShowCard(codeview.Pos{Row: s.view.RowOf(i, at.Old, at.Line), Col: at.Col}, code, doc, colours, u)
	}
}

// Peek shows a declaration under the line at a spot.
func (s *Diff) Peek(at model.Spot, p codeview.Peek, u *gunim.UI) {
	if i := s.file(at); i >= 0 {
		if row := s.view.RowOf(i, at.Old, at.Line); row >= 0 {
			s.view.ShowPeek(codeview.Pos{Row: row, Col: at.Col}, p, u)
		}
	}
}

// copy puts a reference to the lines selected on the clipboard.
func (s *Diff) copy(u *gunim.UI) {
	file, old, first, last, ok := s.view.Selected()
	if !ok {
		s.Tell(kit.Told{Title: "Select lines first", Kind: widget.ToastInfo}, u)
		return
	}
	src := s.files[file].New
	if old {
		src = s.files[file].Old
	}
	u.SetClipboard(s.change.Reference(file, old, first, last, src.Text(first, last)))
	name := s.files[file].Name
	s.Tell(kit.Told{Title: "Reference copied", Body: kit.Lines(first, last) + " of " + name[strings.LastIndexByte(name, '/')+1:], Kind: widget.ToastSuccess}, u)
}

// question has the user ask about the lines selected.
func (s *Diff) question(u *gunim.UI) {
	file, old, first, last, ok := s.view.Selected()
	if !ok {
		s.Question(nil, u)
		return
	}
	src, at := s.files[file].New, model.Spot{Path: s.change.Files[file].New, Line: first}
	if old {
		src, at = s.files[file].Old, model.Spot{Path: s.change.Files[file].Old, Line: first, Old: true}
	}
	s.Question(kit.NewQuote(at, src.Line, src.Lines(), first, last), u)
}

// comment has the user write about some lines of a file.
func (s *Diff) comment(file int, old bool, first, last int, u *gunim.UI) {
	no := ""
	switch {
	case s.change.MR.Server == "":
		no = "Comments are only available on merge requests"
	case s.change.Since:
		no = "Show all changes to add comments"
	case file < 0:
		no = "Select a line to comment on first"
	}
	if no != "" {
		s.Tell(kit.Told{Title: no, Kind: widget.ToastInfo}, u)
		return
	}
	src := s.files[file].New
	if old {
		src = s.files[file].Old
	}
	name := s.files[file].Name
	t := kit.Topic{Title: "Comment on " + kit.Lines(first, last) + " of " + name[strings.LastIndexByte(name, '/')+1:], About: strings.ReplaceAll(src.Text(first, last), "\t", "    "), Code: true,
		Remark: model.Remark{On: s.change.Lines(file, old, first, last)}}
	if old {
		t.Title += " before the change"
	}
	s.Comment(t, u)
}

// CommentOn has the user write about some lines from the place at on.
func (s *Diff) CommentOn(at model.Spot, last int, u *gunim.UI) {
	s.comment(s.file(at), at.Old, at.Line, last, u)
}

// answer has the user answer the thread at a row: that of the row itself, or under its line.
func (s *Diff) answer(row int, u *gunim.UI) {
	all := s.view.RowsShown()
	if row < len(all) && all[row].Op != codeview.Talk {
		for row++; row < len(all) && all[row].Op == codeview.Declared; row++ {
		}
	}
	if row >= len(all) || all[row].Op != codeview.Talk {
		s.Tell(kit.Told{Title: "No comments on this line", Body: "Go to a line with comments, or press c to add one.", Kind: widget.ToastInfo}, u)
		return
	}
	s.Comment(reply(s.whose[all[row].File][all[row].N]), u)
}

// Holds reports whether the file of a spot is in the change.
func (s *Diff) Holds(at model.Spot) bool { return s.file(at) >= 0 }

func (s *Diff) file(at model.Spot) int {
	for i, f := range s.change.Files {
		if !at.Outside && (at.Old && f.Old == at.Path || !at.Old && f.New == at.Path) {
			return i
		}
	}
	return -1
}

// Go goes to a spot. The lines round it are shown if they weren't.
func (s *Diff) Go(at model.Spot, u *gunim.UI) {
	file := s.file(at)
	if file < 0 {
		return
	}
	if at.Old { // of the old side only the lines that are gone have rows, and the others go by their new numbers
		by := 0
		for _, h := range s.change.Files[file].Hunks {
			if at.Line < h.OldTo {
				at.Old = at.Line >= h.OldFrom
				break
			}
			by, at.Old = h.NewTo-h.OldTo, false
		}
		if at.Old = at.Old && len(s.change.Files[file].Hunks) > 0; !at.Old {
			at.Line += by
		}
	}
	row := s.view.RowOf(file, at.Old, at.Line)
	if row < 0 {
		s.all(file, u)
		row = s.view.RowOf(file, at.Old, at.Line)
	}
	if row < 0 {
		s.view.ShowFile(file, u)
		return
	}
	s.view.Select(codeview.Pos{Row: row, Col: at.Col}, at.Len, u)
	s.tree.SetCursor(s.row(file), u)
}

// Where is the spot the reader is at.
func (s *Diff) Where() model.Spot {
	at := s.view.Reading()
	all := s.view.RowsShown()
	if at.Row > 0 && at.Row < len(all) && all[at.Row].Op == codeview.Gap {
		at.Row-- // the gap may be the last there is of its file
	}
	for i := at.Row; i < len(all); i++ {
		r := all[i]
		f := s.change.Files[r.File]
		switch {
		case r.Op == codeview.Del:
			return model.Spot{Path: f.Old, Old: true, Line: int(r.Old), Col: at.Col}
		case r.New >= 0 && r.Op != codeview.Gap:
			return model.Spot{Path: f.New, Line: int(r.New), Col: at.Col}
		case r.Op != codeview.Gap && (i+1 == len(all) || all[i+1].File != r.File): // a file that is folded
			if f.New == "" || f.Status == 'D' {
				return model.Spot{Path: f.Old, Old: true}
			}
			return model.Spot{Path: f.New}
		}
	}
	return model.Spot{}
}
