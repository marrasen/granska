package code

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"
)

type (
	// List asks for the names that the project's files declare. It is answered with [Names].
	List struct{}
	// Names are those names.
	Names struct{ List []model.Symbol }
)

// Finder goes to something that the project declares, by a part of its name.
type Finder struct {
	OnPick func(at model.Spot, u *gunim.UI)

	palette *widget.Palette
	all     []model.Symbol
	lower   []string // their names
	shown   []model.Symbol
	asked   bool
}

// NewFinder makes a finder that knows no names yet. It asks for them when it opens.
func NewFinder() *Finder {
	f := &Finder{palette: widget.NewPalette()}
	p := f.palette
	p.Placeholder = "Go to symbol (function, type, method…)"
	p.OnSearch = func(q string, u *gunim.UI) gunim.Intent { f.rank(q, u); return nil }
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		s := f.shown[i]
		f.OnPick(model.Spot{Path: s.Path, Line: s.Line, Col: s.Col, Len: len(s.Name)}, u)
		return nil
	}
	return f
}

// Open opens the finder over a node.
func (f *Finder) Open(over gunim.Node, at geom.Rect, u *gunim.UI) {
	if !f.asked {
		f.asked = true
		f.palette.Status = "Loading symbols"
		u.Send(over, List{})
	}
	f.palette.Open(over, at, u)
}

// Set takes the names. With none, as after an error, they are asked for anew the next time.
func (f *Finder) Set(n Names, u *gunim.UI) {
	f.all, f.asked = n.List, n.List != nil
	f.lower = make([]string, len(f.all))
	for i, s := range f.all {
		f.lower[i] = strings.ToLower(s.Name)
	}
	f.palette.SetStatus("", u)
	f.rank(f.palette.Query(), u)
}

// rank shows the names that fit best: those that are the text, start with it, hold it, or hold its letters in order.
func (f *Finder) rank(q string, u *gunim.UI) {
	const most = 100
	q = strings.ToLower(strings.TrimSpace(q))
	type hit struct {
		i, rank int
		at      []int
	}
	var hits []hit
	for i, name := range f.lower {
		if q == "" {
			break
		}
		rank, at := fits(name, q)
		if rank < 0 {
			continue
		}
		rank += min(len(name), 99)
		if !f.all[i].Type {
			rank++
		}
		hits = append(hits, hit{i, rank, at})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.rank - b.rank })
	hits = hits[:min(len(hits), most)]
	f.shown = f.shown[:0]
	items := make([]widget.PaletteItem, len(hits))
	for n, h := range hits {
		s := f.all[h.i]
		f.shown = append(f.shown, s)
		items[n] = widget.PaletteItem{Title: s.Name, Detail: s.Path, Icon: icon.SquareFunction, At: h.at, Key: widget.Key(s.Path + "\x00" + s.Name + "\x00" + strconv.Itoa(s.Line))}
		if s.Type {
			items[n].Icon = icon.Box
		}
		if strings.Contains(path.Base(s.Path), "test") {
			items[n].Hint = "test"
		}
	}
	f.palette.SetItems(items, u)
}

// fits tells how well a name fits a text, less being better and -1 not at all, and which runes of it do.
func fits(name, q string) (rank int, at []int) {
	i := strings.Index(name, q)
	if i >= 0 {
		first := utf8.RuneCountInString(name[:i])
		for n := range utf8.RuneCountInString(q) {
			at = append(at, first+n)
		}
		switch {
		case len(name) == len(q):
			return 0, at
		case i == 0:
			return 100, at
		}
		return 200, at
	}
	want := []rune(q)
	n := 0
	for _, r := range name {
		if len(at) < len(want) && r == want[len(at)] {
			at = append(at, n)
		}
		n++
	}
	if len(at) < len(want) {
		return -1, nil
	}
	return 300 + at[len(at)-1] - at[0], at
}
