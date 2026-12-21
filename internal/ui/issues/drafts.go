package issues

import (
	"slices"
	"strconv"
	"sync"

	"github.com/marrasen/granska/internal/flow/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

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

func same(a, b issues.Fields) bool {
	return a.Title == b.Title && a.Description == b.Description && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Assignees, b.Assignees) && a.Milestone == b.Milestone
}

// Kept is what is written of issues and not saved, until granska closes, and which are to be written as their tabs show.
// Every window has the same, as a tab may move to another. Its methods may be called from any goroutine.
type Kept struct {
	mu     sync.Mutex
	drafts map[key]written
	asked  map[key]Start
	begun  map[string]Start // what the new issue of each project began with
}

func (k *Kept) get(at key) (written, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	w, ok := k.drafts[at]
	return w, ok
}

func (k *Kept) has(at key) bool {
	_, ok := k.get(at)
	return ok
}

// put keeps what is written while it differs from what there was, or is on its way.
func (k *Kept) put(at key, w written) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.drafts == nil {
		k.drafts = map[key]written{}
	}
	if same(w.was, w.now) && !w.going {
		delete(k.drafts, at)
	} else {
		k.drafts[at] = w
	}
}

func (k *Kept) drop(at key) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.drafts, at)
}

// Ask has an issue written as its tab shows, or with no IID a new one, which begins as s says.
func (k *Kept) Ask(project string, iid int, s Start) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.asked == nil {
		k.asked, k.begun = map[key]Start{}, map[string]Start{}
	}
	k.asked[key{project, iid}] = s
	if iid == 0 {
		k.begun[project] = s
	}
}

// Take is what an issue was asked to be written with, once.
func (k *Kept) Take(project string, iid int) (Start, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s, ok := k.asked[key{project, iid}]
	delete(k.asked, key{project, iid})
	return s, ok
}

// Begun is what the new issue of a project began with.
func (k *Kept) Begun(project string) Start {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.begun[project]
}

// Prune forgets what was asked for issues whose tabs aren't open.
func (k *Kept) Prune(open func(project string, iid int) bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for at := range k.asked {
		if !open(at.project, at.iid) {
			delete(k.asked, at)
		}
	}
}

// Settle notes how a save went, as GitLab answers it: what is saved is forgotten, and what isn't stays, with the
// description that is in GitLab now if somebody changed it.
func (k *Kept) Settle(s Saved) {
	k.mu.Lock()
	defer k.mu.Unlock()
	at := key{s.Project, s.IID}
	w, ok := k.drafts[at]
	if !ok || !w.going {
		return
	}
	w.going = false
	switch {
	case s.Failed == "":
		delete(k.drafts, at)
		return
	case s.Theirs != nil:
		w.was.Description = *s.Theirs
	}
	k.drafts[at] = w
}

// Drafts are what is written of issues in a window: an issue in its own tab, and a new one in a tab of its own.
type Drafts struct {
	*Kept
	Win  int        // the window's
	On   gunim.Node // the window's page, for asking
	Tell func(t kit.Told, u *gunim.UI)
	// Made shows an issue just made, in place of the tab it was written in.
	Made func(project string, iid int, u *gunim.UI)

	open map[key]*editor // where each is written now
}

// Saved tells how it went, in the window whose tab it was written in, once [Kept.Settle] has noted it.
func (d *Drafts) Saved(s Saved, u *gunim.UI) {
	if s.Win != d.Win {
		return
	}
	k := key{s.Project, s.IID}
	e := d.open[k]
	here := e != nil && e.w.going
	var shows *gunim.UI
	if here {
		e.w.going, shows = false, kit.In(e, u)
	}
	if s.Failed == "" {
		switch name := "#" + strconv.Itoa(s.Made); {
		case s.Partly != "":
			d.Tell(kit.Told{Title: "Saved, but not all of it", Body: s.Partly, Kind: widget.ToastWarning}, u)
		case s.Made != 0:
			d.Tell(kit.Told{Title: "Issue " + name + " created", Kind: widget.ToastInfo}, u)
		}
		switch {
		case s.Made != 0 && d.Made != nil: // the new one stays busy until its tab shows the issue made
			delete(d.open, k)
			d.Made(s.Project, s.Made, u)
		case here:
			e.leave(shows)
		}
		return
	}
	if here {
		if s.Theirs != nil {
			e.w.was.Description = *s.Theirs
		}
		e.busy(false, shows)
		e.wrong.Text = s.Failed
		e.failed.SetOpen(true, shows)
		if shows != nil {
			u.Invalidate()
			return
		}
	}
	d.Tell(kit.Told{Title: "Couldn't save the issue", Body: s.Failed + ". Your text is kept: open the issue to edit it again", Kind: widget.ToastError}, u)
}
