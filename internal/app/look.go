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
	screen := a.screen()
	if err := a.client.Patch(screen, kit.Busy{}); err != nil {
		return err
	}
	var missing *browse.Missing
	switch {
	case errors.Is(l.err, context.Canceled):
		return nil
	case errors.Is(l.err, errFetched):
		if a.again != nil {
			a.again()
		}
		return nil
	case errors.As(l.err, &missing):
		return a.client.Patch(screen, kit.Told{Title: "Some packages are missing", Body: l.err.Error(), Kind: widget.ToastWarning, Fetch: true})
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
	step := func(do func(context.Context) (browse.State, error)) func(context.Context) (browse.State, bool, error) {
		return func(ctx context.Context) (browse.State, bool, error) { s, err := do(ctx); return s, true, err }
	}
	switch in := in.(type) {
	case kit.Follow:
		a.again = func() {
			a.look(ctx, "Looking up "+in.Name, step(func(ctx context.Context) (browse.State, error) { return b.Follow(ctx, in.At, in.Name) }))
		}
		a.again()
	case kit.Usages:
		a.again = func() {
			a.look(ctx, "Finding where "+in.Name+" is used", step(func(ctx context.Context) (browse.State, error) { return b.Usages(ctx, in.At, in.Name) }))
		}
		a.again()
	case code.Show:
		a.look(ctx, "", step(func(ctx context.Context) (browse.State, error) { return b.Show(ctx, in.Use) }))
	case code.Back:
		a.look(ctx, "", b.Back)
	case code.Leave:
		a.lookStop()
		b.Forget()
		return true, a.outOfCode()
	case kit.Rest:
		a.restStop()
		ctx, a.restStop = context.WithCancel(ctx)
		go a.about(ctx, b, a.screen(), in.At)
	case kit.Fetch:
		a.fetch(ctx, b, a.screen())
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

// fetch downloads missing packages, and then looks up again what they were missing for.
func (a *app) fetch(ctx context.Context, b *browse.Flow, screen string) {
	a.look(ctx, "Downloading packages", func(ctx context.Context) (browse.State, bool, error) {
		err := b.Fetch(ctx, func(s string) {
			_ = a.client.Patch(screen, kit.Busy{Words: "Downloading: " + kit.Shorten(s, 60)})
		})
		if err != nil {
			_ = a.client.Patch(screen, kit.Told{Title: "The download failed", Body: kit.Shorten(err.Error(), 2000), Kind: widget.ToastError})
			return browse.State{}, true, context.Canceled
		}
		return browse.State{}, true, errFetched
	})
}

// errFetched says that the packages are here now, so what was asked before can be asked again.
var errFetched = errors.New("fetched")
