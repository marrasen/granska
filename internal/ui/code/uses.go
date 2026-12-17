package code

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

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

// Listed answers [kit.Usages].
type Listed struct{ *browse.Uses }

// Uses lists where a name is used. A click, Enter, or j and k go there.
type Uses struct {
	*kit.Pane
	OnPick func(at model.Spot, u *gunim.UI)

	uses  *browse.Uses
	at    int             // the usage gone to last, or -1
	shut  map[string]bool // files shut in the list
	tree  *widget.Tree
	count *widget.Label
	short *widget.Label // says that the list may lack some
	fold  *widget.Fold  // round it, shut while it has nothing to say
}

// NewUses makes an empty list.
func NewUses() *Uses {
	s := &Uses{at: -1, tree: widget.NewTree(), count: label("Press u on a name to list where it is used", true), short: label("", true)}
	s.short.MaxLines = 3
	s.tree.Item, s.tree.OnActivate = s.item, s.pick
	s.fold = widget.NewFold(s.short, false)
	about := widget.Column(s.count, s.fold)
	about.Gap = theme.Fixed[float32](0)
	top := widget.NewBox(about)
	top.Padding = theme.Fixed(geom.Insets{Left: 14, Right: 12, Top: 8, Bottom: 6})
	s.Pane = kit.NewPane(s.tree, top, func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key != input.KeyJ && e.Key != input.KeyK || e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModAlt) {
			return false
		}
		s.Step(e.Key == input.KeyJ, u)
		return true
	})
	return s
}

// Set shows other usages.
func (s *Uses) Set(uses *browse.Uses, u *gunim.UI) {
	s.uses, s.at, s.shut = uses, -1, map[string]bool{}
	files := 0
	for i, x := range uses.List {
		if i == 0 || uses.List[i-1].At.Path != x.At.Path {
			files++
		}
	}
	s.count.Color = widget.Ink
	s.count.Text = fmt.Sprintf("%s is used in %s, in %s", uses.Of, count(uses.Total, "place"), count(files, "file"))
	if uses.Total > len(uses.List) {
		s.count.Text = fmt.Sprintf("%s is used in %d places. The first %d:", uses.Of, uses.Total, len(uses.List))
	}
	m := uses.Missing
	lacks := len(m.Packages)+len(m.Lost) > 0
	if s.fold.SetOpen(lacks, u); lacks { // in the past, as the list still stands after a download
		s.short.Text = fmt.Sprintf("There may be more: %s not found, such as %s", count(len(m.Packages)+len(m.Lost), "package"), slices.Concat(m.Packages, m.Lost)[0])
	}
	s.keys(u)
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
	s.tree.SetKeys(keys, u)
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
	it := widget.TreeItem{Text: kit.Shorten(x.Line, 200), Depth: 1, Detail: strconv.Itoa(x.At.Line + 1), Face: widget.MonoFont, Icon: icon.Dot}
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
