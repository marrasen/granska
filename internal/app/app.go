// Package app connects the parts, the flows and the screens. It decides nothing about merge requests.
package app

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/store"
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
	review   *flow.Flow
	browse   *browse.Flow
	opened   chan opened
	stop     context.CancelFunc // ends the work on what is being opened, or on what is open
	turn     int                // counts what was asked to be opened, so that an answer come too late is known
	o        Options

	looked   chan looked
	lookTurn int
	lookStop context.CancelFunc // ends the lookup at hand
	restStop context.CancelFunc // ends the one for the name the pointer rests on
	again    func()             // the last question once more, when a download may give it a better answer

	fetching  string // what is said of the download at hand, or nothing
	fetched   chan fetched
	fetchStop context.CancelFunc
}

// work is a change ready to show and to look around in.
type work struct {
	review *flow.Flow
	browse *browse.Flow
}

// opened is the end of opening a change, or word of how far it has come.
type opened struct {
	turn  int
	doing string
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
	a := &app{store: store.Store{Dir: filepath.Join(dir, "granska")}, opened: make(chan opened, 16), stop: func() {}, o: o,
		looked: make(chan looked), lookStop: func() {}, restStop: func() {}, fetched: make(chan fetched), fetchStop: func() {}}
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
			PlaceFile: filepath.Join(a.store.Dir, "window.json"), ZoomKeys: true})
		if err != nil {
			return err
		}
		start.Register(w)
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
		a.endLooking()
	}()
	if a.o.Measure != nil {
		if pause(ctx, 2*time.Second) == nil {
			a.measured("an empty window")
		}
	}
	a.state = start.State{Address: a.settings.Last, Folder: a.settings.Folder}
	switch {
	case a.o.Local != nil:
		a.open(ctx, func(ctx context.Context, say func(string)) (work, error) { return a.local(ctx, a.o.Local) })
	case a.o.Address != "":
		a.state.Address = a.o.Address
		a.openMR(ctx, start.Open{Address: a.o.Address, Folder: a.settings.Folder})
	default:
		a.state.NeedToken = !a.hasToken(a.settings.Last)
	}
	if err := a.client.Mount(gunim.Root, "start", "start", a.state); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-a.client.Intents():
			if !ok {
				return a.client.Err()
			}
			if err := a.hear(ctx, e.Intent); err != nil {
				return err
			}
		case l := <-a.looked:
			if l.turn == a.lookTurn {
				a.arrive(l)
			}
		case f := <-a.fetched:
			a.arrived(f)
		case d := <-a.opened:
			if d.turn == a.turn {
				if err := a.show(ctx, d); err != nil {
					return err
				}
			}
		}
	}
}

func (a *app) hear(ctx context.Context, in gunim.Intent) error {
	if a.browse != nil && a.hearCode(ctx, in) {
		return nil
	}
	switch in := in.(type) {
	case start.Open:
		a.openMR(ctx, in)
	case start.Stop:
		a.stop()
		a.turn++
		a.state.Working = ""
	case start.Choose:
		// The dialog waits for the user, and the window's other wishes must not wait with it.
		found, err := a.client.ChooseFiles(ctx, driver.ChooseOptions{Title: "Folder for granska's copies", Folders: true, Folder: a.state.Folder})
		if err != nil {
			a.state.Error = err.Error()
		} else if len(found) > 0 {
			a.state.Folder = found[0]
		}
	case start.Tokens:
		base, _, _, err := gitlab.ParseMR(in.Address)
		if err != nil {
			a.state.Error = "Type the merge request's address first, so granska knows which GitLab it is"
			break
		}
		return a.client.OpenLink(base + "/-/user_settings/personal_access_tokens")
	case review.Viewed:
		if err := a.review.SetViewed(in.File, in.On); err != nil {
			return fmt.Errorf("keeping what you have viewed: %w", err)
		}
		return nil
	case shell.Arranged:
		if a.o.Measure != nil || a.o.Shot != "" {
			return nil
		}
		if err := a.store.SetLayout(a.review.Change.MR, in.Layout); err != nil {
			a.tell(kit.Told{Title: "Can't keep how the tabs stand", Body: err.Error(), Kind: widget.ToastWarning})
		}
		return nil
	case shell.Browse:
		return a.client.OpenLink(a.review.Change.MR.URL)
	case shell.Leave:
		a.stop()
		a.lookStop()
		a.restStop()
		a.endFetch()
		go a.browse.Close() // apart, as it waits for a lookup to end
		a.state.Working, a.state.Error = "", ""
		return errors.Join(a.client.Unmount("shell"), a.client.Mount(gunim.Root, "start", "start", a.state))
	default:
		return nil
	}
	return a.client.Update("start", a.state)
}

func (a *app) show(ctx context.Context, d opened) error {
	if d.review == nil {
		a.state.Working, a.state.Error, a.state.NeedToken = d.doing, "", a.state.NeedToken || d.needToken
		if d.err != nil {
			a.state.Error = d.err.Error()
		}
		return a.client.Update("start", a.state)
	}
	a.review, a.browse, a.state.Working, a.state.Error, a.state.NeedToken = d.review, d.browse, "", "", false
	st := shell.State{Change: d.review.Change}
	if a.o.Measure == nil && a.o.Shot == "" { // those want the usual layout
		st.Layout, st.Mine, _ = a.store.Layout(st.Change.MR) // one that can't be read is made anew
	}
	if err := errors.Join(a.client.Mount(gunim.Root, "shell", "shell", st, "shell"), a.client.Unmount("start")); err != nil {
		return err
	}
	ctx, a.stop = context.WithCancel(ctx)
	if b := d.browse; slices.ContainsFunc(d.review.Change.Files, func(f flow.File) bool { return filepath.Ext(f.Path()) == ".go" }) {
		go func() { _ = b.Prepare(ctx) }() // what goes wrong is told when it is needed
	}
	go a.listed(ctx, d.browse)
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

// open does work apart from the window and shows what comes of it.
func (a *app) open(ctx context.Context, do func(ctx context.Context, say func(string)) (work, error)) {
	a.stop()
	a.turn++
	turn := a.turn
	ctx, a.stop = context.WithCancel(ctx)
	a.state.Working, a.state.Error = "Opening", ""
	tell := func(d opened) {
		d.turn = turn
		select {
		case a.opened <- d:
		case <-ctx.Done():
		}
	}
	go func() {
		w, err := do(ctx, func(s string) { tell(opened{doing: s}) })
		var refused *gitlab.Error
		tell(opened{work: w, err: err, needToken: errors.As(err, &refused) && refused.Token() || errors.Is(err, repo.ErrToken)})
	}()
}

// endLooking ends the lookups and the servers that answer them.
func (a *app) endLooking() {
	a.lookStop()
	a.restStop()
	a.fetchStop()
	if a.browse != nil {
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
