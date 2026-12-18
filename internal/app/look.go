package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/code"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/project"
	"github.com/marrasen/granska/internal/ui/shell"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/widget"
)

// looked is the end of looking something up.
type looked struct {
	turn int
	browse.Answer
	err error
}

// slow is how long a lookup takes before the window says that it is at work.
const slow = 300 * time.Millisecond

// tell hands the shell something, from any goroutine. The window may have closed meanwhile, which ends the program anyway.
func (a *app) tell(patch any) { _ = a.client.Patch("shell", patch) }

// say hands it to the screen there is, whichever that is.
func (a *app) say(patch any) { _ = a.client.Patch(a.screen, patch) }

// look does a lookup apart from the window. Another one asked for meanwhile takes its place.
func (a *app) look(ctx context.Context, words string, do func(context.Context) (browse.Answer, error)) {
	a.lookStop()
	a.lookTurn++
	turn := a.lookTurn
	ctx, a.lookStop = context.WithCancel(ctx)
	busy := time.AfterFunc(slow, func() { a.tell(kit.Busy{Words: words}) })
	go func() {
		answer, err := do(ctx)
		busy.Stop()
		select {
		case a.looked <- looked{turn, answer, err}:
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
	if l.err == nil && l.Uses != nil && len(l.Uses.Missing.Packages) > 0 {
		lacks, missing = true, &l.Uses.Missing
	}
	var absent *browse.Absent
	if lacks = lacks || errors.As(l.err, &absent) || errors.As(l.Why, &absent); absent == nil && missing == nil {
		lacks = false
	}
	var unpacked *browse.Unpacked
	if !lacks && !errors.As(l.err, &unpacked) && !errors.As(l.Why, &unpacked) {
		a.again = nil
	}
	offer := lacks && a.fetching == "" // and the question is asked again after the download
	switch {
	case l.err == nil && l.Peek != nil:
		go a.tell(code.Peeked{In: l.Peek.In, From: l.Peek.From, To: l.To, Text: l.Peek.Text, Last: l.Peek.Last, Colours: codeview.Colour(l.Peek.Text, tsx.ForName(l.To.Path))})
	case l.err == nil && l.Uses != nil:
		a.tell(code.Listed{Uses: l.Uses})
	case l.err == nil:
		a.tell(shell.Goto{At: l.To})
	case errors.Is(l.err, browse.ErrNothing):
		a.tell(kit.Told{Title: "No declaration found", Kind: widget.ToastInfo})
	case errors.Is(l.err, browse.ErrHere):
		a.tell(kit.Told{Title: "This is the declaration", Kind: widget.ToastInfo})
	case !offer && unpacked == nil:
		words, _, _ := strings.Cut(l.err.Error(), "\n")
		a.tell(kit.Told{Title: "Couldn't look this up", Body: words, Kind: widget.ToastWarning})
	}
	switch {
	case offer && absent != nil:
		title := "Download needed"
		if l.err == nil {
			title = "Showing the best match by name"
		}
		a.tell(kit.Told{Title: title, Body: absent.Error() + ".", Kind: widget.ToastWarning, Button: "Download", Do: kit.Fetch{}})
	case offer:
		title := "Missing packages"
		if l.err == nil {
			title = "Some results may be missing"
		}
		a.tell(kit.Told{Title: title, Body: missing.Error(), Kind: widget.ToastWarning, Button: "Download", Do: kit.Fetch{}})
	case errors.As(l.err, &unpacked) || errors.As(l.Why, &unpacked):
		a.tell(kit.Told{Title: "Couldn't find " + unpacked.Name, Body: unpacked.Error() + ".", Kind: widget.ToastInfo, Button: "Select checkout…", Do: kit.Lend{}})
	case l.err == nil && l.ByName && l.Uses == nil:
		t := kit.Told{Title: "Showing the best match by name", Kind: widget.ToastInfo}
		if l.Why != nil {
			t.Body = kit.Shorten(l.Why.Error(), 300)
		}
		a.tell(t)
	}
}

// hearCode takes what the panes with code ask for. It returns false for anything else.
func (a *app) hearCode(ctx context.Context, in gunim.Intent) bool {
	b := a.browse
	ask := func(words string, do func(context.Context) (browse.Answer, error)) {
		a.again = func() { a.look(ctx, words, do) }
		a.again()
	}
	switch in := in.(type) {
	case kit.Follow:
		ask("Looking up "+in.Name, func(ctx context.Context) (browse.Answer, error) { return b.Follow(ctx, in.At, in.Name) })
	case kit.Usages:
		ask("Finding usages of "+in.Name, func(ctx context.Context) (browse.Answer, error) {
			uses, err := b.Usages(ctx, in.At, in.Name)
			return browse.Answer{Uses: uses}, err
		})
	case kit.Peek:
		ask("Looking up "+in.Name, func(ctx context.Context) (browse.Answer, error) {
			a, err := b.Peek(ctx, in.At, in.Name)
			if a.Peek != nil {
				a.Peek.In = in.In
			}
			return a, err
		})
	case kit.Callers:
		ask("Finding callers of "+in.Name, func(ctx context.Context) (browse.Answer, error) {
			uses, err := b.Callers(ctx, in.At, in.Name)
			return browse.Answer{Uses: uses}, err
		})
	case kit.Implementations:
		ask("Finding implementations of "+in.Name, func(ctx context.Context) (browse.Answer, error) {
			uses, err := b.Implementations(ctx, in.At, in.Name)
			return browse.Answer{Uses: uses}, err
		})
	case code.Find:
		a.look(ctx, "Searching", func(ctx context.Context) (browse.Answer, error) {
			uses, err := b.Search(ctx, in.Text)
			return browse.Answer{Uses: uses}, err
		})
	case code.List:
		go a.named(ctx, b)
	case code.Load:
		go a.read(ctx, b, in)
	case code.Blame:
		go func() {
			bl, err := b.Blame(ctx, in.At)
			if err != nil {
				a.tell(code.Blamed{In: in.In, Failed: kit.Shorten(err.Error(), 300)})
				return
			}
			a.tell(code.Blamed{In: in.In, Blame: bl})
		}()
	case kit.History:
		web, _, _ := strings.Cut(a.mr.URL, "/-/merge_requests/")
		if web != "" && web != a.mr.URL {
			web += "/-/commit/"
		} else {
			web = ""
		}
		a.storyStop()
		ctx, a.storyStop = context.WithCancel(ctx)
		go func() {
			h := code.Historied{At: in.At, Web: web}
			var err error
			if h.Commits, err = b.History(ctx, in.At); ctx.Err() != nil {
				return // another file's were asked for
			} else if err != nil {
				h.Failed = kit.Shorten(err.Error(), 300)
			}
			a.tell(h)
		}()
	case kit.Rest:
		a.restStop()
		ctx, a.restStop = context.WithCancel(ctx)
		go a.about(ctx, b, in)
	case kit.Fetch:
		a.fetch(ctx, "Downloading", b, func(ctx context.Context) error {
			return b.Fetch(ctx, func(s string) { a.tell(kit.Busy{Words: "Downloading: " + kit.Shorten(s, 60)}) })
		})
	case kit.Lend:
		a.lend(ctx, b)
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
		l.Failed = "Couldn't open this file: " + kit.Shorten(err.Error(), 300)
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
			a.tell(kit.Told{Title: "Couldn't list the project's files", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
			a.tell(project.Files{})
		}
		return
	}
	a.tell(project.Files{List: list})
}

// named hands the shell the names that the project's files declare.
func (a *app) named(ctx context.Context, b *browse.Flow) {
	list, err := b.Index(ctx, false)
	if err != nil && ctx.Err() == nil {
		a.tell(kit.Told{Title: "Couldn't list the project's symbols", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
	}
	a.tell(code.Names{List: list})
}

// fetched is the end of a download.
type fetched struct {
	by  *browse.Flow
	err error
}

// lend has the user choose a checkout whose packages the code can use, and keeps the choice.
func (a *app) lend(ctx context.Context, b *browse.Flow) {
	found, err := a.client.ChooseFiles(ctx, driver.ChooseOptions{Title: "Select a checkout of this project with its dependencies installed", Folders: true})
	if err != nil {
		a.tell(kit.Told{Title: "Couldn't open the folder picker", Body: err.Error(), Kind: widget.ToastWarning})
	}
	if len(found) == 0 {
		return
	}
	mr := a.review.Change.MR
	a.fetch(ctx, "Linking dependencies", b, func(ctx context.Context) error {
		if err := b.Lend(ctx, found[0]); err != nil {
			return err
		}
		return a.store.SetLender(mr, found[0])
	})
}

// fetch gets something that is missing, while the reader goes on reading.
func (a *app) fetch(ctx context.Context, words string, b *browse.Flow, do func(context.Context) error) {
	if a.fetching != "" {
		return
	}
	a.fetching = words
	a.tell(kit.Busy{Words: a.fetching})
	ctx, a.fetchStop = context.WithCancel(ctx)
	go func() {
		err := do(ctx)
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
		a.tell(kit.Told{Title: "Something went wrong", Body: kit.Shorten(f.err.Error(), 2000), Kind: widget.ToastError})
	case again != nil:
		a.again = again
		again()
	default:
		a.tell(kit.Told{Title: "Done", Kind: widget.ToastSuccess})
	}
}
