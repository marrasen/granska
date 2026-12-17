// Package kit is what the screens share.
package kit

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"
)

// In is u while n is in the window, and else nothing: widgets take that for a change that nobody sees, and gunim has no place
// for what is put into a node that isn't there.
func In(n gunim.Node, u *gunim.UI) *gunim.UI {
	if u != nil && !u.Holds(n) {
		return nil
	}
	return u
}

// Page is a whole screen, which fades in as it comes and out as it goes. A screen embeds it.
type Page struct {
	in    *anim.Float
	inner gunim.Node
	wait  waiting
	say   composing
}

// NewPage makes a page of what is on the screen.
func NewPage(inner gunim.Node) Page { return Page{in: anim.NewFloat(0), inner: inner} }

// Children implements [gunim.Composite].
func (g *Page) Children() []gunim.Node { return []gunim.Node{g.inner} }

// Step implements [gunim.Animator].
func (g *Page) Step(dt time.Duration) bool { return g.in.Step(dt) }

// Transition implements [gunim.Transitioner].
func (g *Page) Transition(p gunim.Presence, f gunim.Frame) bool {
	switch p {
	case gunim.Entering:
		g.in.Animate(1, widget.Settle.Get(f.Theme))
	case gunim.Exiting:
		g.in.Animate(0, widget.Quick.Get(f.Theme))
	case gunim.Present:
	}
	return !g.in.Active()
}

// Layout implements [gunim.Node].
func (g *Page) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	for i := range kids.Len() { // the page, and a dialog over it
		kids.At(i).Layout(gunim.Tight(c.Max))
		kids.At(i).Place(geom.Point{})
	}
	return c.Max
}

// Paint implements [gunim.Node].
func (g *Page) Paint(p *paint.Painter, _ gunim.Frame, box geom.Size, kids gunim.Children) {
	if in := g.in.Value(); in < 1 {
		defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: max(0, in), Clip: true})()
	}
	for i := range kids.Len() {
		kids.At(i).Paint(p)
	}
}
