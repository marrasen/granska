package issues

import (
	"testing"

	"github.com/marrasen/granska/internal/flow/issues"
)

// What is written stays until GitLab has it, and a refused save keeps it, with the description that is in GitLab now.
func TestKeptUntilSaved(t *testing.T) {
	var k Kept
	at, theirs := key{"a/b", 5}, "theirs"
	k.put(at, written{was: issues.Fields{Title: "t"}, now: issues.Fields{Title: "t"}})
	if k.has(at) {
		t.Fatal("kept with nothing changed")
	}
	k.put(at, written{was: issues.Fields{Title: "t"}, now: issues.Fields{Title: "t", Description: "mine"}, going: true})
	k.Settle(Saved{Project: "a/b", IID: 5, Failed: "no", Theirs: &theirs})
	if w, ok := k.get(at); !ok || w.going || w.now.Description != "mine" || w.was.Description != theirs {
		t.Fatalf("after a refusal: %+v, %v", w, ok)
	}
	k.Settle(Saved{Project: "a/b", IID: 5}) // not on its way: an answer to something else
	w, _ := k.get(at)
	w.going = true
	k.put(at, w)
	if k.Settle(Saved{Project: "a/b", IID: 5}); k.has(at) {
		t.Fatal("kept once saved")
	}
}
