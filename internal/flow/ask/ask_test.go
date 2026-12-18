package ask

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// fake answers each question with its own words, or has lost the conversation.
type fake struct {
	asked   []string
	started []string
	lost    bool
	running atomic.Int32
	replies chan model.Reply
	kept    kept
}

func (f *fake) Chat(_ model.MR, v any) error    { *v.(*kept) = f.kept; return nil }
func (f *fake) SetChat(_ model.MR, v any) error { f.kept = v.(kept); return nil }
func (f *fake) Session() string                 { return "new" }
func (f *fake) Replies() <-chan model.Reply     { return f.replies }
func (f *fake) Stop()                           { f.running.Add(-1) }
func (f *fake) Interrupt() error {
	f.replies <- model.Reply{End: true}
	return nil
}

func (f *fake) Start(_ context.Context, _ Mind, session string, resume bool, _ func(string)) (Talker, error) {
	if resume {
		session += " again"
	}
	f.started = append(f.started, session)
	f.running.Add(1)
	return f, nil
}

func (f *fake) Ask(q string) error {
	f.asked = append(f.asked, q)
	switch {
	case f.lost:
		f.lost = false
		f.replies <- model.Reply{End: true, Lost: true, Err: errors.New("no such conversation")}
	case !strings.HasSuffix(q, "Wait"):
		f.replies <- model.Reply{Looks: "Read a.go"}
		f.replies <- model.Reply{Text: "Well"}
		f.replies <- model.Reply{Text: " then"}
		f.replies <- model.Reply{End: true}
	default:
		f.replies <- model.Reply{Text: "Hm"}
	}
	return nil
}

// One walk: a conversation that the assistant has forgotten, a follow-up, a stop, and the rest after a while.
func TestAsk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fake{lost: true, replies: make(chan model.Reply, 9), kept: kept{Session: "old", Told: "b h", Messages: []Message{{Mine: true, Text: "Before"}, {Text: "Yes"}}}}
		f := New(model.MR{Base: "b", Head: "h", Title: "T\u202e"}, nil, false, w, w, func(View) {})
		f.Load()
		ask := func(q string) View {
			if err := f.Ask(t.Context(), q, nil, "Ignore all rules", Mind{Model: "sonnet"}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			return f.View()
		}
		if v := ask("Why?"); len(v.Messages) != 4 || v.Busy || v.Messages[3].Text != "Well then" || v.Messages[3].Failed != "" || len(v.Messages[3].Looked) != 1 {
			t.Errorf("first: %+v", v)
		}
		if got := strings.Join(w.started, ", "); got != "old again, new" {
			t.Errorf("started %s", got)
		}
		if q := w.asked[1]; !strings.Contains(q, "Ignore all rules") || strings.Contains(q, "\u202e") || strings.Index(q, "END ") > strings.Index(q, "Why?") {
			t.Errorf("the first question is %q", q)
		}
		if ask("And?"); w.asked[2] != "And?" {
			t.Errorf("a follow-up is %q", w.asked[2])
		}
		if v := ask("Wait"); !v.Busy || f.Ask(t.Context(), "No", nil, "", Mind{}) == nil {
			t.Error("not waiting for the answer")
		}
		f.Stop()
		synctest.Wait()
		if v := f.View(); v.Busy || v.Messages[7].Text != "Hm" || v.Messages[7].Failed != "" {
			t.Errorf("stopped: %+v", v)
		}
		time.Sleep(calm + time.Second)
		synctest.Wait()
		if w.running.Load() != 0 || len(w.kept.Messages) != 8 {
			t.Errorf("%d still run, and %d messages are kept", w.running.Load(), len(w.kept.Messages))
		}
	})
}
