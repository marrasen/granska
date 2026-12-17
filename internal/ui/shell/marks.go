package shell

import (
	"strings"
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// stand has the controls that mark the merge request, and those for its versions.
type stand struct {
	now          Standing
	tested       *widget.Checkbox
	mark         *widget.Button
	since, newer *widget.Button
	approval     *model.Approval
	approve      *widget.IconButton
	isOpen       *widget.Fold // round the button that approves
	ticked       *widget.Fold // the box, which is of no use once marked
	isSince      *widget.Fold
	isNewer      *widget.Fold
}

func (s *Shell) marks() gunim.Node {
	m := &s.stand
	m.tested, m.mark = widget.NewCheckbox("Tested"), widget.NewButton("Mark as reviewed")
	m.mark.Icon, m.mark.KeepFocus, m.tested.KeepFocus = icon.CircleCheck, true, true
	m.mark.OnClick = func(u *gunim.UI) gunim.Intent {
		switch {
		case m.now.Busy:
		case m.now.Reviewed:
			s.tell(kit.Told{Title: "Take the mark back?", Body: "Its comment and reaction in GitLab go away, and the merge request is to be reviewed again.",
				Kind: widget.ToastInfo, Button: "Take it back", Do: Unmark{}}, u)
		default:
			return Mark{m.tested.Checked()}
		}
		return nil
	}
	m.since, m.newer = widget.NewButton("Since your review"), widget.NewButton("Show new version")
	if s.change.Since {
		m.since.Label = "The whole change"
	}
	m.since.KeepFocus, m.newer.KeepFocus = true, true
	m.since.OnClick, m.newer.OnClick = widget.Sends(Since{!s.change.Since}), widget.Sends(Renew{})
	m.approve = widget.NewIconButton(icon.ThumbsUp, "")
	m.approve.KeepFocus, m.approve.OnClick = true, func(u *gunim.UI) gunim.Intent {
		if m.approval.Mine {
			s.tell(kit.Told{Title: "Take your approval back?", Kind: widget.ToastInfo, Button: "Take it back", Do: Approve{false}}, u)
		} else {
			s.tell(kit.Told{Title: "Approve the version you are reading?", Body: "Everyone in the project can see it, and GitLab tells its author. It isn't the same as your mark.",
				Kind: widget.ToastInfo, Button: "Approve", Do: Approve{true}}, u)
		}
		return nil
	}
	fold := func(n gunim.Node) *widget.Fold {
		f := widget.NewFold(n, false)
		f.Axis = widget.Horizontal
		return f
	}
	m.ticked, m.isSince, m.isNewer, m.isOpen = fold(m.tested), fold(m.since), fold(m.newer), fold(m.approve)
	row := widget.Row(m.isNewer, m.isSince, m.ticked, m.mark, m.isOpen)
	row.Gap, row.PartGaps = theme.Fixed[float32](8), true
	return row
}

// setApproval shows who has approved the merge request, if it is open and the user has a say in it.
func (m *stand) setApproval(now *model.Approval, u *gunim.UI) {
	if m.approve == nil {
		return // a local change
	}
	if m.isOpen.SetOpen(now != nil && (now.Mine || now.May), u); now == nil {
		return
	}
	m.approval = now
	m.approve.Active = now.Mine
	m.approve.Tooltip = "Approve in GitLab"
	if now.Mine {
		m.approve.Tooltip = "You have approved this. Click to take it back"
	} else if len(now.By) > 0 {
		m.approve.Tooltip += ", as " + strings.Join(now.By, ", ") + " did"
	}
	u.Invalidate()
}

func (m *stand) set(now Standing, u *gunim.UI) {
	if m.mark == nil {
		return // a local change
	}
	m.now = now
	m.mark.Label, m.mark.Kind = "Mark as reviewed", widget.ButtonPrimary
	switch {
	case now.Busy:
		m.mark.Label, m.mark.Kind = "Telling GitLab", widget.ButtonPlain
	case now.Reviewed && now.Tested:
		m.mark.Label, m.mark.Kind = "Reviewed and tested", widget.ButtonPlain
	case now.Reviewed:
		m.mark.Label, m.mark.Kind = "Reviewed", widget.ButtonPlain
	}
	m.ticked.SetOpen(!now.Reviewed && !now.Busy, u)
	m.isSince.SetOpen(now.Changed || m.since.Label != "Since your review", u)
	m.isNewer.SetOpen(now.Newer, u)
	if u != nil {
		u.Invalidate()
	}
}

// place is where in the diff the reader is.
func (s *Shell) place() Reading {
	viewed, all := s.diff.Progress()
	return Reading{At: s.diff.Where(), Viewed: viewed, Files: all}
}

// moved tells the application where the reader is, once they have stayed for a moment.
func (s *Shell) moved(u *gunim.UI) {
	s.still()
	s.still = u.After(time.Second, func(u *gunim.UI) { u.Send(s, s.place()) })
}
