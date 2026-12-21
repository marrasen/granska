// Package app connects the parts, the flows and the screens. It decides nothing about merge requests.
//
// The main window holds the start screen, and then the desk: the projects and tabs of their merge requests, what
// happened in them and their issues. Tabs dragged out of it open in windows of their own, which show the desk too.
// Each merge request opens in a window of its own, which package change runs.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/calendar"
	"github.com/marrasen/gunim/chat"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/granska/internal/app/board"
	"github.com/marrasen/granska/internal/app/change"
	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/logo"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/store"
	homeui "github.com/marrasen/granska/internal/ui/home"
	issuesui "github.com/marrasen/granska/internal/ui/issues"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/shell"
	"github.com/marrasen/granska/internal/ui/start"
)

// Options are what the command line asks for.
type Options struct {
	Address string    // a merge request to open, or nothing for the start screen
	Local   []string  // a local repository's folder and two commits to compare, instead
	Shot    string    // save a picture here once the change has shown for a moment, and end
	Measure io.Writer // measure the window while it shows the change, write it here, and end
}

type app struct {
	g        *gunim.App
	ctx      context.Context
	client   gunim.Client // the main window's
	window   *gunim.Window
	shown    bool // the main window is open
	store    store.Store
	settings store.Settings
	state    start.State
	screen   string // start or desk
	id       gunim.ID
	screens  int // counts those shown
	later    chan func()
	stop     context.CancelFunc // ends signing in
	turn     int                // counts the times it was asked for, so that an answer come too late is known
	o        Options

	mu      sync.Mutex // over lab and home, which the windows read
	lab     *lab.Lab   // GitLab, or nil before there is a token
	home    *home.Flow // the list of its merge requests, or nil with it
	syncing bool
	resync  bool // once more, as a project came meanwhile

	desk    dock.Layout // the tabs of the main window and of those dragged out of it
	trail   shell.Trail
	aside   map[string]string             // the issue opened beside each board last, by their tabs
	kept    issuesui.Kept                 // what is written of issues and not saved, in every window
	desks   map[int]*deskWindow           // those, by their number in the layout; the main window is 0 and isn't here
	boards  map[string]*board.Board       // the issues of the projects whose tabs show them
	talks   map[string]*board.Talk        // the issues in tabs, and those closed with something still to send
	looks   map[string]context.CancelFunc // ends finding what happened, by the activity tab that asked
	clients clients                       // of the windows with a desk, for the boards

	host    *change.Host
	windows map[string]*change.Window // by the topic of their change
}

// Run shows the windows until they are closed. It must run on the program's first goroutine.
func Run(ctx context.Context, o Options) error {
	debug.SetGCPercent(50) // the files' texts make up most of the memory, and change seldom
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	a := &app{desk: keptDesk(store.Store{Dir: filepath.Join(dir, "granska")}), store: store.Store{Dir: filepath.Join(dir, "granska")}, later: make(chan func(), 16), stop: func() {}, o: o, windows: map[string]*change.Window{},
		desks: map[int]*deskWindow{}, boards: map[string]*board.Board{}, talks: map[string]*board.Talk{}, looks: map[string]context.CancelFunc{}, aside: map[string]string{}}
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
		a.g, a.ctx = g, ctx
		a.host = &change.Host{Store: a.store, Theme: look(g), Icons: logo.Window(), Notes: change.NewNotes(), Clones: &sync.Mutex{},
			Home: a.shared, Keep: a.keep, Adopt: func(l *lab.Lab, p model.Project) { a.do(func() { a.adopt(l, p) }) },
			Marked: func() { a.do(func() { _ = a.refresh(a.ctx) }) }, List: func() { a.do(a.front) }, Refused: func() { a.do(a.refused) },
			Compare: func(dir string, c kit.Compare) {
				a.do(func() {
					a.openWindow("compare "+dir+" "+c.From+" "+c.To, change.Request{Local: []string{dir, c.From, c.To}, Title: c.Title})
				})
			}}
		return a.serve(ctx)
	})
}

// look is the theme that goes with the system's settings.
func look(g *gunim.App) theme.Theme {
	l, err := g.SystemLook()
	if err != nil {
		return widget.Dark()
	}
	base := widget.Light().With(codeview.Light...).With(dock.Light...).With(calendar.Light...).With(chat.Light...).With(kit.Light...)
	if l.Dark {
		base = widget.Dark()
	}
	return widget.ForLook(base, l)
}

// do has the main goroutine do something, from any goroutine.
func (a *app) do(f func()) {
	go func() {
		select {
		case a.later <- f:
		case <-a.ctx.Done():
		}
	}()
}

// shared is the list and its GitLab, for the windows.
func (a *app) shared() (*home.Flow, *lab.Lab) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.home, a.lab
}

// setShared changes the list and its GitLab.
func (a *app) setShared(h *home.Flow, l *lab.Lab) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.home, a.lab = h, l
}

// keep changes the settings and saves them, for a window. It waits for the main goroutine.
func (a *app) keep(change func(*store.Settings)) error {
	errs := make(chan error, 1)
	a.do(func() {
		change(&a.settings)
		errs <- a.store.SetSettings(a.settings)
	})
	select {
	case err := <-errs:
		return err
	case <-a.ctx.Done():
		return a.ctx.Err()
	}
}

// openMain opens the main window.
func (a *app) openMain() error {
	w, err := a.g.NewWindow(gunim.WindowOptions{Title: "granska", Size: geom.Sz(1500, 950), Root: widget.NewSurface(), Theme: a.host.Theme,
		PlaceFile: filepath.Join(a.store.Dir, "window.json"), ZoomKeys: true, Icons: a.host.Icons, Class: "granska"})
	if err != nil {
		return err
	}
	start.Register(w)
	shell.RegisterDesk(w, 0, &a.kept)
	a.client, a.window, a.shown, a.id, a.screen = w.Client(), w, true, "", ""
	return nil
}

func (a *app) serve(ctx context.Context) error {
	defer a.stop()
	a.state = start.State{Address: a.settings.Server, Folder: a.settings.Folder}
	server := a.settings.Server
	if server == "" { // one from before there was a list
		server, _, _, _ = gitlab.ParseMR(a.settings.Last)
	}
	if err := a.connect(server); err != nil {
		a.state.Error = err.Error()
	}
	alone := (a.o.Measure != nil || a.o.Shot != "") && (a.o.Local != nil || a.o.Address != "") // the change's window, and no other
	if !alone {
		if err := a.openMain(); err != nil {
			return err
		}
		if a.o.Measure != nil {
			a.measureEmpty(ctx)
		}
		a.checkToken(ctx, false)
	}
	switch {
	case a.o.Local != nil:
		a.openWindow("local", change.Request{Local: a.o.Local, Measure: a.o.Measure, Shot: a.o.Shot})
	case a.o.Address != "":
		a.openMR(a.o.Address, "")
	}
	if a.shown {
		a.front()
	}
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for {
		var intents <-chan gunim.Envelope
		if a.shown {
			intents = a.client.Intents()
		}
		var err error
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-intents:
			if !ok {
				a.closed()
				break
			}
			err = a.hear(ctx, e.Intent)
		case do := <-a.later:
			do()
		case <-tick.C:
			a.sync(ctx)
		}
		if err != nil {
			return err
		}
		if !a.shown && len(a.windows) == 0 {
			return nil
		}
	}
}

// closed lets go of the main window, which the user closed, and of the windows of its tabs. The windows of merge
// requests stay.
func (a *app) closed() {
	a.shown = false
	a.leaveDesk()
}

// measureEmpty writes down what the main window takes while it shows nothing much.
func (a *app) measureEmpty(ctx context.Context) {
	go func() {
		if change.Pause(ctx, 2*time.Second) == nil {
			change.Measured(a.o.Measure, "an empty window")
			if a.o.Address == "" && a.o.Local == nil {
				a.client.Close()
			}
		}
	}()
}

// turnTo shows another screen in the main window in the place of the one there.
func (a *app) turnTo(screen string, state any) error {
	was := a.id
	done := a.state
	done.Working = kit.Progress{}
	if a.screen == "start" { // the one that goes says no more of what was waited for
		_ = a.client.Update(was, done)
	}
	a.screens++
	a.screen, a.id = screen, gunim.ID(screen+strconv.Itoa(a.screens))
	err := a.client.Mount(gunim.Root, a.id, screen, state, screen)
	if was != "" {
		err = errors.Join(err, a.client.Unmount(was))
	}
	if screen == "desk" {
		a.arranged()
	} else {
		a.leaveDesk()
	}
	a.setClients()
	return err
}

// front shows the list of merge requests, or the start screen before there is a token, in the main window, which
// comes to the front. It opens again if it was closed.
func (a *app) front() {
	if !a.shown {
		if err := a.openMain(); err != nil {
			return
		}
	}
	a.client.ToFront()
	var err error
	if a.home == nil || a.state.NeedToken {
		err = a.turnTo("start", a.state)
	} else if a.screen != "desk" {
		err = a.turnTo("desk", a.list())
		a.sync(a.ctx)
	}
	if err == nil && a.state.Error != "" {
		err = a.refresh(a.ctx)
	}
	if err != nil {
		a.client.Close()
	}
}

// refused shows the start screen, to ask for another token.
func (a *app) refused() {
	a.state.NeedToken = true
	a.screen = "" // to have front show the start screen again
	a.front()
}

// list is what the desk shows.
func (a *app) list() shell.DeskState {
	st := homeui.State{View: a.home.View(), Now: time.Now()}
	st.Syncing = a.syncing
	return shell.DeskState{Home: st, Layout: a.desk.Clone()}
}

// say hands the main window's screen something, and the desks in other windows.
func (a *app) say(patch any) {
	if a.shown {
		_ = a.client.Patch(a.screen, patch)
	}
	if a.screen == "desk" {
		for _, w := range a.desks {
			_ = w.client.Patch("desk", patch)
		}
	}
}

// refresh tells the main window's screen how things stand now.
func (a *app) refresh(ctx context.Context) error {
	if !a.shown {
		return nil
	}
	switch a.screen {
	case "start":
		return a.client.Update(a.id, a.state)
	case "desk":
		if a.state.NeedToken || a.home == nil {
			a.screen = ""
			a.front()
			return nil
		}
		if a.state.Error != "" {
			a.say(kit.Told{Title: "Something went wrong", Body: kit.Shorten(a.state.Error, 600), Kind: widget.ToastError})
			a.state.Error = ""
		}
		return a.publish()
	}
	return nil
}

func (a *app) hear(ctx context.Context, in gunim.Intent) error {
	if a.hearDesk(in) {
		return nil
	}
	a.state.Error = ""
	switch in.(type) {
	case homeui.Choose, homeui.Add, homeui.Drop, homeui.Clear:
		if a.home == nil {
			return nil // the last click in a list that is gone
		}
	}
	switch in := in.(type) {
	case start.Open:
		a.begin(ctx, in)
	case kit.Stop:
		a.stop()
		a.turn++
		a.state.Working = kit.Progress{}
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
		a.openMR(in.Address, "")
	case homeui.Sync:
		a.sync(ctx)
	case homeui.Settings:
		a.state.Address, a.state.Change = a.settings.Server, true
		return a.turnTo("start", a.state)
	case start.Back:
		a.front()
		return nil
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
		a.dropTabs(in.Path)
	case homeui.Clear:
		_, err := a.home.Clear(in.Project, in.Until)
		a.unkept("the list", err)
	case kit.Link:
		change.Link(a.client, in, a.settings.Server, func(t kit.Told) { a.say(t) })
		return nil
	default:
		return nil
	}
	return a.refresh(ctx)
}

// apart does work that takes a while on its own, and then what it returns on the main goroutine.
func (a *app) apart(ctx context.Context, do func() func()) {
	go func() {
		then := do()
		select {
		case a.later <- then:
		case <-ctx.Done():
		}
	}()
}

// unkept tells that something can't be written down on this computer. The user can go on all the same.
func (a *app) unkept(what string, err error) {
	if err != nil {
		a.say(kit.Told{Title: "Couldn't save " + what, Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
	}
}

// openMR opens a merge request in a window of its own, or brings its window to the front.
func (a *app) openMR(address, token string) {
	base, project, iid, err := gitlab.ParseMR(address)
	if err != nil {
		a.state.Error = "That isn't a merge request address. It should look like https://gitlab.example.com/group/project/-/merge_requests/123"
		_ = a.refresh(a.ctx)
		return
	}
	title := fmt.Sprintf("!%d", iid)
	if a.home != nil {
		if i, ok := a.home.Item(project, iid); ok {
			title += "  " + kit.Shorten(i.MR.Title, 60)
		}
	}
	a.openWindow(change.Topic(model.MR{Server: base, Project: project, IID: iid}), change.Request{Address: address, Token: token, Title: title, Measure: a.o.Measure, Shot: a.o.Shot})
}

// openWindow opens a change in a window of its own, unless one is open with it already, which comes to the front.
func (a *app) openWindow(key string, r change.Request) {
	was := a.windows[key]
	if was != nil && !was.Closing() {
		was.Front()
		return
	}
	if was != nil {
		r.After = was.Done()
	}
	r.Settings = a.settings
	w, err := change.Open(a.ctx, a.g, a.host, r)
	if err != nil {
		a.state.Error = err.Error()
		_ = a.refresh(a.ctx)
		return
	}
	a.windows[key] = w
	go func() {
		<-w.Done()
		a.do(func() {
			if a.windows[key] == w {
				delete(a.windows, key)
			}
		})
	}()
}

// adopt has the list follow a project whose merge request opened in a window, from a GitLab that may be another.
func (a *app) adopt(from *lab.Lab, p model.Project) {
	var unkept error
	if a.home == nil || a.lab.Server != from.Server || a.lab.Token != from.Token {
		if unkept = a.connect(from.Server); a.lab != nil && a.lab.Server != from.Server {
			a.setShared(nil, nil) // no mark may go to the server of the list from before
		}
	}
	if a.home != nil {
		unkept = errors.Join(unkept, a.home.Add(p))
	}
	a.unkept("the merge request list", unkept)
	if a.state.NeedToken && a.home != nil {
		a.state.NeedToken, a.state.Change = false, false
	}
	if a.shown && a.screen == "start" && a.home != nil {
		a.front()
		return
	}
	_ = a.refresh(a.ctx)
}
