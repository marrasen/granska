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

// Drafts are what is written of issues in a window and not saved, until granska closes. An issue is written in its own
// tab, and a new one in a tab of its own.
type Drafts struct {
	On   gunim.Node // the window's page, for asking
	Tell func(t kit.Told, u *gunim.UI)
	// Made shows an issue just made, in place of the tab it was written in.
	Made func(project string, iid int, u *gunim.UI)

	kept map[key]*written
	open map[key]*editor // where each is written now
}

// has reports whether there is something written of an issue.
func (d *Drafts) has(k key) bool { return d.kept[k] != nil }

// keep keeps what is written while it differs from what there was.
func (d *Drafts) keep(k key, w *written) {
	if d.kept == nil {
		d.kept = map[key]*written{}
	}
	if same(w.was, w.now) && !w.going {
		delete(d.kept, k)
	} else {
		d.kept[k] = w
	}
}

func same(a, b issues.Fields) bool {
	return a.Title == b.Title && a.Description == b.Description && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Assignees, b.Assignees) && a.Milestone == b.Milestone
}

// Saved tells how it went, where it was written if that still shows.
func (d *Drafts) Saved(s Saved, u *gunim.UI) {
	k := key{s.Project, s.IID}
	w := d.kept[k]
	if w == nil || !w.going {
		return
	}
	w.going = false
	e := d.open[k]
	here := e != nil && e.w == w && u.Holds(e)
	if s.Failed == "" { // a new one stays busy until its tab shows the issue made
		delete(d.kept, k)
		switch name := "#" + strconv.Itoa(s.Made); {
		case s.Partly != "":
			d.Tell(kit.Told{Title: "Saved, but not all of it", Body: s.Partly, Kind: widget.ToastWarning}, u)
		case s.Made != 0:
			d.Tell(kit.Told{Title: "Issue " + name + " created", Kind: widget.ToastInfo}, u)
		}
		switch {
		case s.Made != 0 && d.Made != nil:
			delete(d.open, k)
			d.Made(s.Project, s.Made, u)
		case here:
			e.leave(u)
		}
		return
	}
	if s.Theirs != nil {
		w.was.Description = *s.Theirs
	}
	if here {
		e.busy(false, u)
		e.wrong.Text = s.Failed
		e.failed.SetOpen(true, u)
		u.Invalidate()
		return
	}
	d.Tell(kit.Told{Title: "Couldn't save the issue", Body: s.Failed + ". Your text is kept: open the issue to edit it again", Kind: widget.ToastError}, u)
}

// editor is where an issue is written, in its tab: one that is there, or with no IID a new one. What was written before and
// not saved is there again. Ctrl+Enter in it saves, and Escape leaves it while nothing is changed.
type editor struct {
	*widget.Scroll
	drafts *Drafts
	key    key
	w      *written
	left   func(u *gunim.UI) // shows the issue again, or closes the tab of a new one

	title  *widget.TextField
	words  *widget.TextArea
	labels *labels
	person *widget.Dropdown
	stone  *widget.Dropdown
	save   *widget.Button
	cancel *widget.Button
	wrong  *widget.Label
	failed *widget.Fold
	doing  *kit.Doing
}

func newEditor(d *Drafts, project string, iid int, was issues.Fields, c Choices, left func(u *gunim.UI)) *editor {
	e := &editor{drafts: d, key: key{project, iid}, left: left}
	w := d.kept[e.key]
	if w == nil {
		w = &written{was: was, now: was}
	}
	e.w = w
	e.title, e.words = widget.NewTextField(), widget.NewTextArea()
	e.title.Placeholder = "Title"
	e.words.Rows, e.words.MaxRows, e.words.Placeholder = 12, 40, "Description. Markdown is supported"
	e.labels = newLabels(c.Colours, func(now []string) { w.now.Labels = now; e.keep() })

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
	e.person, e.stone = widget.NewDropdown(people), widget.NewDropdown(stones)
	e.person.TypeToFind, e.stone.TypeToFind, e.person.MaxWidth, e.stone.MaxWidth = true, true, 320, 320
	e.person.SetSelected(p, nil)
	e.stone.SetSelected(s, nil)
	e.title.SetText(w.now.Title, nil)
	e.words.SetText(w.now.Description, nil)
	e.labels.set(w.now.Labels, nil)

	e.title.OnChange = func(t string, _ *gunim.UI) gunim.Intent { w.now.Title = t; e.title.Problem = ""; e.keep(); return nil }
	e.words.OnChange = func(t string, _ *gunim.UI) gunim.Intent { w.now.Description = t; e.keep(); return nil }
	e.person.OnChange = func(i int, _ *gunim.UI) gunim.Intent { w.now.Assignees = who[i]; e.keep(); return nil }
	e.stone.OnChange = func(i int, _ *gunim.UI) gunim.Intent { w.now.Milestone = which[i]; e.keep(); return nil }

	e.wrong = label("", false)
	e.wrong.Color, e.wrong.MaxLines, e.wrong.Selectable = widget.FieldError, 8, true
	e.failed, e.doing = widget.NewFold(e.wrong, false), kit.NewDoing(false)
	ok := "Create issue"
	if iid != 0 {
		ok = "Save changes"
	}
	e.save, e.cancel = widget.NewButton(ok), widget.NewButton("Cancel")
	e.save.Kind, e.save.Tooltip = widget.ButtonPrimary, "Ctrl+Enter"
	e.save.OnClick = e.send
	e.cancel.OnClick = func(u *gunim.UI) gunim.Intent { e.quit(u); return nil }
	buttons := gap(widget.Row(e.save, e.cancel, e.doing), 8)
	buttons.Cross = widget.CrossCenter
	rows := widget.NewForm().Add("Title", e.title).Add("Description", e.words).Add("Labels", e.labels).Add("Assignee", e.person).Add("Milestone", e.stone)
	col := widget.Column(rows, e.failed, buttons)
	col.Cross, col.Gap, col.PartGaps = widget.CrossStretch, theme.Fixed[float32](12), true
	box := widget.NewBox(col)
	box.Padding = theme.Fixed(geom.Insets{Left: 18, Right: 18, Top: 14, Bottom: 18})
	e.Scroll = widget.NewScroll(box)
	if d.open == nil {
		d.open = map[key]*editor{}
	}
	d.open[e.key] = e
	e.busy(w.going, nil)
	return e
}

// Focus is the field the keyboard goes to.
func (e *editor) Focus() gunim.Node { return e.title }

func (e *editor) keep() { e.drafts.keep(e.key, e.w) }

// busy has nothing more written while it is on its way.
func (e *editor) busy(on bool, u *gunim.UI) {
	words := ""
	if on {
		words = "Saving in GitLab"
	}
	e.title.Disabled, e.words.Disabled, e.labels.add.Disabled, e.person.Disabled, e.stone.Disabled = on, on, on, on, on
	e.save.Disabled, e.cancel.Disabled = on, on
	e.doing.Set(words, u)
}

func (e *editor) send(u *gunim.UI) gunim.Intent {
	w := e.w
	if w.going {
		return nil
	}
	if strings.TrimSpace(w.now.Title) == "" {
		e.title.Problem = "Enter a title"
		u.Focus(e.title)
		u.Invalidate()
		return nil
	}
	if same(w.was, w.now) && e.key.iid != 0 { // nothing to save
		e.leave(u)
		return nil
	}
	w.going = true
	e.keep()
	e.failed.SetOpen(false, u)
	e.busy(true, u)
	return Save{e.key.project, e.key.iid, w.was, w.now}
}

// quit leaves the editor and forgets what was written, after asking if anything was.
func (e *editor) quit(u *gunim.UI) {
	if e.w.going {
		return
	}
	if !e.drafts.has(e.key) {
		e.leave(u)
		return
	}
	box := widget.NewDialog("Discard your changes?")
	words := label("What you wrote here will be lost.", false)
	words.MaxLines = 3
	box.Body, box.Danger = words, true
	box.SetButtons("Discard", "Keep editing")
	box.OnAccept = func(u *gunim.UI) gunim.Intent {
		if !e.w.going {
			delete(e.drafts.kept, e.key)
			e.leave(u)
		}
		return nil
	}
	u.Insert(e.drafts.On, box)
}

// leave shows what is written no more.
func (e *editor) leave(u *gunim.UI) {
	if e.drafts.open[e.key] == e {
		delete(e.drafts.open, e.key)
	}
	e.left(u)
}

// KeyFirst implements [gunim.KeyFirst].
func (e *editor) KeyFirst(k input.KeyPress, u *gunim.UI) bool {
	switch {
	case (k.Key == input.KeyEnter || k.Key == input.KeyKPEnter) && (k.Mods.Has(input.ModControl) || k.Mods.Has(input.ModSuper)):
		if !k.Repeat {
			if in := e.send(u); in != nil {
				u.Send(e, in)
			}
		}
	case k.Key == input.KeyEscape && k.Mods == 0 && !e.drafts.has(e.key) && !e.w.going:
		e.leave(u)
	default:
		return false
	}
	return true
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
