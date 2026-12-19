package kit

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// Keep has a click on the selected row of g leave it selected, for the keys that work on it, where gunim would clear the
// selection. It is called once g's own OnClick is set.
func Keep(g *widget.DataGrid) {
	click, was := g.OnClick, -1
	g.OnClick = func(i int, u *gunim.UI) gunim.Intent {
		was = g.Selected()
		if click == nil {
			return nil
		}
		return click(i, u)
	}
	g.OnSelect = func(i int, u *gunim.UI) gunim.Intent {
		if i < 0 && was >= 0 {
			g.SetSelected(was, u)
		}
		was = -1
		return nil
	}
}
