package shell

import (
	"encoding/json"
	"image/color"
	"slices"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/code"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"
)

// place is somewhere the reader was.
type place struct {
	pane string
	at   model.Spot
}

// home is where a pane stood before it was put away.
type home struct {
	to    dock.Target
	share float32 // of the split it was a side of
}

// The shares of the room that the panes on the left, the one at the bottom and the conversation start with.
const (
	left   = 0.22
	bottom = 0.28
	aside  = 0.38 // of the conversation
)

// arranged is the layout to open with: the one kept, or the usual one.
func arranged(st State) dock.Layout {
	var l dock.Layout
	if json.Unmarshal(st.Layout, &l) == nil && len(l.Windows) > 0 {
		l.Grouped = true
		l.Mend(func(pane string) bool {
			_, file := fileOf(pane)
			return pane == diffPane || pane == listPane || pane == projectPane || pane == aboutPane || pane == askPane || file && st.Mine
		})
		if len(l.Windows) == 1 && l.Node(diffPane) != nil {
			return l
		}
	}
	l = dock.NewLayout(true, listPane, projectPane)
	l.Add(diffPane, dock.Target{At: listPane, Side: dock.Right})
	l.SetShare(split(&l, diffPane), left)
	l.Add(aboutPane, dock.Target{At: diffPane, Index: 0})
	l.Show(diffPane)
	return l
}

// split is the split that a pane's group is a side of, or "".
func split(l *dock.Layout, pane string) string {
	if g := l.GroupOf(pane); g != nil {
		if p := l.Parent(g.ID); p != nil {
			return p.ID
		}
	}
	return ""
}

// arrange shows the layout as it is now, has the files in sight read, and tells the application.
func (s *Shell) arrange(u *gunim.UI) {
	s.dock.SetLayout(s.layout, u)
	for _, id := range s.dock.Shown() {
		if _, ok := fileOf(id); ok {
			s.file(id).Ask(s, u)
		}
	}
	if now := marshal(s.layout); now != s.sent {
		s.sent = now
		u.Send(s, Arranged{[]byte(now)})
	}
	u.Invalidate()
}

// focus has the keys work in a pane that shows.
func (s *Shell) focus(pane string, u *gunim.UI) {
	s.dock.SetActive(pane, u)
	n := s.pane(pane)
	if pane == searchPane {
		n = s.found.Field
		defer s.found.Field.Select(0, len(s.found.Field.Text()))
	}
	if pane == askPane {
		n = s.chat.Field
	}
	if u.HasFocus(n) {
		return
	}
	u.Insert(s.dock, s.pane(pane)) // it may be new, and is laid out only with the next frame
	u.FocusFirstLaidOut(n)
}

// changed carries out what the user did to the tabs.
func (s *Shell) changed(c dock.Change, u *gunim.UI) gunim.Intent {
	switch c := c.(type) {
	case dock.Close:
		s.close(c.ID, u)
		return nil
	case dock.Detach:
		s.dock.SetLayout(s.layout, u) // the tab goes back
		s.tell(kit.Told{Title: "Tabs can't be moved to a separate window yet", Kind: widget.ToastInfo}, u)
		return nil
	case dock.Show:
		if reads(c.ID) && c.ID != s.last {
			s.leave()
			s.last = c.ID
			defer s.enter(u)
		}
		defer s.follow(c.ID, u)
	}
	if s.layout.Apply(c) {
		s.arrange(u)
	}
	return nil
}

// note notes which pane is read in.
func (s *Shell) note() {
	if id := s.dock.Active(); reads(id) {
		s.last = id
	}
}

// where is the spot read in a pane.
func (s *Shell) where(pane string) model.Spot {
	if pane == diffPane {
		return s.diff.Where()
	}
	return s.file(pane).Where()
}

// show brings a pane to the front, and goes to a spot in it unless at is nil. A pane that was closed opens again.
func (s *Shell) show(pane string, at *model.Spot, u *gunim.UI) {
	if s.layout.Node(pane) == nil {
		s.add(pane)
	}
	s.layout.Show(pane)
	switch {
	case at == nil || *at == s.where(pane):
	case pane == diffPane:
		s.diff.Go(*at, u)
	default:
		s.file(pane).Go(*at, u)
	}
	s.arrange(u)
	s.focus(pane, u)
	if reads(pane) {
		s.last = pane
		s.reveal(u)
		s.follow(pane, u)
	}
}

// preview shows the Markdown file of a pane as it reads, beside it, and keeps the keys in the file.
func (s *Shell) preview(pane string, u *gunim.UI) {
	name, text, ok := s.file(pane).Markdown()
	if !ok {
		s.tell(kit.Told{Title: "Preview is only available for Markdown files", Kind: widget.ToastInfo}, u)
		return
	}
	s.md.Set(pane, name, text, u)
	if s.layout.Node(previewPane) == nil {
		s.add(previewPane)
	}
	s.layout.Show(previewPane)
	s.arrange(u)
}

// follow has the preview, if it is there, show the Markdown file just come to.
func (s *Shell) follow(pane string, u *gunim.UI) {
	if _, ok := fileOf(pane); !ok || s.layout.Node(previewPane) == nil {
		return
	}
	if name, text, ok := s.file(pane).Markdown(); ok {
		s.md.Set(pane, name, text, u)
	}
}

// link goes where a link in the preview leads within the project.
func (s *Shell) link(link string, u *gunim.UI) {
	from, _ := fileOf(s.md.From())
	at, heading, ok := s.tree.Follow(from.Path, link)
	if !ok || from.Outside {
		why := kit.Shorten(link, 200) + " isn't a file in this project"
		if len(s.tree.Names()) == 0 {
			why = "The project's files are still loading. Try again in a moment."
		}
		s.tell(kit.Told{Title: "Couldn't open the link", Body: why, Kind: widget.ToastInfo}, u)
		return
	}
	pane := paneOf(at)
	if at.Path == from.Path { // also as it was before the change
		pane = s.md.From()
	}
	if code.IsMarkdown(at.Path) && !s.md.Show(pane, heading, u) {
		s.tell(kit.Told{Title: "Couldn't find the heading", Body: "#" + kit.Shorten(heading, 200), Kind: widget.ToastInfo}, u)
	}
	if pane == s.md.From() && at.Line == 0 {
		return
	}
	spot := &at
	if at.Line == 0 {
		spot = nil
	}
	s.jump(pane, spot, u)
	if g := s.layout.GroupOf(previewPane); code.IsMarkdown(at.Path) && g != nil && g == s.layout.GroupOf(pane) {
		s.layout.Show(previewPane) // the file came in front of it
		s.arrange(u)
		s.focus(previewPane, u)
	}
}

// add puts a pane in the layout: a file beside the tab read in last, and any other where it was, or else in its usual place.
func (s *Shell) add(pane string) {
	l := &s.layout
	if reads(pane) {
		to := dock.Target{At: diffPane, Index: -1}
		if g := l.GroupOf(s.last); g != nil {
			to = dock.Target{At: g.ID, Index: 1 + slices.IndexFunc(g.Kids, func(n *dock.Node) bool { return n.ID == s.last })}
		}
		l.Add(pane, to)
		return
	}
	if h, ok := s.homes[pane]; ok && l.Add(pane, h.to) {
		if h.share > 0 {
			l.SetShare(split(l, pane), h.share)
		}
		return
	}
	mate := map[string]string{projectPane: listPane, listPane: projectPane}[pane]
	switch {
	case pane == aboutPane:
		l.Add(pane, dock.Target{At: diffPane, Index: 0})
	case pane == historyPane && l.Node(usesPane) != nil:
		l.Add(pane, dock.Target{At: usesPane, Index: -1})
	case pane == previewPane:
		l.Add(pane, dock.Target{At: s.last, Side: dock.Right})
		l.SetShare(split(l, pane), 0.5)
	case pane == askPane:
		l.Add(pane, dock.Target{At: s.last, Side: dock.Right})
		l.SetShare(split(l, pane), 1-aside)
	case mate != "" && l.Node(mate) != nil:
		l.Add(pane, dock.Target{At: mate, Index: -1})
	case mate != "":
		l.Add(pane, dock.Target{Side: dock.Left})
		l.SetShare(split(l, pane), left)
	default:
		l.Add(pane, dock.Target{At: s.last, Side: dock.Bottom})
		l.SetShare(split(l, pane), 1-bottom)
	}
}

// toggle shows a pane, or puts it away.
func (s *Shell) toggle(pane string, away bool, u *gunim.UI) {
	if away {
		s.close(pane, u)
		return
	}
	s.show(pane, nil, u)
}

// close takes a pane out of the layout. The diff stays.
func (s *Shell) close(pane string, u *gunim.UI) {
	l := &s.layout
	g := l.GroupOf(pane)
	if pane == diffPane || g == nil {
		return
	}
	s.leave()
	if !reads(pane) {
		s.homes[pane] = homeOf(l, pane)
	}
	l.Remove(pane)
	next := s.last
	if pane == s.last {
		if g = l.Node(g.ID); g != nil {
			next = g.Front
		} else { // the pane went with its last tab, so back to the one read in before
			for _, p := range s.way[:s.at+1] {
				if l.Shows(p.pane) {
					next = p.pane
				}
			}
		}
	}
	delete(s.files, pane)
	if !l.Shows(next) {
		next = l.Shown(0)[0]
	}
	s.arrange(u)
	s.focus(next, u)
	if s.last = diffPane; reads(next) {
		s.last = next
	}
}

// homeOf is where a pane stands.
func homeOf(l *dock.Layout, pane string) home {
	g := l.GroupOf(pane)
	if len(g.Kids) > 1 {
		i := slices.IndexFunc(g.Kids, func(n *dock.Node) bool { return n.ID == pane })
		return home{to: dock.Target{At: g.ID, Index: i}}
	}
	p := l.Parent(g.ID)
	if p == nil {
		return home{}
	}
	i := slices.IndexFunc(p.Kids, func(n *dock.Node) bool { return n.ID == g.ID })
	side := [2]dock.Side{dock.Left, dock.Right}[i]
	if p.Kind == dock.Column {
		side = [2]dock.Side{dock.Top, dock.Bottom}[i]
	}
	return home{dock.Target{At: p.Kids[1-i].ID, Side: side}, p.Share}
}

// beside moves a tab to the other pane with code, or into a new one to the right if there is none.
func (s *Shell) beside(pane string, u *gunim.UI) {
	l := &s.layout
	g := l.GroupOf(pane)
	to := dock.Target{At: g.ID, Side: dock.Right}
	for _, id := range l.Items() {
		if o := l.GroupOf(id); reads(id) && o != g {
			to = dock.Target{At: o.ID, Index: -1}
		}
	}
	if to.Side != dock.Into && len(g.Kids) == 1 {
		s.tell(kit.Told{Title: "Open another file first to split the view", Kind: widget.ToastInfo}, u)
		return
	}
	l.Move(pane, to)
	s.arrange(u)
	s.focus(pane, u)
}

// reveal shows in the project tree the file that is read.
func (s *Shell) reveal(u *gunim.UI) {
	if at, ok := fileOf(s.last); ok && !at.Outside {
		s.tree.Reveal(at.Path, u)
	}
}

// jump goes to another place, as [Shell.show] does, and keeps the way back.
func (s *Shell) jump(pane string, at *model.Spot, u *gunim.UI) { s.going(pane, func() {}, at, u) }

// going is [Shell.jump] to a pane that goes there by itself.
func (s *Shell) going(pane string, goThere func(), at *model.Spot, u *gunim.UI) {
	s.note()
	s.leave()
	goThere()
	s.show(pane, at, u)
	s.enter(u)
}

// leave keeps where the reader is, before they go elsewhere.
func (s *Shell) leave() {
	here := place{s.last, s.where(s.last)}
	if s.at < 0 || s.way[s.at].pane != here.pane {
		s.way = append(s.way[:s.at+1], here)
		s.at++
	}
	s.way[s.at] = here
}

// enter notes a place just come to.
func (s *Shell) enter(u *gunim.UI) {
	here := place{s.last, s.where(s.last)}
	if was := s.way[s.at]; was.pane != here.pane || was.at.Path != here.at.Path || was.at.Old != here.at.Old || was.at.Line != here.at.Line {
		s.way = append(s.way[:s.at+1], here)
		s.at++
	}
	if more := len(s.way) - 200; more > 0 {
		s.way = slices.Delete(s.way, 0, more)
		s.at -= more
	}
	s.reveal(u)
	s.arrows()
}

// step goes back to the place before, or forward again.
func (s *Shell) step(forward bool, u *gunim.UI) {
	s.note()
	s.leave()
	to := s.at - 1
	if forward {
		to = s.at + 1
	}
	if to >= 0 && to < len(s.way) {
		s.at = to
		s.show(s.way[to].pane, &s.way[to].at, u)
	}
	s.arrows()
	u.Invalidate()
}

// dim is the ink of an arrow that leads nowhere. A disabled button would do, but fades through a layer of its own, which
// in every frame took as much as all else together.
var dim = theme.Fixed(color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0x80})

// arrows dims the arrows that lead nowhere.
func (s *Shell) arrows() {
	s.back.Ink, s.forward.Ink = dim, dim
	if s.at > 0 {
		s.back.Ink = theme.Token[color.NRGBA]{}
	}
	if s.at+1 < len(s.way) {
		s.forward.Ink = theme.Token[color.NRGBA]{}
	}
}

// tabMenu offers to close the tab clicked with the second button, and others of its bar.
func (s *Shell) tabMenu() *widget.ContextMenu {
	m := widget.NewContextMenu(s.dock, nil)
	var on string // the tab clicked
	tabs := func() (ids []string, at int) {
		if g := s.layout.GroupOf(on); g != nil {
			for _, k := range g.Kids {
				ids = append(ids, k.ID)
			}
		}
		return ids, slices.Index(ids, on)
	}
	shut := func(ids []string) bool {
		return slices.ContainsFunc(ids, func(id string) bool { return id != diffPane })
	}
	m.Prepare = func(at geom.Point, u *gunim.UI) bool {
		on = ""
		for _, id := range s.layout.Items() {
			if r, ok := s.dock.TabRect(id); ok && r.Contains(at) {
				on = id
			}
		}
		ids, i := tabs()
		if i < 0 {
			return false
		}
		others := slices.Delete(slices.Clone(ids), i, i+1)
		m.SetItems([]widget.MenuItem{{Label: "Close", Hint: "Ctrl+W", Disabled: on == diffPane},
			{Label: "Close others", Disabled: !shut(others)},
			{Label: "Close to the left", Disabled: !shut(ids[:i])},
			{Label: "Close to the right", Disabled: !shut(ids[i+1:])},
			{Label: "Close all", Disabled: !shut(ids), Break: true}})
		return true
	}
	m.OnPick = func(pick int, u *gunim.UI) gunim.Intent {
		ids, i := tabs()
		if i < 0 {
			return nil
		}
		gone := [][]string{{on}, slices.Delete(slices.Clone(ids), i, i+1), ids[:i], ids[i+1:], ids}[pick]
		for _, id := range gone {
			s.close(id, u)
		}
		return nil
	}
	return m
}
