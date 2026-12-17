package kit

import (
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// What is over soon shows no dialog. Work given up shows none again, though word of it still comes in.
func TestWait(t *testing.T) {
	g := NewPage(widget.NewLabel(""))
	w, u := gunimtest.Show(t, geom.Sz(800, 600), &g)
	at := func(share float32) Progress { return Progress{Title: "Opening", Doing: "Downloading", Share: share} }
	pass := func() {
		for range 30 {
			w.Frame(time.Second / 60)
		}
	}
	g.Wait(&g, at(-1), u)
	g.Wait(&g, Progress{}, u)
	pass()
	if g.wait.box != nil {
		t.Fatal("a dialog shows for work that is over")
	}
	g.Wait(&g, at(-1), u)
	g.Wait(&g, at(0.5), u)
	pass()
	if g.wait.box == nil || g.wait.box.Value() != 0.5 {
		t.Fatal("no dialog shows half of the work done")
	}
	w.Input(input.KeyPress{Key: input.KeyEscape})
	g.Wait(&g, at(0.6), u)
	pass()
	if g.wait.box != nil {
		t.Error("the dialog came back after Escape")
	}
	if e := <-w.Client().Intents(); e.Intent != (Stop{}) {
		t.Errorf("Escape sent %v", e.Intent)
	}
}
