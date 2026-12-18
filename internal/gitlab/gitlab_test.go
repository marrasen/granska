package gitlab

import (
	"context"
	"encoding/json"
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
			"download_code","write_work_item","approve_merge_request"]}]}`: "comment|resolve threads",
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
