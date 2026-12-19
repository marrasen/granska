package issues

import (
	"fmt"
	"strconv"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"
)

// family shows an issue's child items, and in up, for above its title, what it is a child item of. Each opens with a
// double click or Enter, and the parent with a click.
type family struct {
	*widget.Fold
	up     *widget.Fold
	parent *widget.Link
	title  *widget.Label
	failed *widget.Label
	fails  *widget.Fold
	grid   *widget.DataGrid
	has    *widget.Fold

	is     model.Family
	colour map[string]string
}

func newFamily(open func(r model.Relative, u *gunim.UI) gunim.Intent) *family {
	f := &family{parent: widget.NewLink(""), title: label("", false), failed: label("", false)}
	f.parent.Icon = icon.CornerLeftUp
	f.parent.OnClick = func(u *gunim.UI) gunim.Intent {
		if f.is.Parent == nil {
			return nil
		}
		return open(*f.is.Parent, u)
	}
	f.up = widget.NewFold(f.parent, false)
	f.title.Face = widget.MediumFont
	f.failed.Color, f.failed.MaxLines, f.failed.Selectable = widget.FieldError, 3, true
	f.fails = widget.NewFold(f.failed, false)
	f.grid = widget.NewDataGrid(widget.GridColumn{Title: "Issue", Width: 60, Fit: true}, widget.GridColumn{Title: "Title"},
		widget.GridColumn{Title: "Labels", Fit: true, Width: 1}, widget.GridColumn{Title: "Assignees", Fit: true, Width: 1})
	f.grid.NoHeader, f.grid.Row = true, f.row
	f.grid.OnActivate = func(i int, u *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(f.is.Kids) {
			return nil
		}
		return open(f.is.Kids[i], u)
	}
	kit.Keep(f.grid)
	f.has = widget.NewFold(&few{f}, false)
	col := gap(widget.Column(f.title, f.fails, f.has), 4)
	col.Cross, col.PartGaps = widget.CrossStretch, true
	f.Fold = widget.NewFold(col, false)
	return f
}

// set shows another family.
func (f *family) set(is model.Family, colour map[string]string, u *gunim.UI) {
	f.is, f.colour = is, colour
	if p := is.Parent; p != nil {
		f.parent.Text = "#" + strconv.Itoa(p.IID) + " " + p.Title
		if p.Elsewhere != "" {
			f.parent.Text = p.Elsewhere + " " + p.Title
		}
	}
	f.up.SetOpen(is.Parent != nil, u)
	closed := 0
	for _, k := range is.Kids {
		if k.State == "closed" {
			closed++
		}
	}
	if f.title.Text = "Child items"; len(is.Kids) > 0 {
		f.title.Text = fmt.Sprintf("Child items · %d of %d closed", closed, len(is.Kids))
	}
	if is.Failed != "" {
		f.failed.Text = "Couldn't load the child items. " + kit.Shorten(is.Failed, 200)
	}
	f.fails.SetOpen(is.Failed != "", u)
	f.grid.SetRows(len(is.Kids), held(f.grid, u))
	f.has.SetOpen(len(is.Kids) > 0, u)
	f.SetOpen(len(is.Kids) > 0 || is.Failed != "", u)
}

func (f *family) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(f.is.Kids) {
		return widget.GridRow{}, false
	}
	k := f.is.Kids[i]
	ic, ink := icon.CircleDot, kit.Green
	if k.State == "closed" {
		ic, ink = icon.CircleCheck, kit.Violet
	}
	name := "#" + strconv.Itoa(k.IID)
	if k.Elsewhere != "" {
		name = k.Elsewhere
	}
	var who []widget.GridSpan
	for n, p := range k.Assignees {
		if n > 0 {
			who = append(who, widget.GridSpan{Text: "  "})
		}
		who = append(who, kit.PersonSpan(p.Name)...)
	}
	return widget.GridRow{Cells: [][]widget.GridSpan{{{Icon: ic, Ink: ink, Text: name}}, {{Text: k.Title}}, kit.TagSpans(k.Labels, f.colour), who},
		Dim: k.State == "closed"}, true
}

// few gives the table of child items the room of its rows, up to some, and it scrolls for the rest.
type few struct{ f *family }

// Children implements [gunim.Composite].
func (s *few) Children() []gunim.Node { return []gunim.Node{s.f.grid} }

// Layout implements [gunim.Node].
func (s *few) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	const most = 6.5 // the half row shows that there are more
	size := geom.Sz(c.Max.W, min(float32(len(s.f.is.Kids)), most)*widget.GridRowHeight.Get(f.Theme))
	kids.At(0).Layout(gunim.Tight(size))
	kids.At(0).Place(geom.Point{})
	return size
}

// Paint implements [gunim.Node].
func (s *few) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}
