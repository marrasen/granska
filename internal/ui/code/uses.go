package code

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

type (
	// Listed answers [kit.Usages] and [Find].
	Listed struct{ *browse.Uses }
	// Find asks where a text is in the project.
	Find struct{ Text string }
)

// Found reports whether the list answers [Find].
func (l Listed) Found() bool { return l.Kind == browse.Found }

// Uses lists places, such as where a name is used. A click, Enter, or j and k go there.
type Uses struct {
	*kit.Pane
	OnPick func(at model.Spot, u *gunim.UI)
	Field  *widget.TextField // for the text to find, in the list made by NewSearch

	uses  *browse.Uses
	at    int             // the place gone to last, or -1
	shut  map[string]bool // files shut in the list
	tree  *widget.Tree
	count *widget.Label
	short *widget.Label  // says that the list may lack some, or have too many
	fold  *widget.Fold   // round it, shut while it has nothing to say
	below []*browse.Uses // the lists of calls that this one was come to from
	climb string         // the function in the list whose own callers have been asked for
	asked func()         // stops what would ask for the text being typed
}

// NewUses makes an empty list.
func NewUses() *Uses { return newUses("Press u on a name to find its usages", nil) }

// NewSearch makes a list of where the text typed in its field is found.
func NewSearch() *Uses {
	s := newUses("Case-sensitive only if you type capital letters", widget.NewTextField())
	s.Field.Placeholder, s.Field.Icon, s.Field.Clearable = "Find in all files", icon.Search, true
	s.Field.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		s.asked()
		if len(strings.TrimSpace(text)) > 1 {
			s.asked = u.After(typing, func(u *gunim.UI) { u.Send(s, Find{text}) })
		}
		return nil
	}
	s.Field.OnCommit = func(string, *gunim.UI) gunim.Intent { return nil }
	s.Field.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		switch e.Key {
		case input.KeyEnter:
			s.Step(!e.Mods.Has(input.ModShift), u)
		case input.KeyDown:
			u.Focus(s.tree)
		default:
			return false
		}
		return true
	}
	return s
}

// typing is how long the search waits for another letter.
const typing = 150 * time.Millisecond

func newUses(words string, field *widget.TextField) *Uses {
	s := &Uses{Field: field, at: -1, tree: widget.NewTree(), count: label(words, true), short: label("", true), asked: func() {}}
	s.short.MaxLines = 3
	s.tree.Item, s.tree.OnActivate = s.item, s.pick
	s.tree.DoubleClick = true
	s.fold = widget.NewFold(s.short, false)
	about := widget.Column(s.count, s.fold)
	if field != nil {
		about = widget.Column(field, pad(s.count), s.fold)
		about.Cross = widget.CrossStretch
	}
	about.Gap = theme.Fixed[float32](0)
	top := widget.NewBox(about)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	s.Pane = kit.NewPane(s.tree, top, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModAlt) || u.FocusTakesText() {
			return false
		}
		switch calls := s.uses != nil && s.uses.Kind == browse.Called; {
		case e.Key == input.KeyJ, e.Key == input.KeyK:
			s.Step(e.Key == input.KeyJ, u)
		case calls && e.Key == input.KeyU && e.Mods.Has(input.ModShift):
			s.up(u)
		case calls && e.Key == input.KeyBackspace && len(s.below) > 0:
			last := s.below[len(s.below)-1]
			s.below = s.below[:len(s.below)-1]
			s.set(last, u)
		default:
			return false
		}
		return true
	})
	return s
}

func pad(n gunim.Node) gunim.Node {
	b := widget.NewBox(n)
	b.Padding = theme.Fixed(geom.Insets{Top: 8})
	return b
}

// Set shows other places.
func (s *Uses) Set(uses *browse.Uses, u *gunim.UI) {
	if s.Field != nil && s.Field.Text() != uses.Of {
		return // another text has been typed since
	}
	if s.climb != "" && s.climb == uses.Of && uses.Kind == browse.Called {
		s.below = append(s.below, s.uses)
	} else {
		s.below = nil
	}
	s.set(uses, u)
}

// up asks what calls the function that the call chosen is in.
func (s *Uses) up(u *gunim.UI) {
	k, _ := s.tree.Cursor()
	if len(k) == 0 || k[0] != 'u' {
		return
	}
	i, _ := strconv.Atoi(string(k[1:]))
	if x := s.uses.List[i]; x.In != "" {
		s.climb = x.In
		u.Send(s, kit.Callers{At: x.InAt, Name: x.In})
	}
}

func (s *Uses) set(uses *browse.Uses, u *gunim.UI) {
	s.uses, s.at, s.shut, s.climb = uses, -1, map[string]bool{}, ""
	files := 0
	for i, x := range uses.List {
		if i == 0 || uses.List[i-1].At.Path != x.At.Path {
			files++
		}
	}
	s.count.Color = widget.Ink
	places := count(uses.Total, "place")
	if uses.More {
		places = fmt.Sprintf("more than %d places", uses.Total)
	}
	switch {
	case uses.Kind == browse.Declared:
		s.count.Text = fmt.Sprintf("%s declare something called %s", count(uses.Total, "place"), uses.Of)
	case uses.Kind == browse.Called:
		s.count.Text = fmt.Sprintf("%s is called in %s, in %s", uses.Of, places, count(files, "file"))
	case uses.Kind == browse.Fitting:
		s.count.Text = fmt.Sprintf("%s implements, or is implemented in, %s", uses.Of, places)
	case uses.Kind == browse.Found && uses.Total == 0:
		s.count.Text = "No results in the project"
	case uses.Kind == browse.Found:
		s.count.Text = fmt.Sprintf("%s in %s", places, count(files, "file"))
	default:
		s.count.Text = fmt.Sprintf("%s is used in %s, in %s", uses.Of, places, count(files, "file"))
	}
	if uses.Total > len(uses.List) {
		s.count.Text = fmt.Sprintf("%s. The first %d:", strings.TrimSuffix(s.count.Text, ", in "+count(files, "file")), len(uses.List))
	}
	m := uses.Missing
	lacks := len(m.Packages)+len(m.Lost) > 0
	switch {
	case lacks: // in the past, as the list still stands after a download
		s.short.Text = fmt.Sprintf("There may be more: %s not found, such as %s", count(len(m.Packages)+len(m.Lost), "package"), slices.Concat(m.Packages, m.Lost)[0])
	case uses.ByName:
		s.short.Text = "Matched by name only, so some results may be something else with the same name"
	case uses.Beside > 0:
		s.short.Text = fmt.Sprintf("It's also used in %s without being called. Press u on the name to see them", count(uses.Beside, "place"))
	}
	if uses.Guessed > 0 {
		if !lacks && uses.Beside == 0 {
			s.short.Text = ""
		}
		s.short.Text = strings.TrimPrefix(fmt.Sprintf("%s. The last %d were matched by name only, in files for another platform or module", s.short.Text, uses.Guessed), ". ")
	}
	s.fold.SetOpen(lacks || uses.ByName || uses.Guessed+uses.Beside > 0, u)
	s.keys(u)
	if len(uses.List) == 0 {
		return
	}
	if _, shown := u.Bounds(s.tree); shown {
		s.tree.SetCursor("f0", u) // to the top
	}
	s.tree.SetCursor(useKey(0), nil)
}

// Step goes to the next usage, or the one before.
func (s *Uses) Step(forward bool, u *gunim.UI) {
	to := s.at + 1
	if !forward {
		to = s.at - 1
	}
	if s.uses != nil && to >= 0 && to < len(s.uses.List) {
		s.show(to, u)
	}
}

func (s *Uses) show(i int, u *gunim.UI) {
	s.at = i
	if x := s.uses.List[i].At; s.shut[x.Path] {
		s.shut[x.Path] = false
		s.keys(u)
	}
	s.tree.SetCursor(useKey(i), u)
	s.OnPick(s.uses.List[i].At, u)
}

// The list's keys are "u" and a usage's number, or "f" and the number of a file's first.

func useKey(i int) widget.Key { return widget.Key("u" + strconv.Itoa(i)) }

func (s *Uses) keys(u *gunim.UI) {
	var keys []widget.Key
	for i, x := range s.uses.List {
		if i == 0 || s.uses.List[i-1].At.Path != x.At.Path {
			keys = append(keys, widget.Key("f"+strconv.Itoa(i)))
		}
		if !s.shut[x.At.Path] {
			keys = append(keys, useKey(i))
		}
	}
	s.tree.SetKeys(keys, kit.In(s.tree, u))
}

func (s *Uses) item(k widget.Key) widget.TreeItem {
	i, _ := strconv.Atoi(string(k[1:]))
	if s.uses == nil || i >= len(s.uses.List) {
		return widget.TreeItem{}
	}
	x := s.uses.List[i]
	if k[0] == 'f' {
		n := 0
		for _, y := range s.uses.List[i:] {
			if y.At.Path != x.At.Path {
				break
			}
			n++
		}
		name := Name(x.At)
		return widget.TreeItem{Text: path.Base(name) + "   " + strings.TrimPrefix(path.Dir(name), "."), Branch: true, Open: !s.shut[x.At.Path], Icon: kit.FileIcon(name), Detail: strconv.Itoa(n)}
	}
	words := kit.Shorten(x.Line, 200)
	if x.In != "" {
		words = x.In + "   " + words
	}
	it := widget.TreeItem{Text: words, Depth: 1, Detail: strconv.Itoa(x.At.Line + 1), Face: widget.MonoFont, Icon: icon.Dot}
	if x.Changed {
		ink := codeview.AddInk
		it.Icon, it.IconInk = icon.Pencil, &ink
	}
	return it
}

func (s *Uses) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	i, _ := strconv.Atoi(string(k[1:]))
	if k[0] == 'u' {
		s.show(i, u)
		return nil
	}
	at := s.uses.List[i].At.Path
	s.shut[at] = !s.shut[at]
	s.keys(u)
	return nil
}
