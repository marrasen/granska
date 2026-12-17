package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/model"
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

// topic names a merge request among those whose drafts are kept.
func topic(mr model.MR) string { return fmt.Sprintf("%s/%s!%d", mr.Server, mr.Project, mr.IID) }

// draft keeps what the user has written and not sent yet, for as long as granska runs.
func (a *app) draft(mr model.MR, d kit.Draft) {
	if a.drafts[topic(mr)] == nil {
		a.drafts[topic(mr)] = map[string]string{}
	}
	if a.drafts[topic(mr)][d.Key] = d.Text; d.Text == "" {
		delete(a.drafts[topic(mr)], d.Key)
	}
}

// notice shows a notice about a merge request, which names it if another one is open by now, or none.
func (a *app) notice(mr model.MR, t kit.Told) {
	if a.review == nil || topic(a.mr) != topic(mr) {
		t.Title = fmt.Sprintf("!%d: %s", mr.IID, t.Title)
	}
	a.say(t)
}

// write has GitLab take what the user says, and reads what was said again.
func (a *app) write(ctx context.Context, in kit.Say) {
	w, of := a.work, topic(a.mr)
	if a.going[of] == nil {
		a.going[of] = map[string]string{}
	}
	a.going[of][in.Key] = in.Body
	a.apart(ctx, func() func() {
		there, err := w.from.say(ctx, w.project.ID, w.mr, in.Remark)
		return func() {
			delete(a.going[of], in.Key)
			if there && strings.TrimSpace(a.drafts[of][in.Key]) == in.Body { // else there are newer words
				a.draft(w.mr, kit.Draft{Key: in.Key})
			}
			here := a.review != nil && topic(a.mr) == topic(w.mr)
			if err == nil {
				if here {
					a.tell(kit.Said{Key: in.Key, There: true})
					a.discuss(ctx)
				}
				a.notice(w.mr, kit.Told{Title: "Your comment is in GitLab now", Kind: widget.ToastSuccess})
				return
			}
			words := kit.Shorten(err.Error(), 400)
			if needs := "Merge Request: Create and Update"; refused(err) {
				if in.Thread == "" && in.On == nil {
					needs = "Work Item: Create"
				}
				words += ". The token needs " + needs + ", which you can give it in GitLab"
			}
			if there {
				a.notice(w.mr, kit.Told{Title: "Your answer is there, but the thread isn't changed", Body: words, Kind: widget.ToastWarning})
			} else if !here {
				a.notice(w.mr, kit.Told{Title: "Your comment isn't in GitLab", Body: words + " What you wrote is still there when you open it again.", Kind: widget.ToastError})
			}
			if here {
				a.tell(kit.Said{Key: in.Key, Failed: words, There: there})
				a.discuss(ctx) // it may have got there without our hearing of it
			}
		}
	})
}

// approve approves the version on screen, or takes that back, and reads how it stands again.
func (a *app) approve(ctx context.Context, on bool) {
	w := a.work
	a.apart(ctx, func() func() {
		failed, err := "Your approval is still there", error(nil)
		if on {
			failed, err = "It isn't approved", w.from.Approve(ctx, w.project.ID, w.mr.IID, w.mr.Head)
		} else {
			err = w.from.Unapprove(ctx, w.project.ID, w.mr.IID)
		}
		return func() {
			var e *gitlab.Error
			switch errors.As(err, &e); {
			case err == nil && on:
				a.notice(w.mr, kit.Told{Title: "Approved", Kind: widget.ToastSuccess})
			case err == nil:
				a.notice(w.mr, kit.Told{Title: "Your approval is taken back", Kind: widget.ToastSuccess})
			case e != nil && e.Status == http.StatusConflict && a.review == w.review:
				a.tell(kit.Told{Title: failed, Body: "Somebody has pushed a newer version than the one you are reading.", Kind: widget.ToastWarning, Button: "Show new version", Do: shell.Renew{}})
			case e != nil && e.Status == http.StatusUnauthorized: // what GitLab says to one who may not approve
				a.notice(w.mr, kit.Told{Title: failed, Body: "GitLab says that you may not approve this one. It may be your own.", Kind: widget.ToastError})
			default:
				words := kit.Shorten(err.Error(), 400)
				if refused(err) {
					words += ". The token needs Merge Request: Approve, which you can give it in GitLab"
				}
				a.notice(w.mr, kit.Told{Title: failed, Body: words, Kind: widget.ToastError})
			}
			if a.review == w.review {
				a.discuss(ctx)
			}
		}
	})
}

// hearMark takes what the shell asks about the mark and the version. It returns false for anything else.
func (a *app) hearMark(ctx context.Context, in gunim.Intent) bool {
	if a.from == nil {
		return false
	}
	h, w := a.home, a.work
	switch in.(type) {
	case shell.Mark, shell.Unmark, shell.Since:
		if h == nil {
			a.tell(kit.Told{Title: "That can't be done now", Body: "The list of merge requests on this computer can't be read, and it says which version you have reviewed.", Kind: widget.ToastWarning})
			return true
		}
	}
	do := func(failed string, work func() error) {
		if a.marking {
			return
		}
		a.marking = true
		a.tell(a.standing())
		a.apart(ctx, func() func() {
			err := work()
			return func() {
				if a.review == w.review {
					a.marking = false
				}
				if a.review != nil {
					a.tell(a.standing()) // another version of the same may be open by now
				} else {
					_ = a.refresh(ctx)
				}
				if errors.Is(err, home.ErrKeep) {
					a.notice(w.mr, kit.Told{Title: "GitLab knows, but this computer can't keep it", Body: kit.Shorten(err.Error(), 400), Kind: widget.ToastWarning})
				} else if err != nil {
					words := kit.Shorten(err.Error(), 400)
					if refused(err) {
						words += ". The token needs Work Item: Create, Update and Delete, which you can give it in GitLab"
					}
					a.notice(w.mr, kit.Told{Title: failed, Body: words, Kind: widget.ToastError})
				} else if a.review == w.review && a.standing().Reviewed {
					a.tell(kit.Told{Title: "Marked as reviewed", Body: "A comment and a reaction in GitLab say so.", Kind: widget.ToastSuccess})
				}
			}
		})
	}
	switch in := in.(type) {
	case kit.Say:
		a.write(ctx, in)
	case shell.Approve:
		a.approve(ctx, in.On)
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
