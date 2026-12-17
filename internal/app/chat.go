package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	"github.com/marrasen/granska/internal/claude"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/store"
	askui "github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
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

// Start implements [ask.World]. A claude of a version not seen before is first tried in a folder that has a trap in it.
func (w *chatWorld) Start(ctx context.Context, llm, session string, resume bool, say func(string)) (ask.Talker, error) {
	version, err := claude.Version(ctx)
	if err != nil {
		return nil, err
	}
	if w.store.Checked() != version {
		say("Checking that claude " + version + " can be kept to reading")
		if err := claude.Check(ctx); err != nil {
			return nil, err
		}
		if err := w.store.SetChecked(version); err != nil {
			return nil, err
		}
	}
	say("Getting the files ready")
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
	if err := os.WriteFile(filepath.Join(dir, "mr.diff"), patch, 0o600); err != nil {
		return nil, err
	}
	return claude.Start(ctx, claude.Config{Dir: dir, Model: llm, Session: session, Resume: resume})
}

// hearChat takes what the conversation asks for. It returns false for anything else.
func (a *app) hearChat(ctx context.Context, in gunim.Intent) bool {
	var err error
	switch in := in.(type) {
	case askui.Question:
		if in.Model != a.settings.Model {
			a.settings.Model = in.Model
			if err := a.store.SetSettings(a.settings); err != nil {
				a.tell(kit.Told{Title: "Can't keep the choice of model", Body: err.Error(), Kind: widget.ToastWarning})
			}
		}
		err = a.chat.Ask(ctx, in.Text, in.About, a.said.Description, in.Model)
	case askui.Stop:
		a.chat.Stop()
	case askui.Clear:
		err = a.chat.Clear()
	default:
		return false
	}
	if err != nil {
		a.tell(kit.Told{Title: "Not now", Body: err.Error(), Kind: widget.ToastWarning})
	}
	return true
}
