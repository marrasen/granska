// Package app connects the parts, the flows and the screens. It decides nothing about merge requests.
package app

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/app/board"
	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/flow/home"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/logo"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/store"
	askui "github.com/marrasen/granska/internal/ui/ask"
	homeui "github.com/marrasen/granska/internal/ui/home"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/review"
	"github.com/marrasen/granska/internal/ui/shell"
	"github.com/marrasen/granska/internal/ui/start"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"
)

// Options are what the command line asks for.
type Options struct {
	Address string    // a merge request to open, or nothing for the start screen
	Local   []string  // a local repository's folder and two commits to compare, instead
	Shot    string    // save a picture here once the change has shown for a moment, and end
	Measure io.Writer // measure the window while it shows the change, write it here, and end
}

type app struct {
	client   gunim.Client
	window   *gunim.Window
	store    store.Store
	settings store.Settings
	state    start.State
	screen   string // start, home, issues or shell
	id       gunim.ID
	screens  int // counts those shown
	opened   chan opened
	stop     context.CancelFunc // ends the work on what is being opened
	opening  string             // the address of it, or nothing
	free     chan struct{}      // closed once the work before has ended, so that no two write to one clone
	turn     int                // counts what was asked to be opened, so that an answer come too late is known
	later    chan func()        // what is to be done here once something done apart is over
	o        Options

	lab     *lab       // GitLab, or nil before there is a token
	home    *home.Flow // the list of its merge requests, or nil with it
	syncing bool
	resync  bool         // once more, as a project came meanwhile
	board   *board.Board // the issues of a project, while they show

	work                    // the change that is open, if review isn't nil
	end  context.CancelFunc // ends the work on it
	last chan struct{}      // closed once the one before has let go of its files

	looked    chan looked
	lookTurn  int
	lookStop  context.CancelFunc           // ends the lookup at hand
	restStop  context.CancelFunc           // ends the one for the name the pointer rests on
	storyStop context.CancelFunc           // ends the listing of a file's commits, when another is asked for
	drafts    map[string]map[string]string // what was written about each merge request and not sent
	going     map[string]map[string]string // and the comments on their way, by the same names
	again     func()                       // the last question once more, when a download may give it a better answer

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
	from      *lab // nil for a local repository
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

// Run shows the window until it is closed. It must run on the program's first goroutine.
func Run(ctx context.Context, o Options) error {
	debug.SetGCPercent(50) // the files' texts make up most of the memory, and change seldom
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	none := func() {}
	a := &app{store: store.Store{Dir: filepath.Join(dir, "granska")}, opened: make(chan opened, 16), later: make(chan func()), stop: none, end: none, o: o, free: make(chan struct{}),
		drafts: map[string]map[string]string{}, going: map[string]map[string]string{}, looked: make(chan looked), lookStop: none, restStop: none, storyStop: none, fetched: make(chan fetched), fetchStop: none, last: make(chan struct{})}
	close(a.last)
	close(a.free)
	if a.settings, err = a.store.Settings(); err != nil {
		return fmt.Errorf("reading the settings: %w", err)
	}
	if a.settings.Folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		a.settings.Folder = filepath.Join(home, "granska")
	}
	return gunim.Main(ctx, func(g *gunim.App) error {
		w, err := g.NewWindow(gunim.WindowOptions{Title: "granska", Size: geom.Sz(1500, 950), Root: widget.NewSurface(), Theme: look(g),
			PlaceFile: filepath.Join(a.store.Dir, "window.json"), ZoomKeys: true, Icons: logo.Window()})
		if err != nil {
			return err
		}
		start.Register(w)
		homeui.Register(w)
		issuesui.Register(w)
		shell.Register(w)
		a.client, a.window = w.Client(), w
		return a.serve(ctx)
	})
}

// look is the theme that goes with the system's settings.
func look(g *gunim.App) theme.Theme {
	l, err := g.SystemLook()
	if err != nil {
		return widget.Dark()
	}
	base := widget.Light().With(codeview.Light...).With(dock.Light...)
	if l.Dark {
		base = widget.Dark()
	}
	return widget.ForLook(base, l)
}

func (a *app) serve(ctx context.Context) error {
	defer func() {
		a.stop()
		a.end()
		a.endLooking()
	}()
	if a.o.Measure != nil {
		if pause(ctx, 2*time.Second) == nil {
			a.measured("an empty window")
		}
	}
	a.state = start.State{Address: a.settings.Server, Folder: a.settings.Folder}
	server := a.settings.Server
	if server == "" { // one from before there was a list
		server, _, _, _ = gitlab.ParseMR(a.settings.Last)
	}
	if err := a.connect(server); err != nil {
		a.state.Error = err.Error()
	}
	a.checkToken(ctx, false)
	switch {
	case a.o.Local != nil:
		a.open(ctx, "Comparing commits", func(ctx context.Context, _ func(kit.Progress)) (work, error) { return a.local(ctx, a.o.Local) })
	case a.o.Address != "":
		a.openMR(ctx, a.o.Address, "")
	}
	if err := a.front(ctx); err != nil {
		return err
	}
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-a.client.Intents():
			if !ok {
				return a.client.Err()
			}
			err = a.hear(ctx, e.Intent)
		case l := <-a.looked:
			if l.turn == a.lookTurn {
				a.arrive(l)
			}
		case f := <-a.fetched:
			a.arrived(f)
		case do := <-a.later:
			do()
		case <-tick.C:
			a.sync(ctx)
		case d := <-a.opened:
			if d.turn == a.turn {
				err = a.show(ctx, d)
			}
		}
		if err != nil {
			return err
		}
	}
}

// apart does work that takes a while on its own, and then what it returns here, with the rest.
func (a *app) apart(ctx context.Context, do func() func()) {
	go func() {
		then := do()
		select {
		case a.later <- then:
		case <-ctx.Done():
		}
	}()
}

// turnTo shows another screen in the place of the one there.
func (a *app) turnTo(screen string, state any) error {
	if a.board != nil {
		a.board.Stop()
		a.board = nil
	}
	was := a.id
	done := a.state
	done.Working = kit.Progress{}
	switch a.screen { // the one that goes says no more of what was waited for
	case "start":
		_ = a.client.Update(was, done)
	case "shell":
		a.tell(kit.Progress{})
	case "home":
		if a.home != nil {
			st := a.list()
			st.Opening = kit.Progress{}
			_ = a.client.Update(was, st)
		}
	}
	a.screens++
	a.screen, a.id = screen, gunim.ID(screen+strconv.Itoa(a.screens))
	err := a.client.Mount(gunim.Root, a.id, screen, state, screen)
	if was != "" {
		err = errors.Join(err, a.client.Unmount(was))
	}
	return err
}

// front shows the list of merge requests, or the start screen before there is a token.
func (a *app) front(ctx context.Context) error {
	if a.home == nil || a.state.NeedToken {
		return a.turnTo("start", a.state)
	}
	err := a.turnTo("home", a.list())
	a.sync(ctx)
	if a.state.Error != "" {
		err = errors.Join(err, a.refresh(ctx))
	}
	return err
}

// list is what the screen with the merge requests shows.
func (a *app) list() homeui.State {
	st := homeui.State{View: a.home.View(), Now: time.Now(), Opening: a.state.Working}
	st.Syncing = a.syncing
	return st
}

// refresh tells the screen there is how things stand now.
func (a *app) refresh(ctx context.Context) error {
	switch a.screen {
	case "start":
		return a.client.Update(a.id, a.state)
	case "home":
		if a.state.NeedToken {
			return a.front(ctx)
		}
		if a.state.Error != "" {
			a.say(kit.Told{Title: "Something went wrong", Body: kit.Shorten(a.state.Error, 600), Kind: widget.ToastError})
			a.state.Error = ""
		}
		return a.client.Update(a.id, a.list())
	}
	if a.screen == "issues" {
		if a.state.Error != "" {
			a.say(kit.Told{Title: "Something went wrong", Body: kit.Shorten(a.state.Error, 600), Kind: widget.ToastError})
			a.state.Error = ""
		}
		return nil
	}
	a.tell(a.state.Working)
	if a.state.Error != "" {
		a.tell(kit.Told{Title: "Couldn't load the changes", Body: kit.Shorten(a.state.Error, 600), Kind: widget.ToastError})
		a.state.Error = ""
	}
	return nil
}

func (a *app) hear(ctx context.Context, in gunim.Intent) error {
	if a.review != nil && (a.hearCode(ctx, in) || a.hearMark(ctx, in) || a.hearChat(ctx, in)) {
		return nil
	}
	if a.board != nil && a.board.Hear(in) {
		return nil
	}
	a.state.Error = ""
	switch in.(type) {
	case homeui.Choose, homeui.Add, homeui.Drop, homeui.Clear, homeui.Issues:
		if a.home == nil {
			return nil // the last click in a list that is gone
		}
	}
	switch in := in.(type) {
	case start.Open:
		a.begin(ctx, in)
	case kit.Stop:
		a.giveUp()
	case start.Choose:
		// The dialog waits for the user, and the window's other wishes must not wait with it.
		found, err := a.client.ChooseFiles(ctx, driver.ChooseOptions{Title: "Select folder for granska's project copies", Folders: true, Folder: a.state.Folder})
		if err != nil {
			a.state.Error = err.Error()
		} else if len(found) > 0 {
			a.state.Folder = found[0]
		}
	case start.Tokens:
		server, err := gitlab.ParseServer(in.Address)
		if err != nil {
			a.state.Error = "Enter the GitLab address first"
			break
		}
		a.makeToken(ctx, server)
	case homeui.Open:
		a.openMR(ctx, in.Address, "")
	case homeui.Sync:
		a.sync(ctx)
	case homeui.Issues:
		return a.issues(ctx, in.Project)
	case issuesui.Back:
		return a.front(ctx)
	case homeui.Settings:
		a.state.Address, a.state.Change = a.settings.Server, true
		return a.turnTo("start", a.state)
	case start.Back:
		return a.front(ctx)
	case homeui.Choose:
		h := a.home
		a.apart(ctx, func() func() {
			list, err := h.Choices(ctx)
			c := homeui.Choices{List: list}
			if err != nil {
				c.Failed = kit.Shorten(err.Error(), 300)
			} else if len(list) == 0 {
				c.Failed = "No other projects found. Only projects you're a member of and the token can access are listed"
			}
			return func() { a.say(c) }
		})
		return nil
	case homeui.Add:
		a.unkept("the project list", a.home.Add(in.Project))
		a.sync(ctx)
	case homeui.Drop:
		a.unkept("the project list", a.home.Drop(in.Path))
	case homeui.Clear:
		_, err := a.home.Clear(in.Project, in.Until)
		a.unkept("the list", err)
	case kit.Link:
		a.link(in)
		return nil
	case review.Viewed:
		if a.review != nil {
			a.unkept("viewed files", a.review.SetViewed(in.File, in.On))
		}
		return nil
	case review.Split:
		a.settings.Split = in.On
		a.unkept("the diff view setting", a.store.SetSettings(a.settings))
		return nil
	case shell.Arranged:
		if a.review == nil || a.o.Measure != nil || a.o.Shot != "" {
			return nil
		}
		a.unkept("the tab layout", a.store.SetLayout(a.mr, in.Layout))
		return nil
	case shell.Browse:
		return a.client.OpenLink(a.mr.URL)
	case shell.Reading:
		a.reading(in)
		return nil
	case shell.Leave:
		a.leave()
		return a.front(ctx)
	default:
		return nil
	}
	return a.refresh(ctx)
}

// issues shows a project's issues.
func (a *app) issues(ctx context.Context, path string) error {
	all := a.home.View().Projects
	i := slices.IndexFunc(all, func(p home.Project) bool { return p.Path == path })
	if a.lab == nil || i < 0 {
		return nil
	}
	b, err := board.New(a.lab.Client, a.lab.server, all[i].Project, a.store)
	if err != nil {
		a.state.Error = err.Error()
		return a.refresh(ctx)
	}
	if err := a.turnTo("issues", b.State()); err != nil {
		return err
	}
	a.board = b
	b.Start(ctx, a.client, a.id)
	return nil
}

// unkept tells that something can't be written down on this computer. The user can go on all the same.
func (a *app) unkept(what string, err error) {
	if err != nil {
		a.say(kit.Told{Title: "Couldn't save " + what, Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
	}
}

// link opens an address from a text that somebody else wrote. Any but the user's own GitLab is asked about first, since a
// click on an address sends it, and it may hold something that isn't for others.
func (a *app) link(in kit.Link) {
	u, err := url.Parse(in.URL)
	if err != nil {
		return
	}
	if home, _ := url.Parse(a.settings.Server); !in.Sure && (home == nil || home.Host != u.Host) {
		a.say(kit.Told{Title: "Open " + u.Host + "?", Body: kit.Shorten(in.URL, 400), Kind: widget.ToastInfo, Button: "Open", Do: kit.Link{URL: in.URL, Sure: true}})
		return
	}
	if err := a.client.OpenLink(in.URL); err != nil {
		a.say(kit.Told{Title: "Couldn't open the browser", Body: err.Error(), Kind: widget.ToastWarning})
	}
}

// reading keeps where the user is in the merge request that is open.
func (a *app) reading(in shell.Reading) {
	if a.review == nil || a.from == nil || a.home == nil || a.review.Change.Since {
		return
	}
	a.unkept("your reading position", a.home.Leave(home.Left{MR: a.mr, At: in.At, Viewed: in.Viewed, Files: in.Files}))
}

// giveUp stops what is being opened.
func (a *app) giveUp() {
	a.stop()
	a.turn++
	a.opening, a.state.Working = "", kit.Progress{}
}

// leave lets go of the change that is open.
func (a *app) leave() {
	a.giveUp()
	a.state.Error = ""
	a.end()
	a.lookStop()
	a.restStop()
	a.endFetch()
	if a.browse != nil {
		done, before, b, c := make(chan struct{}), a.last, a.browse, a.chat
		a.last = done
		go func() { // apart, as it waits for a lookup to end
			c.Close()
			b.Close()
			<-before
			close(done)
		}()
	}
	a.work = work{}
}

func (a *app) show(ctx context.Context, d opened) error {
	if d.review == nil {
		a.state.Working, a.state.Error, a.state.NeedToken = d.doing, "", a.state.NeedToken || d.needToken
		if d.err != nil {
			a.state.Error, a.opening = d.err.Error(), ""
		}
		return a.refresh(ctx)
	}
	a.leave()
	a.work, a.state.NeedToken = d.work, false
	select {
	case <-a.last:
		a.chat.Load()
	default: // the one before may be about the same, and has its last words to keep
		go func(last chan struct{}) {
			<-last
			d.chat.Load()
		}(a.last)
	}
	var unkept error
	if a.from != nil && (a.home == nil || a.lab.server != a.from.server || a.lab.token != a.from.token) {
		if unkept = a.connect(a.from.server); a.lab != nil && a.lab.server != a.from.server {
			a.home, a.lab = nil, nil // no mark may go to the server of the list from before
		}
	}
	if a.from != nil && a.home != nil {
		unkept = errors.Join(unkept, a.home.Add(a.project))
	}
	st := shell.State{Change: d.review.Change, Split: a.settings.Split, Standing: a.standing(), Drafts: maps.Clone(a.drafts[topic(a.mr)]), Going: maps.Clone(a.going[topic(a.mr)]),
		Chat: askui.State{View: d.chat.View(), Mind: ask.Kept(a.settings.Model, a.settings.Effort), URL: a.mr.URL, Draft: a.drafts[topic(a.mr)][askui.DraftKey]}}
	if a.o.Measure == nil && a.o.Shot == "" { // those want the usual layout
		st.Layout, st.Mine, _ = a.store.Layout(a.mr) // one that can't be read is made anew
		if a.home != nil && !d.review.Change.Since {
			st.At, _ = a.home.Spot(a.mr)
		}
	}
	if err := a.turnTo("shell", st); err != nil {
		return err
	}
	a.unkept("the merge request list", unkept)
	ctx, a.end = context.WithCancel(ctx)
	if b, last := d.browse, a.last; slices.ContainsFunc(d.review.Change.Files, func(f flow.File) bool { return b.Knows(f.Path()) }) {
		go func() {
			<-last
			_ = b.Prepare(ctx) // what goes wrong is told when it is needed
		}()
	}
	go a.listed(ctx, d.browse)
	a.discuss(ctx)
	if a.from != nil && a.home != nil {
		h, w := a.home, a.work
		a.apart(ctx, func() func() {
			err := h.Look(ctx, w.project, w.mr) // without an answer it stands as one not marked, as before
			return func() {
				if err == nil && a.review == w.review {
					a.tell(a.standing())
				}
			}
		})
	}
	go func() {
		err := review.Colour(ctx, d.review.Change, func(c review.Coloured) error { return a.client.Patch("shell", c) })
		if a.o.Measure != nil && err == nil {
			err = a.measure(ctx, d.review.Change)
		}
		if a.o.Shot != "" && err == nil {
			err = errors.Join(pause(ctx, time.Second), a.shoot(ctx))
		}
		if a.o.Measure != nil || a.o.Shot != "" {
			if err != nil {
				fmt.Fprintln(os.Stderr, "granska:", err)
			}
			a.client.Close()
		}
	}()
	return nil
}

// discuss has the shell show the description, the commits and the comments, once they are read.
func (a *app) discuss(ctx context.Context) {
	w, about := a.work, a.said
	about.Failed = ""
	a.discussed++
	turn := a.discussed
	a.apart(ctx, func() func() {
		if w.from != nil {
			w.from.about(ctx, w.project.ID, w.mr.IID, &about)
		}
		if all, err := w.repo.Commits(ctx, w.mr.Base, w.mr.Head); err == nil {
			about.Commits = all
		} else {
			about.Failed = strings.TrimSpace(about.Failed + "\nCouldn't read the commits. " + err.Error())
		}
		return func() {
			if a.review == w.review && turn == a.discussed { // else one that began later knows more
				a.said = about
				a.tell(about)
			}
		}
	})
}

// open does work apart from the window and shows what comes of it. The title says what is being opened.
func (a *app) open(ctx context.Context, title string, do func(ctx context.Context, say func(kit.Progress)) (work, error)) {
	a.giveUp()
	turn, last, free := a.turn, a.free, make(chan struct{})
	ctx, a.stop = context.WithCancel(ctx)
	a.free = free
	a.state.Working, a.state.Error = kit.Progress{Title: title, Doing: "Preparing", Share: -1}, ""
	tell := func(d opened) {
		d.turn = turn
		select {
		case a.opened <- d:
		case <-ctx.Done():
		}
	}
	go func() {
		<-last
		w, err := do(ctx, func(p kit.Progress) {
			p.Title = title
			tell(opened{doing: p})
		})
		close(free)
		tell(opened{work: w, err: err, needToken: refused(err)})
	}()
}

// endLooking ends the lookups and the servers that answer them.
func (a *app) endLooking() {
	a.lookStop()
	a.restStop()
	a.fetchStop()
	if a.browse != nil {
		a.chat.Close()
		a.browse.Close()
	}
}

func (a *app) shoot(ctx context.Context) error {
	img, err := a.client.Shot(ctx)
	if err != nil {
		return err
	}
	f, err := os.Create(a.o.Shot)
	if err != nil {
		return err
	}
	return errors.Join(png.Encode(f, img), f.Close())
}
