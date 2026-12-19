package issues

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/marrasen/granska/internal/model"
)

// server has one issue. It keeps a comment and loses the answer while lose is set, and fails while down is.
type server struct {
	said       []model.Comment
	lose, down bool
	posts      int
}

var me = model.Person{ID: 7, Username: "maja"}

func (s *server) Read(context.Context) (model.Issue, []model.Comment, error) {
	if s.down {
		return model.Issue{}, nil, errors.New("down")
	}
	return model.Issue{}, append([]model.Comment(nil), s.said...), nil
}

func (s *server) Add(_ context.Context, _, body string) (int, error) {
	s.posts++
	id := len(s.said) + 1
	s.said = append(s.said, model.Comment{ID: id, Author: me, Body: body})
	if s.lose {
		s.down = true
		return 0, errors.New("bad gateway")
	}
	return id, nil
}

func (*server) Family(context.Context) (model.Family, error)      { return model.Family{}, nil }
func (*server) People(context.Context) ([]model.Person, error)    { return nil, nil }
func (*server) Labels(context.Context) (map[string]string, error) { return nil, nil }
func (*server) Milestones(context.Context) ([]model.Milestone, error) {
	return nil, nil
}
func (*server) Edit(context.Context, int, string) error        { return errors.New("no") }
func (*server) Delete(context.Context, int) error              { return nil }
func (*server) React(context.Context, int, string, bool) error { return nil }

func talk(s *server) *Talk {
	t := NewTalk(s, model.Issue{IID: 1}, func() time.Time { return time.Time{} })
	t.Me(me)
	_ = t.Sync(context.Background())
	return t
}

// A comment whose answer got lost may be in GitLab already, and must be neither posted nor shown twice.
func TestALostCommentIsntPostedTwice(t *testing.T) {
	s := &server{lose: true}
	k := talk(s)
	if err := k.Send("hello")(t.Context()); err == nil {
		t.Fatal("no error, though nobody knows whether it got there")
	}
	if v := k.View(); len(v.Said) != 1 || !v.Said[0].Failed || !k.Unsent() {
		t.Fatalf("after the failure: %+v", v.Said)
	}
	s.down, s.lose = false, false
	again := k.Again("w1")
	if err := again(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v := k.View(); s.posts != 1 || len(v.Said) != 1 || v.Said[0].Key != "w1" || v.Said[0].Failed {
		t.Fatalf("%d posts, showing %+v", s.posts, v.Said)
	}
}

// What the user wrote survives that another comment is changed, and so does a change that GitLab refuses.
func TestWordsAreKeptWhileChangingAComment(t *testing.T) {
	k := talk(&server{said: []model.Comment{{ID: 1, Author: me, Body: "old"}}})
	k.Write("half a thought")
	k.Change("c1")
	if v := k.View(); v.Draft != "old" || v.Editing != "c1" {
		t.Fatalf("changing: %+v", v)
	}
	if err := k.Send("new")(t.Context()); err == nil {
		t.Fatal("the refusal wasn't told")
	}
	if v := k.View(); v.Draft != "new" || v.Editing != "c1" || v.Said[0].Body != "old" {
		t.Fatalf("refused: %+v", v)
	}
	k.Cancel()
	if v := k.View(); v.Draft != "half a thought" {
		t.Fatalf("the draft is %q", v.Draft)
	}
}
