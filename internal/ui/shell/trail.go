package shell

import (
	"slices"

	"github.com/marrasen/gunim/widget/dock"
)

// Trail is the tabs in the order they came to the front, so that closing one leads back to the one before it rather than
// to its neighbour.
type Trail struct{ came, shown []string }

// Note notes the tabs that came to the front since the last time.
func (t *Trail) Note(l *dock.Layout) {
	var shown []string
	for _, w := range l.Windows {
		shown = append(shown, l.Shown(w.ID)...)
	}
	for _, id := range shown {
		if !slices.Contains(t.shown, id) {
			t.came = append(slices.DeleteFunc(t.came, func(was string) bool { return was == id }), id)
		}
	}
	t.came = slices.DeleteFunc(t.came, func(id string) bool { return l.Node(id) == nil })
	t.shown = shown
}

// Leave brings the tab that was in front before tab id to the front of its pane, as id is about to go from there.
func (t *Trail) Leave(l *dock.Layout, id string) {
	g := l.GroupOf(id)
	if g == nil || g.Front != id {
		return
	}
	for _, was := range slices.Backward(t.came) {
		if was != id && l.GroupOf(was) == g {
			l.Show(was)
			return
		}
	}
}
