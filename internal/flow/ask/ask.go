// Package ask keeps a conversation with an assistant about one change. The assistant reads the change's files, and can do
// nothing else.
package ask

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/model"
)

// Talker is an assistant that runs.
type Talker interface {
	Ask(question string) error
	// Interrupt ends the answer.
	Interrupt() error
	Replies() <-chan model.Reply
	Stop()
}

// World starts assistants.
type World interface {
	// Start starts one in a folder that has the change. With resume it goes on with a conversation from before. say is told
	// what is being done meanwhile. The end of ctx stops that, and not an assistant that runs.
	Start(ctx context.Context, mind Mind, session string, resume bool, say func(string)) (Talker, error)
	// Session is a new conversation's name.
	Session() string
}

// Keeper keeps conversations.
type Keeper interface {
	Chat(mr model.MR, v any) error
	SetChat(mr model.MR, v any) error
}

// Message is a question or an answer.
type Message struct {
	Mine   bool         `json:"mine,omitempty"`
	Text   string       `json:"text"`
	About  *model.Quote `json:"about,omitempty"`
	Looked []string     `json:"looked,omitempty"` // what was read for the answer
	Failed string       `json:"failed,omitempty"`
}

type kept struct {
	Session  string    `json:"session"`
	Told     string    `json:"told"` // the version that the assistant was last told of
	Messages []Message `json:"messages"`
}

// View is what the screen shows. It isn't changed once made.
type View struct {
	Messages []Message
	Busy     bool   // an answer is on its way, and it is the last message
	Doing    string // what is being done for it now
}

// Flow is the conversation about one change.
type Flow struct {
	mr      model.MR
	files   []diff.File
	since   bool
	world   World
	keep    Keeper
	changed func(View)

	mu     sync.Mutex
	kept   kept
	busy   bool
	doing  string
	talker Talker
	mind   Mind // the talker's
	idle   *time.Timer
	flush  *time.Timer
	end    context.CancelFunc // ends the question at hand
	work   sync.WaitGroup     // for it
	loaded bool
	closed bool
}

const (
	// calm is how long an assistant that isn't asked anything keeps running.
	calm = 2 * time.Minute
	// beat is how often an answer is shown as it grows.
	beat = 66 * time.Millisecond
)

// New makes the flow for a change, which is to [Flow.Load] what was kept. since says that the change is only what came after
// a review. changed hears of each change of the view, from any goroutine.
func New(mr model.MR, files []diff.File, since bool, world World, keep Keeper, changed func(View)) *Flow {
	return &Flow{mr: mr, files: files, since: since, world: world, keep: keep, changed: changed, end: func() {}}
}

// Load goes on with the conversation kept about the change, if there is one. A flow about the same merge request from before
// must be closed first, as it keeps its last words then.
func (f *Flow) Load() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loaded && !f.closed {
		_ = f.keep.Chat(f.mr, &f.kept) // one that can't be read is begun anew
		f.loaded = true
		f.show()
	}
}

// View is the state now.
func (f *Flow) View() View {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view()
}

func (f *Flow) view() View {
	v := View{Messages: slices.Clone(f.kept.Messages), Busy: f.busy, Doing: f.doing}
	for i := range v.Messages {
		v.Messages[i].Looked = slices.Clone(v.Messages[i].Looked)
	}
	return v
}

// show tells the screen, soon: an answer comes in small bits.
func (f *Flow) show() {
	if f.flush != nil {
		return
	}
	f.flush = time.AfterFunc(beat, func() {
		f.mu.Lock()
		f.flush = nil
		v, closed := f.view(), f.closed
		f.mu.Unlock()
		if !closed { // the screen shows another change by now
			f.changed(v)
		}
	})
}

// ErrBusy is the answer to a question before the last is answered.
var ErrBusy = errors.New("the previous question hasn't been answered yet")

var errEarly = errors.New("the previous conversation is still loading. Try again in a moment")

// Ask asks a question, perhaps about some lines. The answer comes through the view.
func (f *Flow) Ask(ctx context.Context, question string, about *model.Quote, description string, mind Mind) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy || f.closed {
		return ErrBusy
	}
	if !f.loaded {
		return errEarly
	}
	f.busy, f.doing = true, "Starting"
	f.kept.Messages = append(f.kept.Messages, Message{Mine: true, Text: question, About: about}, Message{})
	ctx, f.end = context.WithCancel(ctx)
	if f.idle != nil {
		f.idle.Stop()
	}
	f.show()
	f.work.Go(func() {
		err := f.answer(ctx, question, about, description, mind)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.busy, f.doing = false, ""
		last := &f.kept.Messages[len(f.kept.Messages)-1]
		if err != nil && ctx.Err() == nil {
			last.Failed = err.Error()
		}
		if last.Text == "" && last.Failed == "" {
			last.Failed = "Stopped"
		}
		if err := f.keep.SetChat(f.mr, f.kept); err != nil && last.Failed == "" {
			last.Failed = "Couldn't save the conversation: " + err.Error()
		}
		f.show()
		f.idle = time.AfterFunc(calm, f.rest)
	})
	return nil
}

// rest lets an assistant that nobody asks anything go.
func (f *Flow) rest() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.busy {
		f.drop()
	}
}

func (f *Flow) drop() {
	if f.talker != nil {
		go f.talker.Stop()
		f.talker = nil
	}
}

func (f *Flow) say(doing string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.doing = doing
	f.show()
}

func (f *Flow) answer(ctx context.Context, question string, about *model.Quote, description string, mind Mind) error {
	for range 2 {
		f.mu.Lock()
		if f.talker != nil && f.mind != mind {
			f.drop()
		}
		t, resume := f.talker, f.kept.Session != ""
		if !resume {
			f.kept.Session, f.kept.Told = f.world.Session(), ""
		}
		session, told := f.kept.Session, f.kept.Told
		f.mu.Unlock()
		if t == nil {
			var err error
			if t, err = f.world.Start(ctx, mind, session, resume, f.say); err != nil {
				if !resume {
					f.forget()
				}
				return err
			}
			f.mu.Lock()
			f.talker, f.mind = t, mind
			if f.closed {
				f.drop()
			}
			f.mu.Unlock()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		version := f.mr.Base + " " + f.mr.Head
		text := question
		if about != nil {
			text = f.quoted(about) + "\n" + question
		}
		if told != version {
			text = f.introduce(description, told != "") + "\n" + text
		}
		f.say("Thinking")
		if err := t.Ask(text); err != nil {
			f.gone(t)
			return err
		}
		lost, err := f.listen(ctx, t)
		if lost && resume {
			f.gone(t)
			f.forget() // and once more, in a new conversation
			continue
		}
		if err == nil {
			f.mu.Lock()
			f.kept.Told = version
			f.mu.Unlock()
		}
		return err
	}
	return errors.New("couldn't continue the conversation")
}

func (f *Flow) forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept.Session, f.kept.Told = "", ""
}

// gone lets go of an assistant that has ended.
func (f *Flow) gone(t Talker) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.talker == t {
		f.drop()
	}
}

// listen takes an answer in, to its end.
func (f *Flow) listen(ctx context.Context, t Talker) (lost bool, err error) {
	stop := context.AfterFunc(ctx, func() { _ = t.Interrupt() })
	defer stop()
	for r := range t.Replies() {
		f.mu.Lock()
		last := &f.kept.Messages[len(f.kept.Messages)-1]
		last.Text += r.Text
		if r.Text != "" {
			f.doing = ""
		}
		if r.Looks != "" {
			last.Looked, f.doing = append(last.Looked, r.Looks), r.Looks
		}
		f.show()
		f.mu.Unlock()
		if r.End {
			if r.Err != nil {
				f.gone(t) // start afresh the next time
			}
			return r.Lost, r.Err
		}
	}
	f.gone(t)
	return false, errors.New("the assistant has stopped")
}

// Stop ends the answer at hand.
func (f *Flow) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.end()
}

// Clear begins a new conversation.
func (f *Flow) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return ErrBusy
	}
	if !f.loaded {
		return errEarly
	}
	f.drop()
	f.kept = kept{}
	f.show()
	return f.keep.SetChat(f.mr, f.kept)
}

// Close ends everything that runs, and waits for it. The conversation is kept.
func (f *Flow) Close() {
	f.mu.Lock()
	f.closed = true
	f.end()
	if f.talker != nil {
		f.talker.Stop()
		f.talker = nil
	}
	f.mu.Unlock()
	f.work.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.idle != nil {
		f.idle.Stop()
	}
}
