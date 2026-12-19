package issues

import (
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Save asks for an issue to be changed in GitLab from what it Was to what it is Now, or with no IID for a new one. It is
// answered with [Saved].
type Save struct {
	Project  string
	IID      int
	Was, Now issues.Fields
}

// Saved tells how that went. What was written stays until it is in GitLab.
type Saved struct {
	Project string
	IID     int // as it was asked for
	Made    int // the number of the new issue
	Failed  string
	Theirs  *string // the description there is in GitLab now, if it isn't what the user began with
	Partly  string  // what GitLab left out, if it is there all the same
}

// Choices are what an issue may be given.
type Choices struct {
	Colours map[string]string // the labels, by name
	People  []model.Person
	Stones  []model.Milestone
}

// key tells what is written from the rest: a project and an issue, or 0 for a new one.
type key struct {
	project string
	iid     int
}

// written is what the user has made of an issue and not saved.
type written struct {
	was, now issues.Fields
	going    bool // on its way
}

// Forms is the dialog where issues are written in a window, and what is written there and not saved.
type Forms struct {
	On   gunim.Node // the window's page, as a tab has no place for a dialog
	Tell func(t kit.Told, u *gunim.UI)

	kept map[key]*written
	key  key
	box  *widget.Dialog // or nil

	title  *widget.TextField
	words  *widget.TextArea
	labels *labels
	person *widget.Dropdown
	stone  *widget.Dropdown
	wrong  *widget.Label
	failed *widget.Fold
	doing  *kit.Doing
}

// Open has the user write an issue, in a dialog: one that is there, or with no IID a new one. What they wrote before and
// didn't save is there again.
func (f *Forms) Open(project string, iid int, was issues.Fields, c Choices, u *gunim.UI) {
	if f.box != nil {
		return
	}
	if f.kept == nil {
		f.kept = map[key]*written{}
	}
	f.key = key{project, iid}
	w, again := f.kept[f.key]
	if !again {
		w = &written{was: was, now: was}
	}
	name, ok := "New issue", "Create"
	if iid != 0 {
		name, ok = "Edit #"+strconv.Itoa(iid), "Save"
	}
	f.box = widget.NewDialog(name)
	f.title, f.words = widget.NewTextField(), widget.NewTextArea()
	f.title.Placeholder = "Title"
	f.words.Rows, f.words.MaxRows, f.words.Placeholder = 8, 16, "Description. Markdown is supported"
	f.labels = newLabels(c.Colours, func(now []string) { w.now.Labels = now; f.keep(w) })

	people := []widget.MenuItem{{Label: "Unassigned", Swatch: color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}}}
	who := [][]int{nil}
	all := slices.Clone(c.People)
	slices.SortFunc(all, func(a, b model.Person) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	for _, p := range all {
		people = append(people, widget.MenuItem{Label: p.Name, Swatch: kit.Tint(p.Name)})
		who = append(who, []int{p.ID})
	}
	person := func(ids []int) int {
		i := slices.IndexFunc(who, func(o []int) bool { return slices.Equal(o, ids) })
		if i < 0 { // several, or somebody who has left
			var names []string
			for _, id := range ids {
				n := "#" + strconv.Itoa(id)
				if j := slices.IndexFunc(c.People, func(p model.Person) bool { return p.ID == id }); j >= 0 {
					n = c.People[j].Name
				}
				names = append(names, n)
			}
			i, who, people = len(who), append(who, ids), append(people, widget.MenuItem{Label: strings.Join(names, ", ")})
		}
		return i
	}
	stones := []widget.MenuItem{{Label: "No milestone"}}
	which := []int{0}
	for _, m := range c.Stones {
		stones, which = append(stones, widget.MenuItem{Label: m.Title, Hint: m.Due}), append(which, m.ID)
	}
	stone := func(id int) int {
		i := slices.Index(which, id)
		if i < 0 { // one that is closed
			i, which, stones = len(which), append(which, id), append(stones, widget.MenuItem{Label: "Current milestone"})
		}
		return i
	}
	person(w.was.Assignees)
	stone(w.was.Milestone)
	p, s := person(w.now.Assignees), stone(w.now.Milestone)
	f.person, f.stone = widget.NewDropdown(people), widget.NewDropdown(stones)
	f.person.TypeToFind, f.stone.TypeToFind, f.person.MaxWidth, f.stone.MaxWidth = true, true, 320, 320
	f.person.SetSelected(p, nil)
	f.stone.SetSelected(s, nil)
	fill := func(x issues.Fields, u *gunim.UI) {
		f.title.SetText(x.Title, u)
		f.words.SetText(x.Description, u)
		f.labels.set(x.Labels, u)
	}
	fill(w.now, nil)

	f.title.OnChange = func(t string, _ *gunim.UI) gunim.Intent { w.now.Title = t; f.title.Problem = ""; f.keep(w); return nil }
	f.words.OnChange = func(t string, _ *gunim.UI) gunim.Intent { w.now.Description = t; f.keep(w); return nil }
	f.person.OnChange = func(i int, _ *gunim.UI) gunim.Intent { w.now.Assignees = who[i]; f.keep(w); return nil }
	f.stone.OnChange = func(i int, _ *gunim.UI) gunim.Intent { w.now.Milestone = which[i]; f.keep(w); return nil }

	f.wrong = label("", false)
	f.wrong.Color, f.wrong.MaxLines, f.wrong.Selectable = widget.FieldError, 8, true
	f.failed, f.doing = widget.NewFold(f.wrong, false), kit.NewDoing(false)
	rows := widget.NewForm().Add("Title", f.title).Add("Description", f.words).Add("Labels", f.labels).Add("Assignee", f.person).Add("Milestone", f.stone)
	col := widget.Column(rows, f.failed, f.doing)
	col.Cross, col.Gap, col.PartGaps = widget.CrossStretch, theme.Fixed[float32](10), true
	send := func(u *gunim.UI) gunim.Intent { return f.send(w, u) }
	f.box.Body = &sends{col, func() []gunim.Node {
		return []gunim.Node{f.title, f.words, f.labels.add, f.person, f.stone}
	}, func(u *gunim.UI) {
		if in := send(u); in != nil {
			u.Send(f.On, in)
		}
	}}
	f.box.Width, f.box.StayOpen, f.box.GrowDown = 720, true, true
	f.box.SetButtons(ok, "Cancel")
	if again && !w.going {
		f.box.AddAction("Discard draft", func(u *gunim.UI) gunim.Intent {
			w.was, w.now = was, was
			fill(was, u)
			f.person.SetSelected(slices.IndexFunc(who, func(o []int) bool { return slices.Equal(o, was.Assignees) }), u)
			f.stone.SetSelected(max(0, slices.Index(which, was.Milestone)), u)
			delete(f.kept, f.key)
			f.failed.SetOpen(false, u)
			return nil
		})
	}
	f.busy(w.going, nil)
	f.box.OnAccept = send
	f.box.OnDismiss = func(*gunim.UI) gunim.Intent { f.box = nil; return nil }
	u.Insert(f.On, f.box)
	u.FocusFirstLaidOut(f.title)
}

// keep keeps what is written while it differs from what there was.
func (f *Forms) keep(w *written) {
	if same(w.was, w.now) {
		delete(f.kept, f.key)
	} else {
		f.kept[f.key] = w
	}
}

func same(a, b issues.Fields) bool {
	return a.Title == b.Title && a.Description == b.Description && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Assignees, b.Assignees) && a.Milestone == b.Milestone
}

// busy has nothing more written while it is on its way.
func (f *Forms) busy(on bool, u *gunim.UI) {
	words := ""
	if on {
		words = "Saving in GitLab"
	}
	f.title.Disabled, f.words.Disabled, f.labels.add.Disabled, f.person.Disabled, f.stone.Disabled = on, on, on, on, on
	f.box.OK().Disabled = on
	f.doing.Set(words, u)
}

func (f *Forms) send(w *written, u *gunim.UI) gunim.Intent {
	if f.box == nil || w.going {
		return nil
	}
	if strings.TrimSpace(w.now.Title) == "" {
		f.title.Problem = "Enter a title"
		u.Focus(f.title)
		u.Invalidate()
		return nil
	}
	if same(w.was, w.now) && f.key.iid != 0 { // nothing to save
		f.close(u)
		return nil
	}
	w.going, f.kept[f.key] = true, w
	f.failed.SetOpen(false, u)
	f.busy(true, u)
	return Save{f.key.project, f.key.iid, w.was, w.now}
}

func (f *Forms) close(u *gunim.UI) {
	f.box.Close(u)
	f.box = nil
}

// Saved tells how it went, in the window where it was written.
func (f *Forms) Saved(s Saved, u *gunim.UI) {
	k := key{s.Project, s.IID}
	w := f.kept[k]
	if w == nil || !w.going {
		return
	}
	w.going = false
	here := f.box != nil && f.key == k
	if here {
		f.busy(false, u)
	}
	if s.Failed == "" {
		delete(f.kept, k)
		if here {
			f.close(u)
		}
		switch name := "#" + strconv.Itoa(s.Made); {
		case s.Partly != "":
			f.Tell(kit.Told{Title: "Saved, but not all of it", Body: s.Partly, Kind: widget.ToastWarning}, u)
		case s.Made != 0:
			f.Tell(kit.Told{Title: "Issue " + name + " created", Kind: widget.ToastInfo}, u)
		}
		return
	}
	if s.Theirs != nil {
		w.was.Description = *s.Theirs
	}
	if here {
		f.wrong.Text = s.Failed
		f.failed.SetOpen(true, u)
		u.Invalidate()
		return
	}
	f.Tell(kit.Told{Title: "Couldn't save the issue", Body: s.Failed + ". Your text is kept: open the form again", Kind: widget.ToastError}, u)
}

// sends is the dialog's body. Ctrl+Enter in it saves.
type sends struct {
	*widget.Flex
	fields func() []gunim.Node
	send   func(u *gunim.UI)
}

// Focusables are what Tab goes through, before the dialog's buttons.
func (s *sends) Focusables() []gunim.Node { return s.fields() }

// KeyFirst implements [gunim.KeyFirst].
func (s *sends) KeyFirst(e input.KeyPress, u *gunim.UI) bool {
	enter := (e.Key == input.KeyEnter || e.Key == input.KeyKPEnter) && (e.Mods.Has(input.ModControl) || e.Mods.Has(input.ModSuper))
	if enter && !e.Repeat {
		s.send(u)
	}
	return enter
}

// labels are the ones an issue has, each with a cross that takes it off, and a button that lists them all.
type labels struct {
	*widget.Flex
	chips   *row
	add     *widget.Button
	find    *widget.Palette
	colours map[string]string
	on      []string
	offered []string
	changed func(now []string)
}

func newLabels(colours map[string]string, changed func(now []string)) *labels {
	l := &labels{chips: newRow(), add: widget.NewButton("Edit labels"), find: widget.NewPalette(), colours: colours, changed: changed}
	l.Flex = widget.Row(l.chips, l.add)
	l.Cross = widget.CrossCenter
	l.Grow(l.chips, 1)
	l.add.Icon, l.add.Small, l.add.Ghost = icon.Tags, true, true
	l.find.Placeholder = "Find a label"
	l.find.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		l.toggle(l.offered[i], u)
		return nil
	}
	l.add.OnClick = func(u *gunim.UI) gunim.Intent {
		l.offered = l.offered[:0]
		var items []widget.PaletteItem
		for _, name := range slices.Sorted(maps.Keys(l.colours)) {
			l.offered = append(l.offered, name)
			items = append(items, widget.PaletteItem{Title: name, Icon: icon.Tags, Key: widget.Key(name), Checked: slices.Contains(l.on, name)})
		}
		l.find.Status = ""
		if len(items) == 0 {
			l.find.Status = "No labels in this project"
		}
		at, _ := u.Bounds(l.add)
		l.find.Open(l.add, geom.Rect{Max: at.Size().Point()}, u)
		l.find.SetItems(items, u)
		return nil
	}
	return l
}

// toggle puts a label on, or takes it off.
func (l *labels) toggle(name string, u *gunim.UI) {
	on := slices.DeleteFunc(slices.Clone(l.on), func(o string) bool { return o == name })
	if len(on) == len(l.on) {
		on = append(on, name)
	}
	l.set(on, u)
	l.changed(on)
}

func (l *labels) set(on []string, u *gunim.UI) {
	l.on = on
	chips := make([]gunim.Node, len(on))
	for i, name := range on {
		c := widget.NewChip("", name)
		dot := widget.NewStatusDot(widget.Placeholder)
		if ink, ok := kit.Hex(l.colours[name]); ok {
			dot.Ink = theme.Fixed(ink)
		}
		c.Lead = dot
		c.OnRemove = func(u *gunim.UI) gunim.Intent {
			l.toggle(name, u)
			return nil
		}
		chips[i] = c
	}
	l.chips.set(chips, u)
}
