package home

import (
	"fmt"
	"image/color"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/calendar"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// pause is how long someone may do nothing in a project for what comes after to still belong to what came before. In a
// month each has one line a day.
const pause = 45 * time.Minute

// mostListed is how much of what someone did then a click lists.
const mostListed = 40

// inks are the colours of people, or of projects when only one person's work shows.
var inks = []color.NRGBA{
	{R: 0x4f, G: 0x8c, B: 0xf0, A: 0xff}, {R: 0x3f, G: 0xb9, B: 0x84, A: 0xff}, {R: 0xe0, G: 0x8a, B: 0x3a, A: 0xff}, {R: 0xd9, G: 0x5c, B: 0x8a, A: 0xff},
	{R: 0x9a, G: 0x72, B: 0xe8, A: 0xff}, {R: 0x2f, G: 0xb0, B: 0xc4, A: 0xff}, {R: 0xc9, G: 0xa9, B: 0x2c, A: 0xff}, {R: 0xdb, G: 0x5f, B: 0x52, A: 0xff},
	{R: 0x7f, G: 0x9b, B: 0x4a, A: 0xff}, {R: 0x8a, G: 0x93, B: 0xa6, A: 0xff},
}

// makeCalendars makes the calendars. Nothing in them can be moved: it has happened.
func (a *Activity) makeCalendars() {
	a.days, a.month = calendar.NewDays(time.Time{}, 7), calendar.NewMonth(time.Time{})
	a.days.ScrollToHour(7, nil)
	day := func(day time.Time, u *gunim.UI) gunim.Intent {
		a.at(day)
		return a.turn(home.AsDay, u)
	}
	step := func(by int, u *gunim.UI) gunim.Intent { a.step(by, u); return nil }
	open := func(id string, box geom.Rect, u *gunim.UI) gunim.Intent {
		a.opens = id // as the menu asks for what is at its corner, which is outside the box
		a.menu.ToggleFrom(box, u)
		a.opens = ""
		return nil
	}
	a.days.OnDay, a.days.OnStep, a.days.OnOpen = day, step, open
	a.month.OnDay, a.month.OnStep, a.month.OnOpen = day, step, open
}

// mover makes the line that moves the calendar.
func (a *Activity) mover() gunim.Node {
	button := func(ic *icon.Icon, tip string, by int) *widget.IconButton {
		b := widget.NewIconButton(ic, tip)
		b.KeepFocus, b.OnClick = true, func(u *gunim.UI) gunim.Intent { a.step(by, u); return nil }
		return b
	}
	a.later = button(icon.ChevronRight, "Later (Page Down)", 1)
	a.date = calendar.NewDateField(time.Time{})
	a.date.Label = "Go to date"
	a.date.OnChange = func(day time.Time, u *gunim.UI) gunim.Intent {
		a.at(day)
		a.again(u)
		return nil
	}
	today := widget.NewButton("Today")
	today.KeepFocus, today.OnClick = true, func(u *gunim.UI) gunim.Intent { a.step(0, u); return nil }
	a.title.Face = widget.MediumFont
	line := gap(widget.Row(button(icon.ChevronLeft, "Earlier (Page Up)", -1), a.later, today, a.date, a.title, a.status, a.asking), 10)
	line.Grow(a.status, 1)
	line.Cross = widget.CrossCenter
	return line
}

// today is the day it is, and shown the one the calendar is at.
func (a *Activity) today() time.Time { return calendar.Day(a.state.Now) }

func (a *Activity) shown() time.Time {
	if a.day.IsZero() {
		return a.today()
	}
	return a.day
}

// at has the calendar be at a day, which stays today from day to day, and is never one to come.
func (a *Activity) at(day time.Time) {
	if a.day = day; !day.Before(a.today()) {
		a.day = time.Time{}
	}
}

// step goes back or forth a day, a week or a month, or with 0 to today.
func (a *Activity) step(by int, u *gunim.UI) {
	switch {
	case by == 0:
		a.day = time.Time{}
	case a.state.Layout == home.AsDay:
		a.at(calendar.AddDays(a.shown(), by))
	case a.state.Layout == home.AsWeek:
		a.at(calendar.AddDays(a.shown(), 7*by))
	default:
		a.at(calendar.MonthStart(a.shown()).AddDate(0, by+1, -1)) // its last day, so that it is seen whole
	}
	a.again(u)
}

// turn shows another layout, and has it kept.
func (a *Activity) turn(to home.Layout, u *gunim.UI) gunim.Intent {
	if a.state.Layout == to {
		a.again(u)
		return nil
	}
	from := geom.Pt(1, 0)
	if to < a.state.Layout {
		from.X = -1
	}
	had := u.HasFocus(a.Focus())
	a.state.Layout = to
	a.mode.SetSelected(int(to), u)
	a.when.SetOpen(to != home.AsList, u)
	a.again(u)
	a.pages.Show(a.page(), from, u)
	if had {
		u.FocusFirstLaidOut(a.Focus())
	}
	return Arrange{to}
}

// page is the node of the layout.
func (a *Activity) page() gunim.Node {
	switch a.state.Layout {
	case home.AsList:
		return a.listed
	case home.AsMonth:
		return a.month
	case home.AsDay, home.AsWeek:
	}
	return a.days
}

// span is the time that what has to be asked for lies in, up to tomorrow, or nothing.
func (a *Activity) span() (from, to time.Time) {
	end := calendar.AddDays(a.today(), 1)
	switch a.state.Layout {
	case home.AsList:
		if a.who == me { // the newest in each project may hold none of the user's
			return calendar.MonthStart(a.today()).AddDate(0, -1, 0), end
		}
		return from, to
	case home.AsDay:
		from = a.shown()
		to = calendar.AddDays(from, 1)
	case home.AsWeek:
		from = calendar.WeekStart(a.shown(), time.Monday)
		to = calendar.AddDays(from, 7)
	case home.AsMonth:
		from = calendar.WeekStart(calendar.MonthStart(a.shown()), time.Monday)
		to = calendar.AddDays(from, 6*7)
	}
	if to.After(end) {
		to = end
	}
	return from, to
}

// draw shows what happened in the calendar. waits says that more is to come.
func (a *Activity) draw(found []model.Event, waits bool, u *gunim.UI) {
	day := a.shown()
	gap, month := pause, a.state.Layout == home.AsMonth
	if month {
		gap = 24 * time.Hour
	}
	from, to := a.span()
	a.works = map[string]home.Work{}
	names := short(found)
	var events []calendar.Event
	n := 0
	for _, w := range home.Works(found, gap, day.Location()) {
		first, last := w[0], w[len(w)-1]
		if first.At.Before(from) || !first.At.Before(to) { // of a time shown before
			continue
		}
		if !month || first.At.Month() == day.Month() {
			n += len(w)
		}
		id := first.Who + "\n" + first.Project + "\n" + first.At.Format(time.RFC3339Nano)
		a.works[id] = w
		by, place := first.Who, path.Base(first.Project)
		if a.who != "" {
			by = first.Project
		}
		if first.Project == "" {
			place = ""
		}
		title := brief(w)
		if len(w) > 1 {
			place = strings.TrimPrefix(place+", "+count(len(w), "event"), ", ")
			if month { // whose lines are too short for more
				title = place
			}
		}
		if a.who == "" {
			title = names[first.Who] + ": " + title
		} else if len(w) == 1 {
			title = strings.ToUpper(title[:1]) + title[1:]
		}
		events = append(events, calendar.Event{ID: id, Title: title, Location: place, Start: first.At, End: last.At, Color: a.ink(by), Fixed: true})
	}
	if month {
		a.month.SetMonth(day, kit.In(a.month, u))
		a.month.SetEvents(events, kit.In(a.month, u))
	} else {
		first, days := day, 1
		if a.state.Layout == home.AsWeek {
			first, days = calendar.WeekStart(day, time.Monday), 7
		}
		a.days.SetDays(first, days, kit.In(a.days, u))
		a.days.SetEvents(events, kit.In(a.days, u))
	}
	a.title.Text = title(a.state.Layout, day)
	a.date.SetValue(day, kit.In(a.date, u))
	a.later.Disabled = !to.Before(calendar.AddDays(a.today(), 1)) || month && calendar.MonthStart(day).Equal(calendar.MonthStart(a.today()))
	switch {
	case n > 0:
		a.status.Text = count(n, "event")
	case waits:
		a.status.Text = ""
	default:
		a.status.Text = "No activity"
	}
	doing := ""
	if waits {
		doing = "Loading"
	}
	a.asking.Set(doing, kit.In(a.asking, u))
}

// title names the days of a layout that is at day.
func title(as home.Layout, day time.Time) string {
	switch as {
	case home.AsDay:
		return day.Format("Monday 2 January 2006")
	case home.AsWeek:
		first := calendar.WeekStart(day, time.Monday)
		last := calendar.AddDays(first, 6)
		_, week := first.ISOWeek()
		start := "2"
		if first.Year() != last.Year() {
			start = "2 January 2006"
		} else if first.Month() != last.Month() {
			start = "2 January"
		}
		return fmt.Sprintf("Week %d, %s – %s", week, first.Format(start), last.Format("2 January 2006"))
	case home.AsList, home.AsMonth:
	}
	return day.Format("January 2006")
}

// ink is the colour of a person or a project, which it keeps while the tab is open.
func (a *Activity) ink(of string) color.NRGBA {
	i, ok := a.inks[of]
	if !ok {
		i = len(a.inks)
		a.inks[of] = i
	}
	return inks[i%len(inks)]
}

// short are the names of those who did something as a calendar has room for them: the first ones, where no two share it.
func short(events []model.Event) map[string]string {
	out, of := map[string]string{}, map[string]string{}
	for _, e := range events {
		if _, ok := out[e.Who]; ok {
			continue
		}
		first, _, _ := strings.Cut(e.Who, " ")
		out[e.Who] = first
		if other, ok := of[first]; ok {
			out[e.Who], out[other] = e.Who, other
		}
		of[first] = e.Who
	}
	return out
}

// brief says what someone did: the one thing, or what all of it was about.
func brief(w home.Work) string {
	if len(w) == 1 {
		return line(w[0])
	}
	var about []string
	one, pushes := "", 0
	for _, e := range w {
		switch r := ref(e); {
		case r == "":
			pushes++
		case !slices.Contains(about, r):
			about = append(about, r)
			one = r + " " + e.Title
		}
	}
	switch {
	case len(about) == 1 && pushes == 0:
		return one
	case pushes == 1:
		about = append(about, "1 push")
	case pushes > 1:
		about = append(about, strconv.Itoa(pushes)+" pushes")
	}
	return strings.Join(about, ", ")
}

// line says one thing that happened, such as "merged !12 Split the dock".
func line(e model.Event) string {
	if e.IID == 0 {
		return strings.TrimSuffix(e.What+": "+e.Title, ": ")
	}
	return strings.TrimSpace(e.What + " " + ref(e) + " " + e.Title)
}

// offerWork sets the menu's items for what someone did without a longer break: a line for each thing, which opens it.
func (a *Activity) offerWork(id string) bool {
	w := a.works[id]
	if len(w) == 0 {
		return false
	}
	first, last := w[0], w[len(w)-1]
	head := first.Who
	if first.Project != "" {
		head += " in " + path.Base(first.Project)
	}
	head += ", " + first.At.Format("Monday 2 January 15:04")
	if t := last.At.Format("15:04"); t != first.At.Format("15:04") {
		head += "–" + t
	}
	begin := []widget.MenuItem{{Label: head, Caption: true}}
	if len(w) == 1 {
		return a.offerOne(first, append(begin, widget.MenuItem{Label: kit.Shorten(line(first), 90), Icon: sign(first), Disabled: true}))
	}
	m := kit.Menu{}
	m.Add(begin[0], nil)
	for i, e := range w {
		if i == mostListed {
			m.Add(widget.MenuItem{Label: "and " + strconv.Itoa(len(w)-i) + " more", Caption: true}, nil)
			break
		}
		m.Add(widget.MenuItem{Label: kit.Shorten(line(e), 90), Icon: sign(e), Hint: e.At.Format("15:04"), Disabled: a.address(e) == ""},
			func(u *gunim.UI) gunim.Intent { return a.open(e, u) })
	}
	a.acts = m.Acts
	a.menu.SetItems(m.Items)
	return true
}

// Handle implements [gunim.Handler]: the keys that the table and the calendars leave.
func (a *Activity) Handle(e input.Event, u *gunim.UI) bool {
	if kit.Types(e) == "v" {
		if in := a.turn((a.state.Layout+1)%(home.AsMonth+1), u); in != nil {
			u.Send(a, in)
		}
		return true
	}
	k, ok := e.(input.KeyPress)
	if !ok || k.Mods != 0 || a.state.Layout == home.AsList {
		return false
	}
	switch k.Key {
	case input.KeyPageUp, input.KeyLeft:
		a.step(-1, u)
	case input.KeyPageDown, input.KeyRight:
		a.step(1, u)
	case input.KeyHome:
		a.step(0, u)
	default:
		return false
	}
	return true
}
