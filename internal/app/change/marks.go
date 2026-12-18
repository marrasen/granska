package change

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/shell"
)

// standing is how the merge request that is open stands.
func (w *Window) standing() shell.Standing {
	s := shell.Standing{Busy: w.marking}
	h, _ := w.host.Home()
	if h == nil || w.from == nil {
		return s
	}
	i, ok := h.Item(w.mr.Project, w.mr.IID)
	if !ok {
		return s
	}
	s.Newer = i.MR.Head != w.mr.Head && i.MR.Head != "" && i.MR.Updated.After(w.mr.Updated)
	if i.Mark != nil {
		s.Tested = i.Mark.Tested
		s.Reviewed = i.Mark.Head == w.mr.Head || i.Same == w.mr.Head
		s.Changed = !s.Reviewed
	}
	return s
}

// stand tells the shell how the merge request stands now. What was said about it is read again if something happened.
func (w *Window) stand(ctx context.Context) {
	w.tell(w.standing())
	h, _ := w.host.Home()
	if h == nil {
		return
	}
	if i, ok := h.Item(w.mr.Project, w.mr.IID); ok && i.MR.Head == w.mr.Head && i.MR.Updated.After(w.mr.Updated) {
		w.mr.Updated, w.mr.State = i.MR.Updated, i.MR.State
		w.discuss(ctx)
	}
}

// Topic names a merge request among the windows and the drafts.
func Topic(mr model.MR) string { return fmt.Sprintf("%s/%s!%d", mr.Server, mr.Project, mr.IID) }

// write has GitLab take what the user says, and reads what was said again.
func (w *Window) write(ctx context.Context, in kit.Say) {
	was, of := w.work, Topic(w.mr)
	w.host.Notes.Send(of, in.Key, in.Body)
	w.apart(ctx, func() func() {
		there, err := was.from.Say(context.WithoutCancel(ctx), was.project.ID, was.mr, in.Remark)
		w.host.Notes.Sent(of, in.Key, in.Body, there)
		return func() {
			here := w.review != nil
			if err == nil {
				if here {
					w.tell(kit.Said{Key: in.Key, There: true})
					w.discuss(ctx)
				}
				w.say(kit.Told{Title: "Comment posted", Kind: widget.ToastSuccess})
				return
			}
			words := kit.Shorten(err.Error(), 400)
			if needs := "Merge Request: Create and Update"; lab.Refused(err) {
				if in.Thread == "" && in.On == nil {
					needs = "Work Item: Create"
				}
				words += ". The token needs the " + needs + " permission, which you can add in GitLab"
			}
			if there {
				w.say(kit.Told{Title: "Reply posted, but the thread wasn't updated", Body: words, Kind: widget.ToastWarning})
			} else if !here {
				w.say(kit.Told{Title: "Couldn't post the comment", Body: words + ". Your text is kept as a draft.", Kind: widget.ToastError})
			}
			if here {
				w.tell(kit.Said{Key: in.Key, Failed: words, There: there})
				w.discuss(ctx) // it may have got there without our hearing of it
			}
		}
	})
}

// approve approves the version on screen, or takes that back, and reads how it stands again.
func (w *Window) approve(ctx context.Context, on bool) {
	was := w.work
	w.apart(ctx, func() func() {
		failed, err := "Couldn't remove the approval", error(nil)
		if on {
			failed, err = "Couldn't approve", was.from.Approve(ctx, was.project.ID, was.mr.IID, was.mr.Head)
		} else {
			err = was.from.Unapprove(ctx, was.project.ID, was.mr.IID)
		}
		return func() {
			var e *gitlab.Error
			switch errors.As(err, &e); {
			case err == nil && on:
				w.say(kit.Told{Title: "Approved", Kind: widget.ToastSuccess})
			case err == nil:
				w.say(kit.Told{Title: "Approval removed", Kind: widget.ToastSuccess})
			case e != nil && e.Status == http.StatusConflict && w.review == was.review:
				w.tell(kit.Told{Title: failed, Body: "Someone pushed a newer version than the one you're viewing.", Kind: widget.ToastWarning, Button: "Show new version", Do: shell.Renew{}})
			case e != nil && e.Status == http.StatusUnauthorized: // what GitLab says to one who may not approve
				w.say(kit.Told{Title: failed, Body: "GitLab doesn't allow you to approve this merge request. It may be your own.", Kind: widget.ToastError})
			default:
				words := kit.Shorten(err.Error(), 400)
				if lab.Refused(err) {
					words += ". The token needs the Merge Request: Approve permission, which you can add in GitLab"
				}
				w.say(kit.Told{Title: failed, Body: words, Kind: widget.ToastError})
			}
			if w.review == was.review {
				w.discuss(ctx)
			}
		}
	})
}

// hearMark takes what the shell asks about the mark and the version. It returns false for anything else.
func (w *Window) hearMark(ctx context.Context, in gunim.Intent) bool {
	if w.from == nil {
		return false
	}
	h, _ := w.host.Home()
	was := w.work
	switch in.(type) {
	case shell.Mark, shell.Unmark, shell.Since:
		if h == nil {
			w.tell(kit.Told{Title: "Can't change the reviewed mark", Body: "Couldn't read the local merge request list, which records the version you reviewed.", Kind: widget.ToastWarning})
			return true
		}
	}
	do := func(failed string, work func() error) {
		if w.marking {
			return
		}
		w.marking = true
		w.tell(w.standing())
		w.apart(ctx, func() func() {
			err := work()
			return func() {
				if w.review == was.review {
					w.marking = false
				}
				w.tell(w.standing()) // another version of the same may be open by now
				w.host.Marked()
				if errors.Is(err, home.ErrKeep) {
					w.say(kit.Told{Title: "Saved in GitLab, but couldn't save locally", Body: kit.Shorten(err.Error(), 400), Kind: widget.ToastWarning})
				} else if err != nil {
					words := kit.Shorten(err.Error(), 400)
					if lab.Refused(err) {
						words += ". The token needs the Work Item: Create, Update and Delete permissions, which you can add in GitLab"
					}
					w.say(kit.Told{Title: failed, Body: words, Kind: widget.ToastError})
				} else if w.review == was.review && w.standing().Reviewed {
					w.tell(kit.Told{Title: "Marked as reviewed", Body: "A comment and a reaction were added in GitLab.", Kind: widget.ToastSuccess})
				}
			}
		})
	}
	switch in := in.(type) {
	case kit.Say:
		w.write(ctx, in)
	case shell.Approve:
		w.approve(ctx, in.On)
	case shell.Mark:
		do("Couldn't mark as reviewed", func() error { return h.Mark(context.WithoutCancel(ctx), was.project, was.mr, in.Tested) })
	case shell.Unmark:
		do("Couldn't remove the reviewed mark", func() error { return h.Unmark(context.WithoutCancel(ctx), was.project, was.mr) })
	case shell.Since:
		w.since(ctx, in.On)
	case shell.Renew:
		w.openMR(ctx, Address(was.mr), "")
	default:
		return false
	}
	return true
}
