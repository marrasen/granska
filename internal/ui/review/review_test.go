package review

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
)

// Pressing v quickly goes through the files one by one, also while the view still glides. No file is skipped or taken back.
func TestViewingQuickly(t *testing.T) {
	was := strings.Repeat("a line\n", 60)
	var c review.Change
	for i := range 5 {
		name := fmt.Sprintf("dir/%d.go", i)
		c.Files = append(c.Files, review.File{OldText: was, NewText: "first\n" + was, File: diff.File{Old: name, New: name, Status: 'M', Added: 1,
			Hunks: []diff.Hunk{{NewTo: 1}}}})
	}
	s := New("diff", c)
	s.Tell, s.Front = func(kit.Told, *gunim.UI) {}, func(*gunim.UI) {}
	w, u := gunimtest.Show(t, geom.Sz(1000, 600), s.Pane)
	u.Focus(s.view)
	press := func(k input.Key, m input.Mods) { w.Input(input.KeyPress{Key: k, Mods: m}) }
	for i := range 5 {
		if at := s.view.TopFile(); at != i {
			t.Fatalf("file %d is at the top after %d presses", at, i)
		}
		press(input.KeyV, 0)
		w.Frame(16 * time.Millisecond)
	}
	for i := range 5 {
		if e := <-w.Client().Intents(); e.Intent != (Viewed{i, true}) {
			t.Errorf("told of %v, want file %d viewed", e.Intent, i)
		}
	}
	// A selection that ends before a line's first letter leaves that line out of the reference.
	press(input.KeyX, 0)
	press(input.KeyHome, 0)
	press(input.KeyK, 0)
	press(input.KeyX, 0)
	s.view.ShowFile(s.view.TopFile(), u)
	press(input.KeyDown, input.ModShift)
	press(input.KeyDown, input.ModShift)
	press(input.KeyY, 0)
	if text, _ := w.Offscreen().Clipboard(); !strings.Contains(text, ":1-2 at commit") {
		t.Errorf("copied %q", text)
	}
}
