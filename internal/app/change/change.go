// Package change is a window with a change open in it: a merge request, or two commits of a repository on this computer.
// Each window has its own goroutine, its own language servers and its own conversation. What the windows share, such
// as the list of merge requests and the settings, comes through a [Host].
package change

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/flow/home"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/store"
	askui "github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/review"
	"github.com/marrasen/granska/internal/ui/shell"
)

// Host is what the windows share with the rest of the application. Its functions may be called from any goroutine.
type Host struct {
	Store store.Store
	Theme theme.Theme
	Icons []image.Image
	Notes *Notes
	// Clones lets one window at a time open its change, so that no two write to one clone.
	Clones *sync.Mutex
	// Home is the list of merge requests and the GitLab it reads, or nils while there is none.
	Home func() (*home.Flow, *lab.Lab)
	// Keep changes the settings and saves them.
	Keep func(func(*store.Settings)) error
	// Adopt has the list follow a project whose merge request opened, from a GitLab that may not be the list's yet.
	Adopt func(from *lab.Lab, p model.Project)
	// Marked says a merge request's mark changed, for the list to show it.
	Marked func()
	// List brings the list of merge requests to the front.
	List func()
	// Refused says GitLab refused the token, for the start screen to ask for another.
	Refused func()
	// Compare opens what changed between two commits of a repository in a window of its own.
	Compare func(dir string, c kit.Compare)
}

// Request is what a window is to open.
type Request struct {
	Address  string   // a merge request
	Token    string   // a new token for its server, or "" for the one kept
	Local    []string // or a repository's folder and two commits
	Title    string
	Settings store.Settings
	After    <-chan struct{} // closed once a window with the same change open before has let go of its files
	Measure  io.Writer       // measure the window, write it here, and close it
	Shot     string          // save a picture of the window here, and close it
}

// Window is a window with a change in it.
type Window struct {
	host     *Host
	client   gunim.Client
	window   *gunim.Window
	o        Request
	settings store.Settings
	ctx      context.Context
	done     chan struct{}
	closing  atomic.Bool // the window has closed, and lets go of its files

	screen  string // "opening" or "shell"
	id      gunim.ID
	screens int
	loading shell.Loading
	later   chan func()
	opened  chan opened
	stop    context.CancelFunc // ends the work on what is being opened
	turn    int

	work
	end  context.CancelFunc // ends the work on the change that is open
	last chan struct{}      // closed once the change before has let go of its files

	looked    chan looked
	lookTurn  int
	lookStop  context.CancelFunc // ends the lookup at hand
	restStop  context.CancelFunc // ends the one for the name the pointer rests on
	storyStop context.CancelFunc // ends the listing of a file's commits, when another is asked for
	again     func()             // the last question once more, when a download may give it a better answer

	fetching  string // what is said of the download at hand, or nothing
	fetched   chan fetched
	fetchStop context.CancelFunc
}

// work is a change ready to show and to look around in.
type work struct {
	review    *flow.Flow
	browse    *browse.Flow
	chat      *ask.Flow
	repo      repo.Repo
	mr        model.MR // with its own base, also when only what changed since a review is shown
	project   model.Project
	from      *lab.Lab // nil for a local repository
	said      review.About
	discussed int  // counts the times that it was asked for
	marking   bool // the mark is being set or taken back
}

// opened is the end of opening a change, or word of how far it has come.
type opened struct {
	turn  int
	doing kit.Progress
	work
	err       error
	needToken bool
}

// Open opens a window and the change in it. It returns at once; the window shows how far the opening has come.
func Open(ctx context.Context, g *gunim.App, h *Host, r Request) (*Window, error) {
	size := geom.Sz(1500, 950)
	gw, err := g.NewWindow(gunim.WindowOptions{Title: r.Title, Size: size, Root: widget.NewSurface(), Theme: h.Theme, Icons: h.Icons,
		PlaceFile: filepath.Join(h.Store.Dir, "change-window.json"), ZoomKeys: true, Class: "granska"})
	if err != nil {
		return nil, err
	}
	shell.Register(gw)
	shell.RegisterOpening(gw)
	none := func() {}
	w := &Window{host: h, client: gw.Client(), window: gw, o: r, settings: r.Settings, done: make(chan struct{}), later: make(chan func(), 16),
		opened: make(chan opened, 16), stop: none, end: none, last: make(chan struct{}), looked: make(chan looked), lookStop: none,
		restStop: none, storyStop: none, fetched: make(chan fetched), fetchStop: none}
	close(w.last)
	w.loading.Progress = kit.Progress{Title: r.Title, Doing: "Preparing", Share: -1}
	if err := w.turnTo("opening", w.loading); err != nil {
		w.client.Close()
		return nil, err
	}
	go w.serve(ctx)
	return w, nil
}

// Done is closed once the window has closed and let go of its files.
func (w *Window) Done() <-chan struct{} { return w.done }

// Closing reports whether the window has closed, though it may still be letting go of its files.
func (w *Window) Closing() bool { return w.closing.Load() }

// Front brings the window to the front.
func (w *Window) Front() { w.client.ToFront() }

// Close closes the window.
func (w *Window) Close() { w.client.Close() }

// Synced tells the window the list of merge requests has been read again.
func (w *Window) Synced() {
	w.post(func() {
		if w.review != nil && w.from != nil {
			w.stand(w.ctx)
		}
	})
}

// post has the window's goroutine do something, unless the window has closed.
func (w *Window) post(do func()) {
	go func() {
		select {
		case w.later <- do:
		case <-w.done:
		}
	}()
}

func (w *Window) serve(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	w.ctx = ctx
	defer close(w.done)
	defer func() {
		w.closing.Store(true)
		cancel()
		w.stop()
		w.end()
		w.leave()
		w.endLooking()
		<-w.last
	}()
	w.begin(ctx)
	for {
		select {
		case <-ctx.Done():
			w.client.Close()
			return
		case e, ok := <-w.client.Intents():
			if !ok {
				return
			}
			w.hear(ctx, e.Intent)
		case l := <-w.looked:
			if l.turn == w.lookTurn {
				w.arrive(l)
			}
		case f := <-w.fetched:
			w.arrived(f)
		case do := <-w.later:
			do()
		case d := <-w.opened:
			if d.turn == w.turn {
				w.show(ctx, d)
			}
		}
	}
}

// begin opens what was asked for.
func (w *Window) begin(ctx context.Context) {
	if w.o.Local != nil {
		w.open(ctx, cmp.Or(w.o.Title, "Comparing the commits"), func(ctx context.Context, _ func(kit.Progress)) (work, error) { return w.local(ctx, w.o.Local) })
		return
	}
	w.openMR(ctx, w.o.Address, w.o.Token)
}

// apart does work that takes a while on its own, and then what it returns here, with the rest.
func (w *Window) apart(ctx context.Context, do func() func()) {
	go func() {
		then := do()
		select {
		case w.later <- then:
		case <-ctx.Done():
		}
	}()
}

// turnTo shows another screen in the place of the one there.
func (w *Window) turnTo(screen string, state any) error {
	was := w.id
	w.screens++
	w.screen, w.id = screen, gunim.ID(screen+strconv.Itoa(w.screens))
	err := w.client.Mount(gunim.Root, w.id, screen, state, screen)
	if was != "" {
		err = errors.Join(err, w.client.Unmount(was))
	}
	return err
}

// refresh tells the screen how the opening stands.
func (w *Window) refresh() {
	if w.screen == "opening" {
		_ = w.client.Update(w.id, w.loading)
		return
	}
	w.tell(w.loading.Progress)
	if w.loading.Failed != "" {
		w.tell(kit.Told{Title: "Couldn't load the changes", Body: kit.Shorten(w.loading.Failed, 600), Kind: widget.ToastError})
		w.loading.Failed = ""
	}
}

func (w *Window) hear(ctx context.Context, in gunim.Intent) {
	if w.review != nil && (w.hearCode(ctx, in) || w.hearMark(ctx, in) || w.hearChat(ctx, in)) {
		return
	}
	switch in := in.(type) {
	case kit.Stop:
		w.giveUp()
		if w.review == nil {
			w.client.Close()
			return
		}
	case shell.Retry:
		w.begin(ctx)
	case shell.CloseWindow:
		w.client.Close()
		return
	case kit.Link:
		Link(w.client, in, w.settings.Server, func(t kit.Told) { w.say(t) })
		return
	case review.Viewed:
		if w.review != nil {
			w.unkept("viewed files", w.review.SetViewed(in.File, in.On))
		}
		return
	case review.Split:
		w.settings.Split = in.On
		w.unkept("the diff view setting", w.host.Keep(func(s *store.Settings) { s.Split = in.On }))
		return
	case shell.Arranged:
		if w.review == nil || w.o.Measure != nil || w.o.Shot != "" {
			return
		}
		w.unkept("the tab layout", w.host.Store.SetLayout(w.mr, in.Layout))
		return
	case shell.Browse:
		_ = w.client.OpenLink(w.mr.URL)
		return
	case shell.Reading:
		w.reading(in)
		return
	case shell.Leave:
		w.host.List()
		return
	default:
		return
	}
	w.refresh()
}

// unkept tells that something can't be written down on this computer. The user can go on all the same.
func (w *Window) unkept(what string, err error) {
	if err != nil {
		w.say(kit.Told{Title: "Couldn't save " + what, Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
	}
}

// Link opens an address from a text that somebody else wrote. Any but the user's own GitLab is asked about first, since a
// click on an address sends it, and it may hold something that isn't for others.
func Link(c gunim.Client, in kit.Link, server string, say func(kit.Told)) {
	u, err := url.Parse(in.URL)
	if err != nil {
		return
	}
	if home, _ := url.Parse(server); !in.Sure && (home == nil || home.Host != u.Host) {
		say(kit.Told{Title: "Open " + u.Host + "?", Body: kit.Shorten(in.URL, 400), Kind: widget.ToastInfo, Button: "Open", Do: kit.Link{URL: in.URL, Sure: true}})
		return
	}
	if err := c.OpenLink(in.URL); err != nil {
		say(kit.Told{Title: "Couldn't open the browser", Body: err.Error(), Kind: widget.ToastWarning})
	}
}

// reading keeps where the user is in the merge request.
func (w *Window) reading(in shell.Reading) {
	h, _ := w.host.Home()
	if w.review == nil || w.from == nil || h == nil || w.review.Change.Since {
		return
	}
	w.unkept("your reading position", h.Leave(home.Left{MR: w.mr, At: in.At, Viewed: in.Viewed, Files: in.Files}))
}

// giveUp stops what is being opened.
func (w *Window) giveUp() {
	w.stop()
	w.turn++
	w.loading.Progress = kit.Progress{}
}

// leave lets go of the change that is open.
func (w *Window) leave() {
	w.giveUp()
	w.loading.Failed = ""
	w.end()
	w.lookStop()
	w.restStop()
	w.endFetch()
	if w.browse != nil {
		done, before, b, c := make(chan struct{}), w.last, w.browse, w.chat
		w.last = done
		go func() { // apart, as it waits for a lookup to end
			c.Close()
			b.Close()
			<-before
			close(done)
		}()
	}
	w.work = work{}
}

func (w *Window) show(ctx context.Context, d opened) {
	if d.review == nil {
		w.loading.Progress = d.doing
		if d.err != nil {
			w.loading.Failed = d.err.Error()
			if d.needToken {
				w.loading.Failed += ". Paste a new token in the main window's settings, then retry."
				w.host.Refused()
			}
		}
		w.refresh()
		return
	}
	w.leave()
	w.work = d.work
	w.loading = shell.Loading{}
	select {
	case <-w.last:
		w.chat.Load()
	default: // the one before may be about the same, and has its last words to keep
		go func(last chan struct{}) {
			<-last
			d.chat.Load()
		}(w.last)
	}
	if w.from != nil {
		w.host.Adopt(w.from, w.project)
	}
	of := Topic(w.mr)
	st := shell.State{Change: d.review.Change, Split: w.settings.Split, Standing: w.standing(), Drafts: w.host.Notes.Drafts(of), Going: w.host.Notes.Going(of),
		Chat: askui.State{View: d.chat.View(), Mind: ask.Kept(w.settings.Model, w.settings.Effort), URL: w.mr.URL, Draft: w.host.Notes.Drafts(of)[askui.DraftKey]}}
	if w.o.Measure == nil && w.o.Shot == "" { // those want the usual layout
		st.Layout, st.Mine, _ = w.host.Store.Layout(w.mr) // one that can't be read is made anew
		if h, _ := w.host.Home(); h != nil && !d.review.Change.Since {
			st.At, _ = h.Spot(w.mr)
		}
	}
	if err := w.turnTo("shell", st); err != nil {
		w.client.Close()
		return
	}
	ctx, w.end = context.WithCancel(ctx)
	if b, last := d.browse, w.last; slices.ContainsFunc(d.review.Change.Files, func(f flow.File) bool { return b.Knows(f.Path()) }) {
		go func() {
			<-last
			_ = b.Prepare(ctx) // what goes wrong is told when it is needed
		}()
	}
	go w.listed(ctx, d.browse)
	w.discuss(ctx)
	if h, _ := w.host.Home(); w.from != nil && h != nil {
		was := w.work
		w.apart(ctx, func() func() {
			err := h.Look(ctx, was.project, was.mr) // without an answer it stands as one not marked, as before
			return func() {
				if err == nil && w.review == was.review {
					w.tell(w.standing())
				}
			}
		})
	}
	go func() {
		err := review.Colour(ctx, d.review.Change, func(c review.Coloured) error { return w.client.Patch("shell", c) })
		if w.o.Measure != nil && err == nil {
			err = w.measure(ctx, d.review.Change)
		}
		if w.o.Shot != "" && err == nil {
			err = errors.Join(Pause(ctx, time.Second), w.shoot(ctx))
		}
		if w.o.Measure != nil || w.o.Shot != "" {
			if err != nil {
				fmt.Fprintln(os.Stderr, "granska:", err)
			}
			w.client.Close()
		}
	}()
}

// discuss has the shell show the description, the commits and the comments, once they are read.
func (w *Window) discuss(ctx context.Context) {
	was, about := w.work, w.said
	about.Failed = ""
	w.discussed++
	turn := w.discussed
	w.apart(ctx, func() func() {
		if was.from != nil {
			was.from.About(ctx, was.project.ID, was.mr.IID, &about)
		}
		if all, err := was.repo.Commits(ctx, was.mr.Base, was.mr.Head); err == nil {
			about.Commits = all
		} else {
			about.Failed = strings.TrimSpace(about.Failed + "\nCouldn't read the commits. " + err.Error())
		}
		return func() {
			if w.review == was.review && turn == w.discussed { // else one that began later knows more
				w.said = about
				w.tell(about)
			}
		}
	})
}

// open does work apart from the window and shows what comes of it. The title says what is being opened.
func (w *Window) open(ctx context.Context, title string, do func(ctx context.Context, say func(kit.Progress)) (work, error)) {
	w.giveUp()
	turn, after := w.turn, w.o.After
	ctx, w.stop = context.WithCancel(ctx)
	w.loading = shell.Loading{Progress: kit.Progress{Title: title, Doing: "Preparing", Share: -1}}
	w.refresh()
	tell := func(d opened) {
		d.turn = turn
		select {
		case w.opened <- d:
		case <-ctx.Done():
		}
	}
	go func() {
		if after != nil {
			select {
			case <-after:
			case <-ctx.Done():
				return
			}
		}
		say := func(p kit.Progress) {
			p.Title = title
			tell(opened{doing: p})
		}
		var (
			got work
			err error
		)
		if !w.host.Clones.TryLock() {
			say(kit.Progress{Doing: "Waiting for another merge request to finish opening", Share: -1})
			w.host.Clones.Lock()
		}
		if ctx.Err() == nil {
			got, err = do(ctx, say)
		} else {
			err = ctx.Err()
		}
		w.host.Clones.Unlock()
		tell(opened{work: got, err: err, needToken: lab.Refused(err)})
	}()
}

// endLooking ends the lookups and the servers that answer them.
func (w *Window) endLooking() {
	w.lookStop()
	w.restStop()
	w.fetchStop()
	if w.browse != nil {
		w.chat.Close()
		w.browse.Close()
	}
}

func (w *Window) shoot(ctx context.Context) error {
	img, err := w.client.Shot(ctx)
	if err != nil {
		return err
	}
	f, err := os.Create(w.o.Shot)
	if err != nil {
		return err
	}
	return errors.Join(png.Encode(f, img), f.Close())
}

// Notes are what the user has written about each merge request and not sent yet, and what is on its way, for as long
// as granska runs. A merge request's window shows them again when it opens anew.
type Notes struct {
	mu            sync.Mutex
	drafts, going map[string]map[string]string // by topic, then by the draft's key
}

// NewNotes makes an empty set.
func NewNotes() *Notes {
	return &Notes{drafts: map[string]map[string]string{}, going: map[string]map[string]string{}}
}

// Drafts are a merge request's, by the topic that names it.
func (n *Notes) Drafts(of string) map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.drafts[of])
}

// Going are those on their way to GitLab.
func (n *Notes) Going(of string) map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.going[of])
}

// Draft keeps a draft, or forgets it when it is empty.
func (n *Notes) Draft(of string, d kit.Draft) {
	n.mu.Lock()
	defer n.mu.Unlock()
	set(n.drafts, of, d.Key, d.Text)
}

// Send says a draft is on its way, and Sent that it is no longer.
func (n *Notes) Send(of, key, body string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	set(n.going, of, key, body)
}

// Sent forgets the one on its way, and the draft too if it still says the same, which then has got there.
func (n *Notes) Sent(of, key, body string, there bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	set(n.going, of, key, "")
	if there && strings.TrimSpace(n.drafts[of][key]) == body { // else there are newer words
		set(n.drafts, of, key, "")
	}
}

func set(m map[string]map[string]string, of, key, text string) {
	if m[of] == nil {
		m[of] = map[string]string{}
	}
	if m[of][key] = text; text == "" {
		delete(m[of], key)
	}
}

// Client is the window's, for the application to drive it, as a test does.
func (w *Window) Client() gunim.Client { return w.client }
