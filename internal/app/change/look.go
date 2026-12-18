package change

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/granska/internal/ui/code"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/project"
	"github.com/marrasen/granska/internal/ui/shell"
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
func (w *Window) tell(patch any) { _ = w.client.Patch("shell", patch) }

// say hands it to the screen there is, whichever that is.
func (w *Window) say(patch any) { _ = w.client.Patch(w.screen, patch) }

// look does a lookup apart from the window. Another one asked for meanwhile takes its place.
func (w *Window) look(ctx context.Context, words string, do func(context.Context) (browse.Answer, error)) {
	w.lookStop()
	w.lookTurn++
	turn := w.lookTurn
	ctx, w.lookStop = context.WithCancel(ctx)
	busy := time.AfterFunc(slow, func() { w.tell(kit.Busy{Words: words}) })
	go func() {
		answer, err := do(ctx)
		busy.Stop()
		select {
		case w.looked <- looked{turn, answer, err}:
		case <-ctx.Done():
		}
	}()
}

// arrive shows what a lookup found.
func (w *Window) arrive(l looked) {
	w.tell(kit.Busy{Words: w.fetching})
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
		w.again = nil
	}
	offer := lacks && w.fetching == "" // and the question is asked again after the download
	switch {
	case l.err == nil && l.Peek != nil:
		go w.tell(code.Peeked{In: l.Peek.In, From: l.Peek.From, To: l.To, Text: l.Peek.Text, Last: l.Peek.Last, Colours: codeview.Colour(l.Peek.Text, tsx.ForName(l.To.Path))})
	case l.err == nil && l.Uses != nil:
		w.tell(code.Listed{Uses: l.Uses})
	case l.err == nil:
		w.tell(shell.Goto{At: l.To})
	case errors.Is(l.err, browse.ErrNothing):
		w.tell(kit.Told{Title: "No declaration found", Kind: widget.ToastInfo})
	case errors.Is(l.err, browse.ErrHere):
		w.tell(kit.Told{Title: "This is the declaration", Kind: widget.ToastInfo})
	case !offer && unpacked == nil:
		words, _, _ := strings.Cut(l.err.Error(), "\n")
		w.tell(kit.Told{Title: "Couldn't look this up", Body: words, Kind: widget.ToastWarning})
	}
	switch {
	case offer && absent != nil:
		title := "Download needed"
		if l.err == nil {
			title = "Showing the best match by name"
		}
		w.tell(kit.Told{Title: title, Body: absent.Error() + ".", Kind: widget.ToastWarning, Button: "Download", Do: kit.Fetch{}})
	case offer:
		title := "Missing packages"
		if l.err == nil {
			title = "Some results may be missing"
		}
		w.tell(kit.Told{Title: title, Body: missing.Error(), Kind: widget.ToastWarning, Button: "Download", Do: kit.Fetch{}})
	case errors.As(l.err, &unpacked) || errors.As(l.Why, &unpacked):
		w.tell(kit.Told{Title: "Couldn't find " + unpacked.Name, Body: unpacked.Error() + ".", Kind: widget.ToastInfo, Button: "Select checkout…", Do: kit.Lend{}})
	case l.err == nil && l.ByName && l.Uses == nil:
		t := kit.Told{Title: "Showing the best match by name", Kind: widget.ToastInfo}
		if l.Why != nil {
			t.Body = kit.Shorten(l.Why.Error(), 300)
		}
		w.tell(t)
	}
}

// hearCode takes what the panes with code ask for. It returns false for anything else.
func (w *Window) hearCode(ctx context.Context, in gunim.Intent) bool {
	b := w.browse
	ask := func(words string, do func(context.Context) (browse.Answer, error)) {
		w.again = func() { w.look(ctx, words, do) }
		w.again()
	}
	switch in := in.(type) {
	case kit.Compare:
		if w.repo.Dir != "" && w.host.Compare != nil {
			w.host.Compare(w.repo.Dir, in)
		}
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
		w.look(ctx, "Searching", func(ctx context.Context) (browse.Answer, error) {
			uses, err := b.Search(ctx, in.Text)
			return browse.Answer{Uses: uses}, err
		})
	case code.List:
		go w.named(ctx, b)
	case code.Load:
		go w.read(ctx, b, in)
	case code.Blame:
		go func() {
			bl, err := b.Blame(ctx, in.At)
			if err != nil {
				w.tell(code.Blamed{In: in.In, Failed: kit.Shorten(err.Error(), 300)})
				return
			}
			w.tell(code.Blamed{In: in.In, Blame: bl})
		}()
	case kit.History:
		web, _, _ := strings.Cut(w.mr.URL, "/-/merge_requests/")
		if web != "" && web != w.mr.URL {
			web += "/-/commit/"
		} else {
			web = ""
		}
		w.storyStop()
		ctx, w.storyStop = context.WithCancel(ctx)
		go func() {
			h := code.Historied{At: in.At, Web: web}
			var err error
			if h.Commits, err = b.History(ctx, in.At); ctx.Err() != nil {
				return // another file's were asked for
			} else if err != nil {
				h.Failed = kit.Shorten(err.Error(), 300)
			}
			w.tell(h)
		}()
	case kit.Rest:
		w.restStop()
		ctx, w.restStop = context.WithCancel(ctx)
		go w.about(ctx, b, in)
	case kit.Fetch:
		w.fetch(ctx, "Downloading", b, func(ctx context.Context) error {
			return b.Fetch(ctx, func(s string) { w.tell(kit.Busy{Words: "Downloading: " + kit.Shorten(s, 60)}) })
		})
	case kit.Lend:
		w.lend(ctx, b)
	default:
		return false
	}
	return true
}

// read reads a file for a pane.
func (w *Window) read(ctx context.Context, b *browse.Flow, in code.Load) {
	f, err := b.Open(ctx, in.At)
	l := code.Loaded{In: in.In, File: f}
	if err != nil {
		l.Failed = "Couldn't open this file: " + kit.Shorten(err.Error(), 300)
	} else {
		l.Colours = codeview.Colour(f.Text, tsx.ForName(in.At.Path))
	}
	w.tell(l)
}

// about tells a pane what the name under the pointer is. What can't be told isn't: nobody asked in so many words.
func (w *Window) about(ctx context.Context, b *browse.Flow, in kit.Rest) {
	text, doc, err := b.Hover(ctx, in.At)
	if err == nil && ctx.Err() == nil {
		w.tell(code.About{In: in.In, At: in.At, Code: text, Doc: doc, Colours: codeview.Colour(text, tsx.ForName(in.At.Path))})
	}
}

// listed hands the shell the project's files.
func (w *Window) listed(ctx context.Context, b *browse.Flow) {
	list, err := b.Files(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.tell(kit.Told{Title: "Couldn't list the project's files", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
			w.tell(project.Files{})
		}
		return
	}
	w.tell(project.Files{List: list})
}

// named hands the shell the names that the project's files declare.
func (w *Window) named(ctx context.Context, b *browse.Flow) {
	list, err := b.Index(ctx, false)
	if err != nil && ctx.Err() == nil {
		w.tell(kit.Told{Title: "Couldn't list the project's symbols", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
	}
	w.tell(code.Names{List: list})
}

// fetched is the end of a download.
type fetched struct {
	by  *browse.Flow
	err error
}

// lend has the user choose a checkout whose packages the code can use, and keeps the choice.
func (w *Window) lend(ctx context.Context, b *browse.Flow) {
	found, err := w.client.ChooseFiles(ctx, driver.ChooseOptions{Title: "Select a checkout of this project with its dependencies installed", Folders: true})
	if err != nil {
		w.tell(kit.Told{Title: "Couldn't open the folder picker", Body: err.Error(), Kind: widget.ToastWarning})
	}
	if len(found) == 0 {
		return
	}
	mr := w.review.Change.MR
	w.fetch(ctx, "Linking dependencies", b, func(ctx context.Context) error {
		if err := b.Lend(ctx, found[0]); err != nil {
			return err
		}
		return w.host.Store.SetLender(mr, found[0])
	})
}

// fetch gets something that is missing, while the reader goes on reading.
func (w *Window) fetch(ctx context.Context, words string, b *browse.Flow, do func(context.Context) error) {
	if w.fetching != "" {
		return
	}
	w.fetching = words
	w.tell(kit.Busy{Words: w.fetching})
	ctx, w.fetchStop = context.WithCancel(ctx)
	go func() {
		err := do(ctx)
		select {
		case w.fetched <- fetched{b, err}:
		case <-ctx.Done():
		}
	}()
}

// endFetch stops a download, if there is one.
func (w *Window) endFetch() {
	w.fetchStop()
	w.fetching, w.again = "", nil
}

// arrived asks once more what the packages were missing for.
func (w *Window) arrived(f fetched) {
	if f.by != w.browse || w.fetching == "" {
		return // the change it was for has been left
	}
	again := w.again
	w.endFetch()
	w.tell(kit.Busy{})
	switch {
	case f.err != nil:
		w.tell(kit.Told{Title: "Something went wrong", Body: kit.Shorten(f.err.Error(), 2000), Kind: widget.ToastError})
	case again != nil:
		w.again = again
		again()
	default:
		w.tell(kit.Told{Title: "Done", Kind: widget.ToastSuccess})
	}
}
