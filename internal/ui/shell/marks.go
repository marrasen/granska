package shell

import (
	"time"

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
	fold := func(n gunim.Node) *widget.Fold {
		f := widget.NewFold(n, false)
		f.Axis = widget.Horizontal
		return f
	}
	m.ticked, m.isSince, m.isNewer = fold(m.tested), fold(m.since), fold(m.newer)
	row := widget.Row(m.isNewer, m.isSince, m.ticked, m.mark)
	row.Gap, row.PartGaps = theme.Fixed[float32](8), true
	return row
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
