package shell

import (
	"slices"

	"github.com/marrasen/gunim/widget/dock"
)

// beside is the part of the room that a board keeps as an issue opens beside it.
const beside = 0.58

// Aside is the pane to the right of a tab's, if that has nothing but issues, or nil.
func Aside(l *dock.Layout, tab string) *dock.Node {
	g := l.GroupOf(tab)
	if g == nil {
		return nil
	}
	p := l.Parent(g.ID)
	if p == nil || p.Kind != dock.Row || p.Kids[0] != g || p.Kids[1].Kind != dock.Group {
		return nil
	}
	if slices.ContainsFunc(p.Kids[1].Items(), func(id string) bool { what, _, _ := ParseTab(id); return what != issueTab }) {
		return nil
	}
	return p.Kids[1]
}

// PutAside puts a tab in a split to the right of tab by, unless it is open somewhere else than in front of by. last is the one that was put there before, or "": the new
// one takes its place if it is still there, or if it is unknown, that of the only one there.
func PutAside(l *dock.Layout, id, by, last string) bool {
	if g := l.GroupOf(id); g != nil {
		if g != l.GroupOf(by) {
			return false
		}
		l.Show(by) // which id leaves to
	}
	g := Aside(l, by)
	if g == nil {
		if !l.Add(id, dock.Target{At: by, Side: dock.Right}) {
			return false
		}
		if p := l.Parent(l.GroupOf(id).ID); p != nil {
			l.SetShare(p.ID, beside)
		}
		return true
	}
	if last == "" && len(g.Kids) == 1 {
		last = g.Kids[0].ID
	}
	at := slices.IndexFunc(g.Kids, func(n *dock.Node) bool { return n.ID == last })
	if at < 0 {
		return l.Add(id, dock.Target{At: g.ID, Index: -1})
	}
	return l.Add(id, dock.Target{At: g.ID, Index: at}) && l.Remove(last)
}

// Replace puts tab id in the place of tab was, which closes.
func Replace(l *dock.Layout, was, id string) bool {
	g := l.GroupOf(was)
	if g == nil || l.Node(id) != nil {
		return false
	}
	at := slices.IndexFunc(g.Kids, func(n *dock.Node) bool { return n.ID == was })
	return l.Add(id, dock.Target{At: g.ID, Index: at}) && l.Remove(was)
}
