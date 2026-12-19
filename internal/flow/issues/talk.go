package issues

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// Server is GitLab, for one issue.
type Server interface {
	// Read is the issue as it is now, and what is said about it, the oldest first, with the description before it.
	Read(ctx context.Context) (model.Issue, []model.Comment, error)
	// Family is the issue's parent and child items.
	Family(ctx context.Context) (model.Family, error)
	// People are those who may be mentioned, and Labels the colours of the project's labels, by their names.
	People(ctx context.Context) ([]model.Person, error)
	Labels(ctx context.Context) (map[string]string, error)
	// Milestones are the active ones.
	Milestones(ctx context.Context) ([]model.Milestone, error)
	// Add comments on the issue, and in a thread if it is told which. It returns 0 if all of the body was commands, such
	// as /close, which GitLab runs and doesn't keep.
	Add(ctx context.Context, thread, body string) (int, error)
	Edit(ctx context.Context, id int, body string) error
	Delete(ctx context.Context, id int) error
	// React gives a comment an emoji, or takes it back. The issue itself has no id.
	React(ctx context.Context, id int, emoji string, on bool) error
}

// Said is a comment as the screen shows it.
type Said struct {
	Key string // the same for as long as it shows, also as it gets to GitLab
	model.Comment
	To      string // the key of the comment it answers, or ""
	Mine    bool
	Sending bool
	Failed  bool
}

// TalkView is what the screen shows of an issue and its comments.
type TalkView struct {
	Issue    model.Issue
	Family   model.Family
	Me       model.Person
	Said     []Said
	People   []model.Person
	Colours  map[string]string // of the labels
	Stones   []model.Milestone
	Replying string // the key of the comment that is being answered, or ""
	Editing  string // the key of the one being changed, or ""
	Draft    string
	Drafts   int  // counts the times the draft was changed for the user, rather than by them
	Read     bool // GitLab has answered
	Failed   string
}

// Talk is the conversation about an issue. Its methods may be called at the same time. Those that change something in
// GitLab show it at once, and return the sending of it, to be done in turn, or nil if there is nothing to send.
type Talk struct {
	from Server
	me   model.Person
	now  func() time.Time

	mu       sync.Mutex
	issue    model.Issue
	family   model.Family
	said     []model.Comment
	people   []model.Person
	colours  map[string]string
	stones   []model.Milestone
	asked    bool // for people, colours and stones
	going    []going
	keys     map[int]string // of the comments that were written here, as they had one before GitLab gave them a number
	made     int            // counts the comments written here
	replying string
	editing  string
	draft    string
	aside    string // the draft there was before a comment began to be changed
	drafts   int
	read     bool
	failed   string
	busy     int // what is being sent
	changes  int // counts what was sent
}

// going is a comment that isn't in GitLab yet, as far as we know.
type going struct {
	key    string
	body   string
	to     string
	thread string
	at     time.Time
	after  int // the last comment there was before it
	failed bool
	asked  bool // GitLab was asked to add it, and may have done so although the answer never came
}

// NewTalk makes the conversation about an issue, of which is is what is known.
func NewTalk(from Server, is model.Issue, now func() time.Time) *Talk {
	return &Talk{from: from, issue: is, now: now, keys: map[int]string{}}
}

// Me says who the user is.
func (t *Talk) Me(p model.Person) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.me = p
}

// InTime puts comments in the order they were written.
func InTime(all []model.Comment) {
	slices.SortStableFunc(all, func(a, b model.Comment) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID))
	})
}

// View is the state now.
func (t *Talk) View() TalkView {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := TalkView{Issue: t.issue, Family: t.family, Me: t.me, People: slices.Clone(t.people), Colours: t.colours, Stones: t.stones, Replying: t.replying, Editing: t.editing, Draft: t.draft, Drafts: t.drafts,
		Read: t.read, Failed: t.failed}
	for _, c := range t.said {
		s := Said{Key: t.key(c.ID), Comment: c, Mine: c.ID != 0 && c.Author.ID == t.me.ID}
		if c.Answers != 0 {
			s.To = t.key(c.Answers)
		}
		v.Said = append(v.Said, s)
	}
	for _, g := range t.going {
		v.Said = append(v.Said, Said{Key: g.key, Comment: model.Comment{Author: t.me, At: g.at, Body: g.body}, To: g.to, Mine: true, Sending: !g.failed, Failed: g.failed})
	}
	for _, c := range t.said { // who wrote here may be mentioned, also when the token may not read the members
		if c.Author.Username != "" && !slices.ContainsFunc(v.People, func(p model.Person) bool { return p.Username == c.Author.Username }) {
			v.People = append(v.People, c.Author)
		}
	}
	return v
}

// Unsent reports whether there are words of the user's that are only here.
func (t *Talk) Unsent() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.busy > 0 || strings.TrimSpace(t.draft) != "" || strings.TrimSpace(t.aside) != "" || len(t.going) > 0
}

func (t *Talk) key(id int) string {
	if k := t.keys[id]; k != "" {
		return k
	}
	return "c" + strconv.Itoa(id)
}

// find is the index of the comment of a key, or -1.
func (t *Talk) find(key string) int {
	return slices.IndexFunc(t.said, func(c model.Comment) bool { return t.key(c.ID) == key })
}

// findGoing is the index of one that isn't in GitLab yet.
func (t *Talk) findGoing(key string) int {
	return slices.IndexFunc(t.going, func(g going) bool { return g.key == key })
}

// Sync asks GitLab for all of it. What it says while something is being sent is left, as it may be from before or
// after: the one sending asks again when it is done.
func (t *Talk) Sync(ctx context.Context) error {
	t.around(ctx)
	for {
		t.mu.Lock()
		n := t.changes
		t.mu.Unlock()
		var fam model.Family
		var unknown error
		var both sync.WaitGroup
		both.Go(func() { fam, unknown = t.from.Family(ctx) })
		is, said, err := t.from.Read(ctx)
		both.Wait()
		t.mu.Lock()
		if again := t.changes != n && err == nil && ctx.Err() == nil; again {
			t.mu.Unlock()
			continue
		}
		if t.failed = ""; err != nil {
			t.failed = err.Error()
		}
		if err == nil && t.busy == 0 {
			t.issue, t.said, t.read = is, said, true
			if unknown == nil {
				t.family = fam
			} else { // what was known still shows
				t.family.Failed = unknown.Error()
			}
			t.going = slices.DeleteFunc(t.going, func(g going) bool { return g.failed && t.lost(g, said) })
		}
		t.mu.Unlock()
		return err
	}
}

// around asks once for what hardly changes. What the token may not read is done without.
func (t *Talk) around(ctx context.Context) {
	t.mu.Lock()
	asked := t.asked
	t.asked = true
	t.mu.Unlock()
	if asked {
		return
	}
	people, _ := t.from.People(ctx)
	colours, _ := t.from.Labels(ctx)
	stones, _ := t.from.Milestones(ctx)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.people, t.colours, t.stones = people, colours, stones
}

// sending wraps what is sent to GitLab, so that what is read meanwhile doesn't undo it on the screen, and asks for all
// of it afterwards.
func (t *Talk) sending(do func(context.Context) error) func(context.Context) error {
	t.busy++
	return func(ctx context.Context) error {
		err := do(ctx)
		t.mu.Lock()
		t.busy--
		t.changes++
		t.mu.Unlock()
		_ = t.Sync(ctx) // its failure shows in the view
		return err
	}
}

// Write keeps what the user has written so far.
func (t *Talk) Write(draft string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.draft = draft
}

// put changes the draft for the user.
func (t *Talk) put(draft string) {
	t.draft = draft
	t.drafts++
}

// Reply has the next comment answer another one.
func (t *Talk) Reply(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancel()
	if i := t.find(key); i >= 0 && t.said[i].Thread != "" {
		t.replying = key
	}
	t.put(t.draft) // so that the keys go there
}

// Change begins to change a comment of the user's. One that didn't get to GitLab is taken back instead, to be sent
// again as a new one.
func (t *Talk) Change(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := t.findGoing(key); i >= 0 && t.going[i].failed {
		t.cancel()
		words := t.going[i].body
		if d := strings.TrimSpace(t.draft); d != "" {
			words = d + "\n\n" + words
		}
		t.replying = t.going[i].to
		t.going = slices.Delete(t.going, i, i+1)
		t.put(words)
		return
	}
	if i := t.find(key); i >= 0 && t.said[i].Author.ID == t.me.ID && key != t.editing {
		t.cancel()
		t.replying, t.editing, t.aside = "", key, t.draft
		t.put(t.said[i].Body)
	}
}

// Cancel ends answering or changing a comment.
func (t *Talk) Cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancel()
}

func (t *Talk) cancel() {
	t.replying = ""
	if t.editing != "" {
		t.editing = ""
		t.put(t.aside)
		t.aside = ""
	}
}

// Send sends what the user wrote: a new comment, an answer, or a change to one.
func (t *Talk) Send(body string) func(context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if body = strings.TrimSpace(body); body == "" {
		return nil
	}
	if t.editing != "" {
		return t.sendChange(body)
	}
	t.made++
	g := going{key: "w" + strconv.Itoa(t.made), body: body, to: t.replying, at: t.now(), after: t.last()}
	if i := t.find(t.replying); i >= 0 {
		g.thread = t.said[i].Thread
	}
	t.going = append(t.going, g)
	t.replying = ""
	t.put("")
	return t.adding(g.key)
}

// adding is the sending of a comment. It has gone well also if the answer got lost and the comment turned up after all.
func (t *Talk) adding(key string) func(context.Context) error {
	do := t.sending(func(ctx context.Context) error { return t.add(ctx, key) })
	return func(ctx context.Context) error {
		err := do(ctx)
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.findGoing(key) < 0 {
			return nil
		}
		return err
	}
}

// lost looks in what GitLab has for a comment it was asked to add without answering, and gives it its key.
func (t *Talk) lost(g going, said []model.Comment) bool {
	for _, c := range said {
		if g.asked && c.ID > g.after && c.Author.ID == t.me.ID && strings.TrimSpace(c.Body) == g.body && t.keys[c.ID] == "" {
			t.keys[c.ID] = g.key
			return true
		}
	}
	return false
}

// last is the number of the newest comment.
func (t *Talk) last() (id int) {
	for _, c := range t.said {
		id = max(id, c.ID)
	}
	return id
}

// Again sends a comment that failed once more.
func (t *Talk) Again(key string) func(context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	i := t.findGoing(key)
	if i < 0 || !t.going[i].failed {
		return nil
	}
	t.going[i].failed = false
	return t.adding(key)
}

// add sends a comment. One that GitLab was asked to add before is looked for first, so that it isn't there twice.
func (t *Talk) add(ctx context.Context, key string) error {
	t.mu.Lock()
	i := t.findGoing(key)
	if i < 0 {
		t.mu.Unlock()
		return nil
	}
	g := t.going[i]
	t.going[i].asked = true
	t.mu.Unlock()

	id, err := 0, error(nil)
	if g.asked {
		var said []model.Comment
		if _, said, err = t.from.Read(ctx); err == nil {
			t.mu.Lock()
			there := t.lost(g, said)
			if there {
				t.said = said
				t.going = slices.DeleteFunc(t.going, func(o going) bool { return o.key == key })
			}
			t.mu.Unlock()
			if there {
				return nil
			}
		}
	}
	if err == nil {
		id, err = t.from.Add(ctx, g.thread, g.body)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if i = t.findGoing(key); i < 0 {
		return err
	}
	if err != nil {
		t.going[i].failed = true
		return fmt.Errorf("sending the comment: %w", err)
	}
	t.going = slices.Delete(t.going, i, i+1)
	if id != 0 {
		t.keys[id] = key
		c := model.Comment{ID: id, Thread: g.thread, Author: t.me, At: g.at, Body: g.body}
		if i := t.find(g.to); i >= 0 {
			c.Answers = t.said[i].ID
		}
		t.said = append(t.said, c)
	}
	return nil
}

// sendChange sends a changed comment. If GitLab says no, the words go back to the user.
func (t *Talk) sendChange(body string) func(context.Context) error {
	key := t.editing
	t.cancel()
	i := t.find(key)
	if i < 0 || t.said[i].Body == body {
		return nil
	}
	id, was := t.said[i].ID, t.said[i].Body
	t.said[i].Body = body
	return t.sending(func(ctx context.Context) error {
		err := t.from.Edit(ctx, id, body)
		if err == nil {
			return nil
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		if i := t.find(key); i >= 0 {
			t.said[i].Body = was
		}
		if t.editing == "" {
			t.replying, t.editing, t.aside = "", key, t.draft
			t.put(body)
		}
		return fmt.Errorf("editing the comment: %w", err)
	})
}

// Drop deletes a comment of the user's.
func (t *Talk) Drop(key string) func(context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := t.findGoing(key); i >= 0 {
		if t.going[i].failed {
			t.going = slices.Delete(t.going, i, i+1)
		}
		return nil
	}
	i := t.find(key)
	if i < 0 || t.said[i].ID == 0 || t.said[i].Author.ID != t.me.ID {
		return nil
	}
	if t.editing == key || t.replying == key {
		t.cancel()
	}
	id := t.said[i].ID
	t.said = slices.Delete(slices.Clone(t.said), i, i+1)
	return t.sending(func(ctx context.Context) error {
		if err := t.from.Delete(ctx, id); err != nil {
			return fmt.Errorf("deleting the comment: %w", err)
		}
		return nil
	})
}

// React gives a comment an emoji, by GitLab's name, or takes it back.
func (t *Talk) React(key, emoji string) func(context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	i := t.find(key)
	if i < 0 {
		return nil
	}
	c := &t.said[i]
	all := slices.Clone(c.Reactions) // the view has the old ones
	j := slices.IndexFunc(all, func(r model.Reaction) bool { return r.Name == emoji })
	if j < 0 {
		j = len(all)
		all = append(all, model.Reaction{Name: emoji})
	}
	who := slices.DeleteFunc(slices.Clone(all[j].Who), func(p model.Person) bool { return p.Username == t.me.Username })
	on := len(who) == len(all[j].Who)
	if on {
		who = append(who, t.me)
	}
	if all[j].Who = who; len(who) == 0 {
		all = slices.Delete(all, j, j+1)
	}
	c.Reactions = all
	id := c.ID
	return t.sending(func(ctx context.Context) error {
		if err := t.from.React(ctx, id, emoji, on); err != nil {
			return fmt.Errorf("reacting: %w", err)
		}
		return nil
	})
}
