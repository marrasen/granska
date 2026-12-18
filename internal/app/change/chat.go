package change

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/claude"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/reference"
	"github.com/marrasen/granska/internal/store"
	"github.com/marrasen/granska/internal/t3"
	askui "github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/kit"
)

// chatWorld starts claude in the folder with the checkouts.
type chatWorld struct {
	*world
	store store.Store
}

// Session implements [ask.World]: a random UUID.
func (w *chatWorld) Session() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // it never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// patchFile holds the change, beside the checkouts, for the assistant to read.
const patchFile = "mr.diff"

// Start implements [ask.World]. A claude of a version not seen before is first tried in a folder that has a trap in it.
func (w *chatWorld) Start(ctx context.Context, mind ask.Mind, session string, resume bool, say func(string)) (ask.Talker, error) {
	version, err := claude.Version(ctx)
	if err != nil {
		return nil, err
	}
	if w.store.Checked() != version {
		say("Checking that claude " + version + " can be limited to read-only access")
		if err := claude.Check(ctx); err != nil {
			return nil, err
		}
		if err := w.store.SetChecked(version); err != nil {
			return nil, err
		}
	}
	say("Preparing files")
	head, err := w.Checkout(ctx, w.mr.Head, false)
	if err != nil {
		return nil, err
	}
	if _, err := w.Checkout(ctx, w.mr.Base, true); err != nil {
		return nil, err
	}
	patch, err := w.repo.Patch(ctx, w.mr.Base, w.mr.Head)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(head)
	if err := os.WriteFile(filepath.Join(dir, patchFile), patch, 0o600); err != nil {
		return nil, err
	}
	return claude.Start(context.WithoutCancel(ctx), claude.Config{Dir: dir, Model: mind.Model, Effort: mind.Effort, Session: session, Resume: resume})
}

// hearChat takes what the conversation asks for. It returns false for anything else.
func (w *Window) hearChat(ctx context.Context, in gunim.Intent) bool {
	var err error
	switch in := in.(type) {
	case askui.Question:
		if in.Model != w.settings.Model || in.Effort != w.settings.Effort {
			w.settings.Model, w.settings.Effort = in.Model, in.Effort
			if err := w.host.Keep(func(s *store.Settings) { s.Model, s.Effort = in.Model, in.Effort }); err != nil {
				w.tell(kit.Told{Title: "Couldn't save the model and effort setting", Body: err.Error(), Kind: widget.ToastWarning})
			}
		}
		err = w.chat.Ask(ctx, in.Text, in.About, w.said.Description, in.Mind)
		if err == nil {
			w.host.Notes.Draft(Topic(w.mr), kit.Draft{Key: askui.DraftKey})
		} else {
			w.tell(askui.Again{Question: in})
		}
	case kit.Draft:
		w.host.Notes.Draft(Topic(w.mr), in)
	case askui.Stop:
		w.chat.Stop()
	case askui.Clear:
		err = w.chat.Clear()
	case askui.Elsewhere:
		w.elsewhere(ctx, in)
	default:
		return false
	}
	if err != nil {
		w.tell(kit.Told{Title: "Couldn't do that now", Body: err.Error(), Kind: widget.ToastWarning})
	}
	return true
}

// elsewhere opens the thread in T3 Code that made the change, with a question written in it. The user sends it.
func (w *Window) elsewhere(ctx context.Context, in askui.Elsewhere) {
	name := w.host.Store.Thread(w.mr)
	if in.Link != "" {
		var err error
		if name, err = t3.Thread(in.Link); err == nil {
			err = w.host.Store.SetThread(w.mr, name)
		}
		if err != nil {
			w.tell(kit.Told{Title: "Couldn't open the thread", Body: err.Error(), Kind: widget.ToastWarning})
			return
		}
	}
	if name == "" || in.Other {
		w.tell(askui.Which{})
		return
	}
	words := fmt.Sprintf("Merge request !%d: %s\n%s\n", w.mr.IID, w.mr.Title, w.mr.URL)
	if q := in.About; q != nil {
		p := model.Place{Commit: w.review.Change.MR.Head, Path: q.At.Path, First: q.First + 1, Last: q.Last + 1, Library: q.At.Outside}
		if q.At.Old {
			p.Commit = w.review.Change.MR.Base
		}
		words = reference.Text(w.review.Change.MR, p)
	}
	link, ok := t3.Draft(name, words+"\n"+in.Text)
	if !ok {
		w.tell(kit.Told{Title: "The question is too long to send", Body: "Shorten it, or copy and paste it into T3 Code yourself.", Kind: widget.ToastWarning})
		return
	}
	go func() {
		s := proc.Spec{Kind: proc.Opener, Dir: os.TempDir(), Path: "xdg-open", Args: []string{link}}
		switch runtime.GOOS {
		case "windows":
			s.Path, s.Args = "rundll32", []string{"url.dll,FileProtocolHandler", link}
		case "darwin":
			s.Path = "open"
		}
		if _, err := proc.Run(ctx, s); err != nil {
			w.tell(kit.Told{Title: "Couldn't open T3 Code", Body: kit.Shorten(err.Error(), 300), Kind: widget.ToastWarning})
		}
	}()
}
