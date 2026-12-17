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
	"github.com/marrasen/granska/internal/ui/project"
	"github.com/marrasen/granska/internal/ui/shell"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// looked is the end of looking something up.
type looked struct {
	turn int
	to   model.Spot
	uses *browse.Uses // instead of a spot to go to
	err  error
}

// slow is how long a lookup takes before the window says that it is at work.
const slow = 300 * time.Millisecond

// tell hands the shell something. The window may have closed meanwhile, which ends the program anyway.
func (a *app) tell(patch any) { _ = a.client.Patch("shell", patch) }

// look does a lookup apart from the window. Another one asked for meanwhile takes its place.
func (a *app) look(ctx context.Context, words string, do func(context.Context) (model.Spot, *browse.Uses, error)) {
	a.lookStop()
	a.lookTurn++
	turn := a.lookTurn
	ctx, a.lookStop = context.WithCancel(ctx)
	busy := time.AfterFunc(slow, func() { a.tell(kit.Busy{Words: words}) })
	go func() {
		to, uses, err := do(ctx)
		busy.Stop()
		select {
		case a.looked <- looked{turn, to, uses, err}:
		case <-ctx.Done():
		}
	}()
}

// arrive shows what a lookup found.
func (a *app) arrive(l looked) {
	a.tell(kit.Busy{Words: a.fetching})
	if errors.Is(l.err, context.Canceled) {
		return
	}
	var missing *browse.Missing
	lacks := errors.As(l.err, &missing) && len(missing.Packages) > 0
	if l.err == nil && l.uses != nil && len(l.uses.Missing.Packages) > 0 {
		lacks, missing = true, &l.uses.Missing
	}
	if !lacks {
		a.again = nil
	}
	offer := lacks && a.fetching == "" // and the question is asked again after the download
	switch {
	case l.err == nil && l.uses != nil:
		a.tell(code.Listed{Uses: l.uses})
	case l.err == nil:
		a.tell(shell.Goto{At: l.to})
	case errors.Is(l.err, browse.ErrNothing):
		a.tell(kit.Told{Title: "Nothing to go to here", Kind: widget.ToastInfo})
	case !offer:
		words, _, _ := strings.Cut(l.err.Error(), "\n")
		a.tell(kit.Told{Title: "Can't look that up", Body: words, Kind: widget.ToastWarning})
	}
	if offer {
		title := "Some packages are missing"
		if l.err == nil {
			title = "Some usages may be missing"
		}
		a.tell(kit.Told{Title: title, Body: missing.Error(), Kind: widget.ToastWarning, Fetch: true})
	}
}

// hearCode takes what the panes with code ask for. It returns false for anything else.
func (a *app) hearCode(ctx context.Context, in gunim.Intent) bool {
	b := a.browse
	ask := func(words string, do func(context.Context) (model.Spot, *browse.Uses, error)) {
		a.again = func() { a.look(ctx, words, do) }
		a.again()
	}
	switch in := in.(type) {
	case kit.Follow:
		ask("Looking up "+in.Name, func(ctx context.Context) (model.Spot, *browse.Uses, error) { return b.Follow(ctx, in.At, in.Name) })
	case kit.Usages:
		ask("Finding where "+in.Name+" is used", func(ctx context.Context) (model.Spot, *browse.Uses, error) {
			uses, err := b.Usages(ctx, in.At, in.Name)
			return in.At, uses, err
		})
	case code.Load:
		go a.read(ctx, b, in)
	case kit.Rest:
		a.restStop()
		ctx, a.restStop = context.WithCancel(ctx)
		go a.about(ctx, b, in)
	case kit.Fetch:
		a.fetch(ctx, b)
	default:
		return false
	}
	return true
}

// read reads a file for a pane.
func (a *app) read(ctx context.Context, b *browse.Flow, in code.Load) {
	f, err := b.Open(ctx, in.At)
	l := code.Loaded{In: in.In, File: f}
	if err != nil {
		l.Failed = "This file can't be shown: " + kit.Shorten(err.Error(), 300)
	} else {
		l.Colours = codeview.Colour(f.Text, tsx.ForName(in.At.Path))
	}
	a.tell(l)
}

// about tells a pane what the name under the pointer is. What can't be told isn't: nobody asked in so many words.
func (a *app) about(ctx context.Context, b *browse.Flow, in kit.Rest) {
	text, doc, err := b.Hover(ctx, in.At)
	if err == nil && ctx.Err() == nil {
		a.tell(code.About{In: in.In, At: in.At, Code: text, Doc: doc, Colours: codeview.Colour(text, tsx.ForName(in.At.Path))})
	}
}

// listed hands the shell the project's files.
func (a *app) listed(ctx context.Context, b *browse.Flow) {
	list, err := b.Files(ctx)
	if err != nil {
		if ctx.Err() == nil {
			a.tell(kit.Told{Title: "Can't list the project's files", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
		}
		return
	}
	a.tell(project.Files{List: list})
}

// fetched is the end of a download.
type fetched struct {
	by  *browse.Flow
	err error
}

// fetch downloads missing packages, while the reader goes on reading.
func (a *app) fetch(ctx context.Context, b *browse.Flow) {
	if a.fetching != "" {
		return
	}
	a.fetching = "Downloading packages"
	a.tell(kit.Busy{Words: a.fetching})
	ctx, a.fetchStop = context.WithCancel(ctx)
	go func() {
		err := b.Fetch(ctx, func(s string) { a.tell(kit.Busy{Words: "Downloading: " + kit.Shorten(s, 60)}) })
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
func (a *app) arrived(f fetched) {
	if f.by != a.browse || a.fetching == "" {
		return // the change it was for has been left
	}
	again := a.again
	a.endFetch()
	a.tell(kit.Busy{})
	switch {
	case f.err != nil:
		a.tell(kit.Told{Title: "The download failed", Body: kit.Shorten(f.err.Error(), 2000), Kind: widget.ToastError})
	case again != nil:
		a.again = again
		again()
	default:
		a.tell(kit.Told{Title: "The packages are here now", Kind: widget.ToastSuccess})
	}
}
