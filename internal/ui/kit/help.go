package kit

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// howto are the short texts on how to use granska, each under a heading.
//
//go:embed howto.md
var howto string

// help is what the help window shows: the keys, or how to do things.
type help struct {
	box    *widget.Dialog
	on     Screen
	which  *widget.Segmented
	filter *widget.TextField
	list   *widget.VirtualList
	rows   map[widget.Key]func() gunim.Node
}

// Help shows the help over on, which is the page as it is in the window. The keys of the screen come first.
func (g *Page) Help(on gunim.Node, screen Screen, u *gunim.UI) {
	if g.wait.box != nil {
		return
	}
	h := &help{on: screen, box: widget.NewDialog("Help"), which: widget.NewSegmented("Shortcuts", "How to"), filter: widget.NewTextField(), rows: map[widget.Key]func() gunim.Node{}}
	h.list = widget.NewVirtualList(func(k widget.Key) gunim.Node { return h.rows[k]() })
	h.list.Spacing = theme.Fixed[float32](0)
	h.filter.Placeholder, h.filter.Icon, h.filter.Clearable = "Type what you want to do", icon.Search, true
	h.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { h.fill(u); return nil }
	h.which.OnChange = func(_ int, u *gunim.UI) gunim.Intent { h.fill(u); return nil }
	h.fill(nil)
	top := widget.Row(h.filter, h.which)
	top.Grow(h.filter, 1)
	top.Gap = theme.Fixed[float32](12)
	all := widget.Column(top, widget.NewSized(h.list, 0, 520))
	all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](12)
	h.box.Body, h.box.Width = all, 760
	h.box.SetButtons("Close", "")
	h.box.Keys = func(e input.Event, u *gunim.UI) bool { // the list scrolls while the keyboard stays in the filter
		k, ok := e.(input.KeyPress)
		if !ok || k.Key != input.KeyUp && k.Key != input.KeyDown && k.Key != input.KeyPageUp && k.Key != input.KeyPageDown {
			return false
		}
		return h.list.Handle(e, u)
	}
	u.Insert(on, h.box)
	u.FocusFirstLaidOut(h.filter)
}

// fill lists what fits the words typed.
func (h *help) fill(u *gunim.UI) {
	clear(h.rows)
	var order []widget.Key
	add := func(k widget.Key, make func() gunim.Node) { h.rows[k], order = make, append(order, k) }
	words := strings.Fields(strings.ToLower(h.filter.Text()))
	fits := func(text string) bool {
		text = strings.ToLower(text)
		for _, w := range words {
			if !strings.Contains(text, w) {
				return false
			}
		}
		return true
	}
	if h.which.Selected() == 0 {
		for _, here := range []bool{true, false} {
			for i, s := range keys {
				if (s.on == h.on) != here {
					continue
				}
				first := true
				for j, k := range s.keys {
					if !fits(k.Press + " " + k.Does + " " + s.where) {
						continue
					}
					if first {
						first = false
						add(widget.Key("w"+strconv.Itoa(i)), func() gunim.Node { return title(s.where) })
					}
					add(widget.Key("k"+strconv.Itoa(i)+"/"+strconv.Itoa(j)), k.row)
				}
			}
		}
	} else {
		for i, part := range strings.Split("\n"+howto, "\n# ")[1:] {
			if head, text, _ := strings.Cut(part, "\n"); fits(part) {
				add(widget.Key("h"+strconv.Itoa(i)), func() gunim.Node {
					all := widget.Column(title(head), Markdown(text, Prose{}))
					all.Cross, all.Gap = widget.CrossStretch, theme.Fixed[float32](6)
					return all
				})
			}
		}
	}
	if len(order) == 0 {
		add("none", func() gunim.Node {
			l := widget.NewLabel("Nothing here has those words")
			l.Color = widget.Placeholder
			return l
		})
	}
	h.list.SetKeys(order, u)
}

func title(words string) gunim.Node {
	l := widget.NewLabel(words)
	l.Face = widget.MediumFont
	b := widget.NewBox(l)
	b.Padding = theme.Fixed(geom.Insets{Top: 14, Bottom: 4})
	return b
}

// row shows what a key does, after the key itself.
func (k Key) row() gunim.Node {
	does := widget.NewLabel(k.Does)
	row := widget.Row(widget.NewSized(k.caps(), 200, 0), does)
	row.Grow(does, 1)
	row.Gap = theme.Fixed[float32](12)
	b := widget.NewBox(row)
	b.Padding = theme.Fixed(geom.Insets{Top: 3, Bottom: 3})
	return b
}

// caps shows the keys to press as they look on a keyboard.
func (k Key) caps() gunim.Node {
	var parts []gunim.Node
	quiet := func(words string) {
		l := widget.NewLabel(words)
		l.Color = widget.Placeholder
		parts = append(parts, l)
	}
	for i, one := range strings.Split(k.Press, " or ") {
		if i > 0 {
			quiet("or")
		}
		plus := strings.HasSuffix(one, "++")
		for _, name := range strings.Split(strings.TrimSuffix(one, "++"), "+") {
			parts = append(parts, keycap(name))
		}
		if plus {
			parts = append(parts, keycap("+"))
		}
	}
	row := widget.Row(parts...)
	row.Gap = theme.Fixed[float32](5)
	return row
}

func keycap(name string) gunim.Node {
	l := widget.NewLabel(name)
	l.Size, l.Color = widget.PaletteKeySize, widget.Ink
	b := widget.NewBox(l)
	b.Padding = theme.Fixed(geom.Insets{Left: 7, Right: 7, Top: 2, Bottom: 2})
	b.Fill, b.Edge, b.Radius = widget.PaletteKeyFill, widget.PaletteKeyEdge, widget.PaletteKeyRadius
	b.Sides = widget.EdgeTop | widget.EdgeRight | widget.EdgeBottom | widget.EdgeLeft
	return b
}

// HelpButton is the button that shows the help.
func HelpButton(show func(u *gunim.UI)) *widget.IconButton {
	b := widget.NewIconButton(icon.CircleQuestionMark, KeyHelp.Tip())
	b.KeepFocus, b.OnClick = true, func(u *gunim.UI) gunim.Intent { show(u); return nil }
	return b
}

// Types is the text that an event types, or "". A shortcut such as ? or / goes by it, since those are other keys on other
// keyboards: on a Swedish one / is Shift and 7.
func Types(e input.Event) string {
	t, _ := e.(input.TextInput)
	return t.Text
}
