package kit

import (
	"testing"
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// What was written is there until GitLab has it: after it was refused, and after the dialog was closed. The answer about one
// comment is never taken for another's.
func TestComposeKeepsWords(t *testing.T) {
	g := NewPage(widget.NewLabel(""))
	w, u := gunimtest.Show(t, geom.Sz(900, 700), &g)
	pass := func() {
		for range 30 {
			w.Frame(time.Second / 60)
		}
	}
	press := func(k input.Key, m input.Mods) { w.Input(input.KeyPress{Key: k, Mods: m}); pass() }
	one, two := Topic{Title: "One", Remark: model.Remark{Thread: "1"}}, Topic{Title: "One", Remark: model.Remark{Thread: "2"}}
	g.Compose(&g, one, u)
	pass()
	w.Input(input.TextInput{Text: "long words"})
	press(input.KeyEnter, input.ModControl)
	press(input.KeyEnter, input.ModControl) // not twice
	var said Say
	var draft Draft // the application hears of the words before they are sent
	for said.Key == "" {
		switch in := (<-w.Client().Intents()).Intent.(type) {
		case Draft:
			draft = in
		case Say:
			said = in
		}
	}
	if draft.Key != said.Key || draft.Text != "long words" {
		t.Errorf("the draft is %+v", draft)
	}
	if said.Body != "long words" || said.Thread != "1" {
		t.Fatalf("sent %+v", said)
	}
	g.Said(Said{Key: said.Key, Failed: "no"}, u)
	press(input.KeyEscape, 0)
	g.Compose(&g, two, u)
	pass()
	w.Input(input.TextInput{Text: "others"})
	g.Said(Said{Key: said.Key, Failed: "no"}, u)
	if g.say.box == nil || g.say.words.Text() != "others" {
		t.Error("the answer about one comment changed another")
	}
	press(input.KeyEscape, 0)
	g.Compose(&g, one, u)
	pass()
	if got := g.say.words.Text(); got != "long words" {
		t.Errorf("%q is left of what was written", got)
	}
	press(input.KeyEnter, input.ModControl)
	w.Input(input.TextInput{Text: " and more"}) // while the first are on their way
	g.Said(Said{Key: said.Key, There: true}, u)
	if g.say.box == nil || g.say.drafts[said.Key] != "long words and more" {
		t.Error("words written while others were sent are gone")
	}
	press(input.KeyEnter, input.ModControl)
	g.Said(Said{Key: said.Key, There: true}, u)
	pass()
	if g.say.box != nil || g.say.drafts[said.Key] != "" {
		t.Error("what was sent is still to be sent")
	}
	more := 0
	for len(w.Client().Intents()) > 0 {
		if _, ok := (<-w.Client().Intents()).Intent.(Say); ok {
			more++
		}
	}
	if more != 2 {
		t.Errorf("sent %d more, not 2", more)
	}
}
