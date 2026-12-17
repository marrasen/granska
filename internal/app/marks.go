package app

import (
	"context"
	"fmt"

	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/shell"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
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
				a.say(kit.Told{Title: "Can't keep the list of merge requests", Body: err.Error(), Kind: widget.ToastWarning})
			}
			if a.resync || h != a.home {
				a.resync = false
				a.sync(ctx)
			}
			if a.screen == "shell" {
				a.stand(ctx)
				return
			}
			_ = a.refresh(ctx)
		}
	})
}

// standing is how the merge request that is open stands.
func (a *app) standing() shell.Standing {
	s := shell.Standing{Busy: a.marking}
	if a.home == nil || a.from == nil {
		return s
	}
	i, ok := a.home.Item(a.mr.Project, a.mr.IID)
	if !ok {
		return s
	}
	s.Newer = i.MR.Head != a.mr.Head && i.MR.Head != "" && i.MR.Updated.After(a.mr.Updated)
	if i.Mark != nil {
		s.Tested = i.Mark.Tested
		s.Reviewed = i.Mark.Head == a.mr.Head || i.Same == a.mr.Head
		s.Changed = !s.Reviewed
	}
	return s
}

// stand tells the shell how the merge request stands now. What was said about it is read again if something happened.
func (a *app) stand(ctx context.Context) {
	a.tell(a.standing())
	if i, ok := a.home.Item(a.mr.Project, a.mr.IID); ok && i.MR.Head == a.mr.Head && i.MR.Updated.After(a.mr.Updated) {
		a.mr.Updated, a.mr.State = i.MR.Updated, i.MR.State
		a.discuss(ctx)
	}
}

// write has GitLab take what the user says, and reads what was said again.
func (a *app) write(ctx context.Context, in kit.Say) {
	w := a.work
	a.apart(ctx, func() func() {
		there, err := w.from.say(ctx, w.project.ID, w.mr, in.Remark)
		return func() {
			if a.review != w.review {
				return
			}
			if err == nil {
				a.tell(kit.Said{Key: in.Key, There: true})
				a.tell(kit.Told{Title: "It is in GitLab now", Kind: widget.ToastSuccess})
				a.discuss(ctx)
				return
			}
			words := kit.Shorten(err.Error(), 400)
			if needs := "Merge Request: Create and Update"; refused(err) {
				if in.Thread == "" && in.On == nil {
					needs = "Work Item: Create"
				}
				words += ". The token needs " + needs + ", which you can give it in GitLab"
			}
			a.tell(kit.Said{Key: in.Key, Failed: words, There: there})
			if there {
				a.tell(kit.Told{Title: "Your answer is there, but the thread isn't changed", Body: words, Kind: widget.ToastWarning})
			}
			a.discuss(ctx) // it may have got there without our hearing of it
		}
	})
}

// hearMark takes what the shell asks about the mark and the version. It returns false for anything else.
func (a *app) hearMark(ctx context.Context, in gunim.Intent) bool {
	if a.from == nil || a.home == nil {
		return false
	}
	h, w := a.home, a.work
	do := func(failed string, work func() error) {
		if a.marking {
			return
		}
		a.marking = true
		a.tell(a.standing())
		a.apart(ctx, func() func() {
			err := work()
			return func() {
				if a.review != w.review {
					return // another one is open by now
				}
				a.marking = false
				a.tell(a.standing())
				if err != nil {
					words := kit.Shorten(err.Error(), 400)
					if refused(err) {
						words += ". The token needs Work Item: Create, Update and Delete, which you can give it in GitLab"
					}
					a.tell(kit.Told{Title: failed, Body: words, Kind: widget.ToastError})
				} else if a.standing().Reviewed {
					a.tell(kit.Told{Title: "Marked as reviewed", Body: "A comment and a reaction in GitLab say so.", Kind: widget.ToastSuccess})
				}
			}
		})
	}
	switch in := in.(type) {
	case kit.Say:
		a.write(ctx, in)
	case shell.Mark:
		do("It isn't marked", func() error { return h.Mark(ctx, w.project, w.mr, in.Tested) })
	case shell.Unmark:
		do("The mark is still there", func() error { return h.Unmark(ctx, w.project, w.mr) })
	case shell.Since:
		a.since(ctx, in.On)
		_ = a.refresh(ctx)
	case shell.Renew:
		a.openMR(ctx, fmt.Sprintf("%s/%s/-/merge_requests/%d", w.mr.Server, w.mr.Project, w.mr.IID), "")
		_ = a.refresh(ctx)
	default:
		return false
	}
	return true
}
