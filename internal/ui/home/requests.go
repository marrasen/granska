package home

import (
	"cmp"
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
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// The parts of the table of merge requests, in order.
const (
	goOn   = "Continue"
	review = "To review"
	done   = "Reviewed"
)

// The columns of the table.
const (
	colMR = iota
	colTitle
	colProject
	colAuthor
	colBranch
	colLabels
	colComments
	colReviewers
	colReview
	colWhen
)

// Requests is a table of merge requests, of one project or of all. A double click or Enter opens one, and a right
// click offers more.
type Requests struct {
	*kit.Pane
	Project string // or "" for all
	// Tell shows a notice over the window.
	Tell func(t kit.Told, u *gunim.UI)

	state  State
	shut   map[string]bool // parts
	rows   []request
	sortBy int // a column, or -1 for the order of the list
	down   bool

	grid   *widget.DataGrid
	menu   *widget.ContextMenu
	acts   []func(u *gunim.UI) gunim.Intent
	filter *widget.TextField
	whose  *widget.Segmented
	which  *widget.Segmented
	blank  *widget.Fold
	empty  *widget.Label
	first  *kit.Doing
}

// request is a row: a part's heading, a merge request left half read, or one in the list.
type request struct {
	head  string
	count int
	item  home.Item
	left  *home.Left
}

func gap(f *widget.Flex, px float32) *widget.Flex {
	f.Gap = theme.Fixed(px)
	return f
}

// NewRequests makes the table of a project's merge requests, or with "", of all.
func NewRequests(project string) *Requests {
	r := &Requests{Project: project, shut: map[string]bool{done: true}, sortBy: -1, filter: widget.NewTextField(),
		whose: widget.NewSegmented("Everyone", "Mine", "Others'"), which: widget.NewSegmented("Open and merged", "Open", "Merged"),
		empty: label("", true), first: kit.NewDoing(true)}
	cols := []widget.GridColumn{{Title: "MR", Width: 70, Fit: true}, {Title: "Title"}, {Title: "Project", Width: 120, Fit: true},
		{Title: "Author", Width: 120, Fit: true}, {Title: "Branch", Width: 180}, {Title: "Labels", Width: 150}, {Title: "Comments", Width: 60, Fit: true, End: true},
		{Title: "Reviewers", Width: 140}, {Title: "Review", Width: 110, Fit: true}, {Title: "Updated", Width: 90, Fit: true, End: true}}
	if project != "" { // one project's has no column for it
		cols = slices.Delete(cols, colProject, colProject+1)
	}
	r.grid = widget.NewDataGrid(cols...)
	r.grid.Row, r.grid.OnActivate = r.row, r.activate
	r.grid.OnHeader = func(c int, u *gunim.UI) gunim.Intent {
		if project != "" && c >= colProject {
			c++
		}
		return r.sort(c, u)
	}
	r.grid.OnClick = func(i int, u *gunim.UI) gunim.Intent {
		if i >= 0 && i < len(r.rows) && r.rows[i].head != "" {
			return r.activate(i, u)
		}
		return nil
	}
	kit.Keep(r.grid)
	r.grid.Copy = func(i int) string {
		if a := r.address(i); a != "" {
			return a
		}
		return ""
	}
	r.menu = widget.NewContextMenu(r.grid, nil)
	r.menu.Prepare = r.prepare
	r.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(r.acts) {
			return r.acts[i](u)
		}
		return nil
	}

	r.filter.Placeholder, r.filter.Icon, r.filter.Clearable, r.filter.KeyHint = "Filter, or paste a merge request URL", icon.Search, true, "/"
	r.filter.OnChange = func(_ string, u *gunim.UI) gunim.Intent { r.fill(u); return nil }
	r.filter.OnCommit = r.commit
	r.filter.Keys = func(e input.KeyPress, u *gunim.UI) bool {
		if e.Key == input.KeyDown {
			u.Focus(r.grid)
		}
		return e.Key == input.KeyDown
	}
	again := func(_ int, u *gunim.UI) gunim.Intent { r.fill(u); return nil }
	r.whose.OnChange, r.which.OnChange, r.whose.Fit, r.which.Fit = again, again, true, true

	nothing := widget.Column(r.empty, r.first)
	nothing.Cross = widget.CrossCenter
	r.blank = widget.NewFold(nothing, true) // not the grid's Empty, which would lie over the rows as they come
	listed := widget.NewOverlay(r.menu)
	listed.Add(r.blank, widget.AtCenter, geom.Point{})
	bar := widget.Row(r.filter, r.whose, r.which)
	bar.Grow(r.filter, 1)
	top := widget.NewBox(gap(bar, 10))
	top.Padding = theme.Fixed(geom.Insets{Left: 10, Right: 10, Top: 8, Bottom: 8})
	r.Pane = kit.NewPane(listed, top, r.keys)
	return r
}

// Focus is what takes the keyboard as the pane shows.
func (r *Requests) Focus() gunim.Node { return r.grid }

// FocusFilter puts the keyboard in the filter.
func (r *Requests) FocusFilter(u *gunim.UI) { u.Focus(r.filter) }

func (r *Requests) keys(e input.KeyPress, u *gunim.UI) bool {
	if e.Key == input.KeyF && e.Mods == input.ModControl {
		u.Focus(r.filter)
		return true
	}
	return false
}

// Set shows another state.
func (r *Requests) Set(st State, u *gunim.UI) {
	r.state = st
	first := ""
	if st.Syncing && st.Synced.IsZero() && len(st.Items) == 0 {
		first = "Loading merge requests from GitLab"
	}
	r.first.Set(first, u)
	r.fill(u)
}

// mine reports whether the table shows a merge request of a project.
func (r *Requests) mine(project string) bool { return r.Project == "" || project == r.Project }

// key tells a row from the others, as rows come and go above it.
func (q request) key() string {
	if q.head != "" {
		return q.head
	}
	return fmt.Sprintf("%t %s!%d", q.left != nil, q.item.MR.Project, q.item.MR.IID)
}

// fill gives the table its rows. The row selected stays selected.
func (r *Requests) fill(u *gunim.UI) {
	was := ""
	if i := r.grid.Selected(); i >= 0 && i < len(r.rows) {
		was = r.rows[i].key()
	}
	f := Filter{Words: r.filter.Text(), Whose: r.whose.Selected(), State: r.which.Selected()}
	var left, todo, over []request
	for i := range r.state.Left {
		l := &r.state.Left[i]
		if r.mine(l.MR.Project) && f.fits(l.MR) {
			left = append(left, request{item: home.Item{MR: l.MR}, left: l})
		}
	}
	for _, i := range r.state.Items {
		if !r.mine(i.MR.Project) || !f.takes(i) {
			continue
		}
		if i.State() == home.Reviewed {
			over = append(over, request{item: i})
		} else {
			todo = append(todo, request{item: i})
		}
	}
	r.rows = r.rows[:0]
	for _, part := range []struct {
		name string
		rows []request
	}{{goOn, left}, {review, todo}, {done, over}} {
		if len(part.rows) == 0 {
			continue
		}
		if r.rows = append(r.rows, request{head: part.name, count: len(part.rows)}); !r.shut[part.name] {
			r.order(part.rows)
			r.rows = append(r.rows, part.rows...)
		}
	}
	switch {
	case len(r.state.Projects) == 0:
		r.empty.Text = "Follow a project to see its merge requests here"
	case r.state.Synced.IsZero() && r.state.Syncing:
		r.empty.Text = ""
	case r.state.Synced.IsZero():
		r.empty.Text = "Not loaded yet"
	default:
		r.empty.Text = "No merge requests"
	}
	u = kit.In(r.grid, u)
	r.grid.SetRows(len(r.rows), u)
	r.blank.SetOpen(len(r.rows) == 0, u)
	at := slices.IndexFunc(r.rows, func(q request) bool { return q.key() == was })
	switch {
	case at >= 0:
		r.grid.SetSelected(at, u)
	case len(r.rows) > 1:
		r.grid.SetSelected(1, u)
	}
	if u != nil {
		u.Invalidate()
	}
}

// order sorts the rows of a part by the column chosen.
func (r *Requests) order(rows []request) {
	if r.sortBy < 0 {
		return
	}
	by := func(a, b request) int {
		x, y := a.item.MR, b.item.MR
		switch r.sortBy {
		case colMR:
			return cmp.Or(cmp.Compare(x.Project, y.Project), cmp.Compare(x.IID, y.IID))
		case colTitle:
			return strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title))
		case colProject:
			return strings.Compare(x.Project, y.Project)
		case colAuthor:
			return strings.Compare(strings.ToLower(x.Author), strings.ToLower(y.Author))
		case colBranch:
			return strings.Compare(x.Source, y.Source)
		case colLabels:
			return strings.Compare(strings.Join(x.Labels, ","), strings.Join(y.Labels, ","))
		case colComments:
			return cmp.Compare(x.Comments, y.Comments)
		case colReviewers:
			return strings.Compare(strings.Join(x.Reviewers, ","), strings.Join(y.Reviewers, ","))
		case colReview:
			return cmp.Compare(a.item.State(), b.item.State())
		}
		return when(x).Compare(when(y))
	}
	slices.SortStableFunc(rows, func(a, b request) int {
		if r.down {
			return by(b, a)
		}
		return by(a, b)
	})
}

// sort sorts by a column, the other way round if it is sorted by it already, and back to the list's order the third
// time.
func (r *Requests) sort(c int, u *gunim.UI) gunim.Intent {
	switch {
	case r.sortBy != c:
		r.sortBy, r.down = c, c == colWhen || c == colComments
	case r.down != (c == colWhen || c == colComments):
		r.sortBy = -1
	default:
		r.down = !r.down
	}
	at := r.sortBy
	if r.Project != "" && at > colProject {
		at--
	}
	for i := range r.grid.Columns {
		r.grid.Columns[i].Sort = 0
		if i == at && r.sortBy >= 0 {
			r.grid.Columns[i].Sort = map[bool]int{false: 1, true: -1}[r.down]
		}
	}
	r.fill(u)
	return nil
}

// when is the time the last column shows.
func when(mr model.MR) time.Time {
	if mr.State == "merged" {
		return mr.Merged
	}
	return mr.Updated
}

func (r *Requests) row(i int) (widget.GridRow, bool) {
	if i < 0 || i >= len(r.rows) {
		return widget.GridRow{}, false
	}
	q := r.rows[i]
	if q.head != "" {
		ic := map[string]*icon.Icon{goOn: icon.BookOpen, review: icon.Inbox, done: icon.CircleCheck}[q.head]
		if r.shut[q.head] {
			ic = icon.ChevronRight
		}
		ink := map[string]theme.Token[color.NRGBA]{goOn: kit.Blue, review: kit.Amber, done: kit.Green}[q.head]
		return widget.GridRow{Span: true, Cells: [][]widget.GridSpan{{{Icon: ic, Ink: ink}, {Text: " " + q.head, Face: widget.MediumFont}, {Text: "  " + strconv.Itoa(q.count), Faint: true}}}}, true
	}
	mr, it := q.item.MR, q.item
	cells := make([][]widget.GridSpan, colWhen+1)
	ink := kit.Green
	ic := icon.GitPullRequest
	if mr.State == "merged" {
		ic, ink = icon.GitMerge, kit.Violet
	}
	look, sign, shade := "Not reviewed", icon.Circle, kit.Blue
	switch it.State() {
	case home.Changed:
		look, sign, shade = "Changed since", icon.RefreshCw, kit.Amber
	case home.Reviewed:
		look, sign, shade = "Reviewed", icon.CircleCheck, kit.Green
		if it.Mark != nil && it.Mark.Tested {
			look, sign = "Tested", icon.FlaskConical
		}
	}
	if q.left != nil {
		sign, shade = icon.BookOpen, kit.Blue
		look = fmt.Sprintf("%d of %d files", q.left.Viewed, q.left.Files)
	}
	cells[colMR] = []widget.GridSpan{{Icon: ic, Ink: ink, Text: "!" + strconv.Itoa(mr.IID)}}
	title := []widget.GridSpan{{Text: mr.Title, Faint: mr.Draft}}
	if mr.Conflicts {
		title = append(title, widget.GridSpan{Text: "  "}, widget.GridSpan{Icon: icon.TriangleAlert, Text: "conflicts", Ink: kit.Red})
	}
	cells[colTitle] = title
	cells[colProject] = []widget.GridSpan{{Text: path.Base(mr.Project), Faint: true}}
	cells[colAuthor] = kit.PersonSpan(mr.Author)
	cells[colBranch] = []widget.GridSpan{{Text: mr.Source, Faint: true}}
	cells[colLabels] = kit.TagSpans(mr.Labels, mr.Colours)
	if mr.Comments > 0 {
		cells[colComments] = []widget.GridSpan{{Icon: icon.MessageSquareText, Ink: kit.Teal}, {Text: " " + strconv.Itoa(mr.Comments)}}
	}
	for n, name := range mr.Reviewers {
		if n > 0 {
			cells[colReviewers] = append(cells[colReviewers], widget.GridSpan{Text: "  "})
		}
		cells[colReviewers] = append(cells[colReviewers], kit.PersonSpan(name)...)
	}
	cells[colReview] = []widget.GridSpan{{Icon: sign, Ink: shade}, {Text: " " + look}}
	t := when(mr)
	if q.left != nil {
		t = q.left.When
	}
	if !t.IsZero() {
		cells[colWhen] = []widget.GridSpan{{Text: ago(r.state.Now.Sub(t)), Faint: true}}
	}
	if r.Project != "" {
		cells = slices.Delete(cells, colProject, colProject+1)
	}
	return widget.GridRow{Cells: cells, Dim: it.State() == home.Reviewed}, true
}

// address is the merge request of a row's, or "".
func (r *Requests) address(i int) string {
	if i < 0 || i >= len(r.rows) || r.rows[i].head != "" {
		return ""
	}
	mr := r.rows[i].item.MR
	return Address(r.state.Server, mr.Project, mr.IID)
}

func (r *Requests) activate(i int, u *gunim.UI) gunim.Intent {
	if i < 0 || i >= len(r.rows) {
		return nil
	}
	if h := r.rows[i].head; h != "" {
		r.shut[h] = !r.shut[h]
		r.fill(u)
		return nil
	}
	return Open{r.address(i)}
}

// commit opens a merge request whose address was pasted, or the one that the filter left.
func (r *Requests) commit(words string, u *gunim.UI) gunim.Intent {
	if strings.Contains(words, "://") {
		return Open{strings.TrimSpace(words)}
	}
	one := -1
	for i, q := range r.rows {
		if q.head != "" {
			continue
		}
		if one >= 0 && (r.rows[one].item.MR.Project != q.item.MR.Project || r.rows[one].item.MR.IID != q.item.MR.IID) {
			one = -2
			break
		}
		one = i
	}
	if words != "" && one >= 0 {
		return Open{r.address(one)}
	}
	u.Focus(r.grid)
	return nil
}

// prepare sets the menu's items for the row right-clicked.
func (r *Requests) prepare(at geom.Point, _ *gunim.UI) bool {
	i := r.grid.RowAt(at)
	a := r.address(i)
	if a == "" {
		return false
	}
	mr := r.rows[i].item.MR
	var items []widget.MenuItem
	r.acts = r.acts[:0]
	add := func(it widget.MenuItem, do func(u *gunim.UI) gunim.Intent) {
		items, r.acts = append(items, it), append(r.acts, do)
	}
	add(widget.MenuItem{Label: "Open", Icon: icon.GitPullRequest, Hint: "Enter"}, func(*gunim.UI) gunim.Intent { return Open{a} })
	add(widget.MenuItem{Label: "Open in GitLab", Icon: icon.ExternalLink}, func(*gunim.UI) gunim.Intent { return kit.Link{URL: a, Sure: true} })
	add(widget.MenuItem{Label: "Copy link", Icon: icon.Link, Hint: "Ctrl+C"}, func(u *gunim.UI) gunim.Intent { u.SetClipboard(a); return nil })
	add(widget.MenuItem{Label: "Copy branch name", Icon: icon.GitBranch}, func(u *gunim.UI) gunim.Intent { u.SetClipboard(mr.Source); return nil })
	if mr.State == "merged" && r.rows[i].left == nil {
		add(widget.MenuItem{Label: "Hide this and earlier merged", Icon: icon.CheckCheck, Break: true}, func(u *gunim.UI) gunim.Intent { r.hide(mr, u); return nil })
	}
	r.menu.SetItems(items)
	return true
}

// hide offers to leave out a merged merge request and all that were merged before it.
func (r *Requests) hide(until model.MR, u *gunim.UI) {
	n := 0
	for _, i := range r.state.Items {
		if i.MR.State == "merged" && !i.MR.Merged.After(until.Merged) && r.mine(i.MR.Project) && i.State() != home.Reviewed {
			n++
		}
	}
	if r.Tell != nil {
		r.Tell(kit.Told{Title: "Hide " + count(n, "merge request") + "?", Kind: widget.ToastWarning,
			Body: "Hides those merged " + ago(r.state.Now.Sub(until.Merged)) + " or earlier. Nothing changes in GitLab.", Button: "Hide", Do: Clear{r.Project, until.Merged}}, u)
	}
}
