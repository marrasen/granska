package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/code"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/review"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// looked is the end of looking something up.
type looked struct {
	turn int
	page code.Page
	out  bool // of the code, back to the change
	err  error
}

// slow is how long a lookup takes before the screen says that it is at work.
const slow = 300 * time.Millisecond

// screen is the screen in front that shows code.
func (a *app) screen() string {
	if a.inCode {
		return "code"
	}
	return "review"
}

// look does a lookup apart from the window. Another one asked for meanwhile takes its place.
func (a *app) look(ctx context.Context, words string, do func(context.Context) (browse.State, bool, error)) {
	a.lookStop()
	a.lookTurn++
	turn, screen := a.lookTurn, a.screen()
	ctx, a.lookStop = context.WithCancel(ctx)
	busy := time.AfterFunc(slow, func() { _ = a.client.Patch(screen, kit.Busy{Words: words}) })
	go func() {
		s, in, err := do(ctx)
		l := looked{turn: turn, out: err == nil && !in, err: err}
		if l.page.State = s; err == nil && in {
			l.page.Colours = codeview.Colour(s.Text, tsx.ForName(s.At.Path))
		}
		busy.Stop()
		select {
		case a.looked <- l:
		case <-ctx.Done():
		}
	}()
}

// arrive shows what a lookup found.
func (a *app) arrive(l looked) error {
	if errors.Is(l.err, context.Canceled) {
		return a.client.Patch(a.screen(), kit.Busy{Words: a.fetching})
	}
	// A download is offered for a new question only, and the question is asked again after it.
	var missing *browse.Missing
	lacks := errors.As(l.err, &missing) && len(missing.Packages) > 0
	if u := l.page.Uses; l.err == nil && a.asked && u != nil && len(u.Missing.Packages) > 0 {
		lacks, missing = true, &u.Missing
	}
	if a.asked && !lacks {
		a.again = nil
	}
	err := a.showFound(l, lacks)
	if lacks && a.fetching == "" {
		title := "Some packages are missing"
		if l.err == nil {
			title = "Some usages may be missing"
		}
		err = errors.Join(err, a.client.Patch(a.screen(), kit.Told{Title: title, Body: missing.Error(), Kind: widget.ToastWarning, Fetch: true}))
	}
	return errors.Join(err, a.client.Patch(a.screen(), kit.Busy{Words: a.fetching}))
}

func (a *app) showFound(l looked, lacks bool) error {
	screen := a.screen()
	switch {
	case l.err != nil && lacks && a.fetching == "":
		return nil // the offer tells it
	case l.err != nil:
		words, _, _ := strings.Cut(l.err.Error(), "\n")
		n := kit.Told{Title: "Can't look that up", Body: words, Kind: widget.ToastWarning}
		if errors.Is(l.err, browse.ErrNothing) {
			n = kit.Told{Title: "Nothing to go to here", Kind: widget.ToastInfo}
		}
		return a.client.Patch(screen, n)
	case l.out:
		return a.outOfCode()
	case a.inCode:
		return a.client.Update("code", l.page)
	}
	a.inCode = true
	return a.client.Mount(gunim.Root, "code", "code", l.page, "code")
}

func (a *app) outOfCode() error {
	if !a.inCode {
		return nil
	}
	a.inCode = false
	return errors.Join(a.client.Unmount("code"), a.client.Patch("review", kit.Back{}))
}

// hearCode takes what the screens with code ask for. It returns false for anything else.
func (a *app) hearCode(ctx context.Context, in gunim.Intent) (bool, error) {
	if a.browse == nil {
		return false, nil
	}
	b := a.browse
	ask := func(words string, do func(context.Context) (browse.State, bool, error)) {
		a.again = func() {
			a.asked = true
			a.look(ctx, words, do)
		}
		a.again()
	}
	step := func(do func(context.Context) (browse.State, error)) func(context.Context) (browse.State, bool, error) {
		return func(ctx context.Context) (browse.State, bool, error) { s, err := do(ctx); return s, true, err }
	}
	switch in := in.(type) {
	case kit.Follow:
		ask("Looking up "+in.Name, step(func(ctx context.Context) (browse.State, error) { return b.Follow(ctx, in.At, in.Name) }))
	case kit.Usages:
		ask("Finding where "+in.Name+" is used", step(func(ctx context.Context) (browse.State, error) { return b.Usages(ctx, in.At, in.Name) }))
	case code.Show:
		a.asked = false
		a.look(ctx, "", step(func(ctx context.Context) (browse.State, error) { return b.Show(ctx, in.Use) }))
	case code.Back:
		a.asked, a.again = false, nil
		a.look(ctx, "", b.Back)
	case code.Leave:
		a.lookStop()
		a.again = nil
		b.Forget()
		return true, a.outOfCode()
	case kit.Rest:
		a.restStop()
		ctx, a.restStop = context.WithCancel(ctx)
		go a.about(ctx, b, a.screen(), in.At)
	case kit.Fetch:
		a.fetch(ctx, b)
	default:
		return false, nil
	}
	return true, nil
}

// about tells a screen what the name under the pointer is. What can't be told isn't: nobody asked in so many words.
func (a *app) about(ctx context.Context, b *browse.Flow, screen string, at model.Spot) {
	text, doc, err := b.Hover(ctx, at)
	if err != nil || ctx.Err() != nil {
		return
	}
	colours := codeview.Colour(text, tsx.ForName(at.Path))
	if screen == "code" {
		_ = a.client.Patch("code", code.About{At: at, Code: text, Doc: doc, Colours: colours})
	} else {
		_ = a.client.Patch("review", review.About{At: at, Code: text, Doc: doc, Colours: colours})
	}
}

// fetched is the end of a download.
type fetched struct {
	by  *browse.Flow
	err error
}

// busy says what is being done, on both screens, as the reader may go from one to the other meanwhile.
func (a *app) busy(words string) {
	_ = a.client.Patch("review", kit.Busy{Words: words})
	_ = a.client.Patch("code", kit.Busy{Words: words})
}

// fetch downloads missing packages, while the reader goes on reading.
func (a *app) fetch(ctx context.Context, b *browse.Flow) {
	if a.fetching != "" {
		return
	}
	a.fetching = "Downloading packages"
	a.busy(a.fetching)
	ctx, a.fetchStop = context.WithCancel(ctx)
	go func() {
		err := b.Fetch(ctx, func(s string) { a.busy("Downloading: " + kit.Shorten(s, 60)) })
		select {
		case a.fetched <- fetched{b, err}:
		case <-ctx.Done():
		}
	}()
}

// endFetch stops a download, if there is one.
func (a *app) endFetch() {
	a.fetchStop()
	a.fetching, a.again = "", nil
}

// arrived asks once more what the packages were missing for.
func (a *app) arrived(f fetched) error {
	if f.by != a.browse || a.fetching == "" {
		return nil // the change it was for has been left
	}
	again := a.again
	a.endFetch()
	a.busy("")
	switch {
	case f.err != nil:
		return a.client.Patch(a.screen(), kit.Told{Title: "The download failed", Body: kit.Shorten(f.err.Error(), 2000), Kind: widget.ToastError})
	case again != nil:
		a.again = again
		again()
		return nil
	}
	return a.client.Patch(a.screen(), kit.Told{Title: "The packages are here now", Kind: widget.ToastSuccess})
}
