package app

import (
	"context"

	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/ui/kit"
)

// sync asks GitLab what has happened, and then tells the screen.
func (a *app) sync(ctx context.Context) {
	if a.home == nil {
		return
	}
	if a.syncing {
		a.resync = true
		return
	}
	a.syncing = true
	h := a.home
	a.apart(ctx, func() func() {
		err := h.Sync(ctx)
		return func() {
			a.syncing = false
			if err != nil {
				a.say(kit.Told{Title: "Couldn't update the merge request list", Body: err.Error(), Kind: widget.ToastWarning})
			}
			if a.resync || h != a.home {
				a.resync = false
				a.sync(ctx)
			}
			for _, w := range a.windows {
				w.Synced()
			}
			_ = a.refresh(ctx)
		}
	})
}
