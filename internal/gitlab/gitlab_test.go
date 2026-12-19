package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type answers func(*http.Request) (int, string, http.Header)

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body, h := a(r)
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestTokenStaysOnTheServer(t *testing.T) {
	c, err := New("https://gitlab.example.com", "secret", answers(func(r *http.Request) (int, string, http.Header) {
		if r.URL.Host != "gitlab.example.com" {
			t.Errorf("asked %s, with token %q", r.URL, r.Header.Get("PRIVATE-TOKEN"))
		}
		return http.StatusFound, "", http.Header{"Location": {"https://evil.example/api"}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Me(context.Background()); err == nil {
		t.Error("followed a redirect to another server")
	}
	// Go would follow a redirected change with a plain question, whose answer looks as if the change was made.
	c, _ = New("https://gitlab.example.com", "secret", answers(func(r *http.Request) (int, string, http.Header) {
		if r.Method == http.MethodGet {
			return 200, "{}", nil
		}
		return http.StatusFound, "", http.Header{"Location": {"/elsewhere"}}
	}))
	if err := c.Reorder(context.Background(), 1, 2, 3, 4); err == nil {
		t.Error("a redirected change looks as if it was made")
	}
}

// GitLab answers null, with no error, when the token may not read a list. That must not look like nothing left to review.
func TestUnreadableListIsAnError(t *testing.T) {
	for body, want := range map[string]int{
		`{"data":{"project":null}}`:                                      -1,
		`{"data":{"project":{"mergeRequests":null}}}`:                    -1,
		`{"errors":[{"message":"no"}]}`:                                  -1,
		`{"data":{"project":{"mergeRequests":{"nodes":[]}}}}`:            0,
		`{"data":{"project":{"mergeRequests":{"nodes":[{"iid":"7"}]}}}}`: 1,
	} {
		c, _ := New("https://gitlab.example.com", "", answers(func(*http.Request) (int, string, http.Header) { return 200, body, nil }))
		got, err := c.Unmarked(context.Background(), "a/b", "microscope", time.Now())
		if (err != nil) != (want < 0) || err == nil && len(got) != want {
			t.Errorf("%s: got %v, %v", body, got, err)
		}
	}
}

func TestParseMR(t *testing.T) {
	base, project, iid, err := ParseMR("https://gitlab.example.com/group/sub/app/-/merge_requests/412/diffs?tab=x#note_1")
	if base != "https://gitlab.example.com" || project != "group/sub/app" || iid != 412 || err != nil {
		t.Error(base, project, iid, err)
	}
	if _, _, _, err := ParseMR("https://gitlab.example.com/group/app/-/issues/4"); err == nil {
		t.Error("took an issue for a merge request")
	}
}

// What GitLab says about a token decides what granska tells the user to tick.
func TestLacks(t *testing.T) {
	for body, want := range map[string]string{
		`{"scopes":["api"]}`:                        "",
		`{"scopes":["read_api","read_repository"]}`: "mark as reviewed, comment and approve",
		`{"scopes":["read_api"]}`:                   "read",
		`{"scopes":["granular"]}`:                   "", // a GitLab from before 19.5 doesn't say
		`{"scopes":["granular"],"granular_scopes":[{"access":"user","permissions":["read_user","read_event"]},
			{"access":"all_memberships","permissions":["read_project","read_merge_request","read_commit","read_event","read_work_item",
			"download_code","write_work_item","approve_merge_request"]}]}`: "comment|resolve threads|show issue boards",
	} {
		var tok Token
		if err := json.Unmarshal([]byte(body), &tok); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range tok.Lacks() {
			got = append(got, l.For)
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%s: lacks %q, want %q", body, got, want)
		}
	}
}

// A move on a board changes the issue for everybody: the fields, and which issue it goes above, must be GitLab's.
func TestMoveIssue(t *testing.T) {
	var sent []string
	c, _ := New("https://gitlab.example.com", "", answers(func(r *http.Request) (int, string, http.Header) {
		b, _ := io.ReadAll(r.Body)
		sent = append(sent, r.Method+" "+r.URL.Path+" "+string(b))
		return 200, "{}", nil
	}))
	none := 0
	ctx := context.Background()
	_, err := c.EditIssue(ctx, 3, 7, IssueChange{AddLabels: []string{"a b"}, RemoveLabels: []string{"c", "d"}, Assignees: []int{}, Milestone: &none, Event: "close"})
	err = errors.Join(err, c.Reorder(ctx, 3, 7, 101, 102))
	want := []string{
		`PUT /api/v4/projects/3/issues/7 {"add_labels":"a b","assignee_ids":[0],"milestone_id":0,"remove_labels":"c,d","state_event":"close"}`,
		`PUT /api/v4/projects/3/issues/7/reorder {"move_after_id":102,"move_before_id":101}`, // 101 is above it, 102 below
	}
	if err != nil || strings.Join(sent, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent\n%s\n%v", strings.Join(sent, "\n"), err)
	}
}

// The hierarchy comes in pages, and has null for what the user may not see.
func TestFamily(t *testing.T) {
	page := func(more, kids string) string {
		return `{"data":{"project":{"workItems":{"nodes":[{"widgets":[{"parent":{"iid":"9","title":"All","state":"OPEN","reference":"g/other#9","webUrl":"u"},` +
			`"children":{"pageInfo":{"hasNextPage":` + more + `,"endCursor":"c"},"nodes":[` + kids + `]}}]}]}}}}`
	}
	c, _ := New("https://gitlab.example.com", "", answers(func(r *http.Request) (int, string, http.Header) {
		if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), `"after":"c"`) {
			return 200, page("false", `{"iid":"3","state":"CLOSED"}`), nil
		}
		return 200, page("true", `{"iid":"2","state":"OPEN"},null`), nil
	}))
	parent, kids, err := c.Family(t.Context(), "g/p", 1)
	if err != nil || parent == nil || parent.Reference != "g/other#9" || len(kids) != 2 || kids[0].IID != "2" || kids[1].State != "CLOSED" {
		t.Errorf("%+v, %+v, %v", parent, kids, err)
	}
	c, _ = New("https://gitlab.example.com", "", answers(func(*http.Request) (int, string, http.Header) { return 200, `{"data":{"project":null}}`, nil }))
	if _, _, err := c.Family(t.Context(), "g/p", 1); err == nil {
		t.Error("no permission looks like no child items")
	}
}
