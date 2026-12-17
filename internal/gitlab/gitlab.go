// Package gitlab is the part of GitLab's API that granska uses.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client talks to one GitLab server. It sends its token to no other.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// New makes a client for the server at base, such as https://gitlab.example.com.
func New(base, token string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("%q is not a server's address", base)
	}
	c := &Client{base: u, token: token}
	c.http = &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Host != u.Host || r.URL.Scheme != u.Scheme {
			return fmt.Errorf("refused: %s sends us on to %s, which must not get the token", u.Host, r.URL.Host)
		}
		if len(via) > 5 {
			return errors.New("too many redirects")
		}
		return nil
	}}
	return c, nil
}

var mrPath = regexp.MustCompile(`^/(.+)/-/merge_requests/(\d+)(?:/|$)`)

// ParseMR takes a merge request's web address apart: the server, the project's path and the number.
func ParseMR(address string) (base, project string, iid int, err error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "", "", 0, err
	}
	m := mrPath.FindStringSubmatch(u.Path)
	if m == nil || u.Host == "" {
		return "", "", 0, fmt.Errorf("%q is not a merge request's address", address)
	}
	iid, err = strconv.Atoi(m[2])
	return u.Scheme + "://" + u.Host, m[1], iid, err
}

// Error is an answer other than success.
type Error struct {
	Status  int
	Message string
	Wait    time.Duration // how long the server asks us to wait, when it is too busy for us
}

func (e *Error) Error() string {
	switch e.Status {
	case http.StatusUnauthorized:
		return "GitLab doesn't accept this token. It may have expired, or be for another server"
	case http.StatusForbidden:
		return "GitLab says this token may not do that: " + e.Message
	case http.StatusNotFound:
		return "GitLab finds nothing at that address, or the token may not see it"
	}
	return fmt.Sprintf("GitLab answered %d: %s", e.Status, e.Message)
}

// Token tells whether another token might get another answer.
func (e *Error) Token() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// call sends one request to a path below /api and reads its JSON answer into out. It returns the answer's headers.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, in, out any) (http.Header, error) {
	address := c.base.String() + "/api/" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		r.Header.Set("PRIVATE-TOKEN", c.token)
	}
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	a, err := c.http.Do(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = a.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(a.Body, 64<<20))
	if err != nil {
		return a.Header, err
	}
	if a.StatusCode >= 300 {
		e := &Error{Status: a.StatusCode, Message: strings.TrimSpace(string(b[:min(len(b), 300)]))}
		if s, err := strconv.Atoi(a.Header.Get("Retry-After")); err == nil {
			e.Wait = time.Duration(s) * time.Second
		}
		return a.Header, e
	}
	if out == nil || len(b) == 0 {
		return a.Header, nil
	}
	return a.Header, json.Unmarshal(b, out)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	_, err := c.call(ctx, http.MethodGet, "v4/"+path, query, nil, out)
	return err
}

// User is somebody on the server.
type User struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

// Token is what the server says about our token.
type Token struct {
	Name    string   `json:"name"`
	Scopes  []string `json:"scopes"`
	Expires string   `json:"expires_at"`
}

// Project is a project.
type Project struct {
	ID   int    `json:"id"`
	Path string `json:"path_with_namespace"`
	HTTP string `json:"http_url_to_repo"`
}

// MR is a merge request.
type MR struct {
	IID      int        `json:"iid"`
	Title    string     `json:"title"`
	State    string     `json:"state"`
	Author   User       `json:"author"`
	Source   string     `json:"source_branch"`
	Target   string     `json:"target_branch"`
	URL      string     `json:"web_url"`
	MergedAt *time.Time `json:"merged_at"`
	SHA      string     `json:"sha"` // the head
	Refs     struct {
		Base  string `json:"base_sha"`
		Start string `json:"start_sha"`
		Head  string `json:"head_sha"`
	} `json:"diff_refs"` // only when a single merge request is asked for
}

// Version is the server's version.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	return v.Version, c.get(ctx, "version", nil, &v)
}

// Me is the user the token belongs to.
func (c *Client) Me(ctx context.Context) (u User, err error) { return u, c.get(ctx, "user", nil, &u) }

// Self describes the token.
func (c *Client) Self(ctx context.Context) (t Token, err error) {
	return t, c.get(ctx, "personal_access_tokens/self", nil, &t)
}

// Project finds a project by its path.
func (c *Client) Project(ctx context.Context, path string) (p Project, err error) {
	return p, c.get(ctx, "projects/"+url.PathEscape(path), nil, &p)
}

func mr(project, iid int) string { return fmt.Sprintf("projects/%d/merge_requests/%d", project, iid) }

// MR is one merge request, with its commits' names.
func (c *Client) MR(ctx context.Context, project, iid int) (m MR, err error) {
	return m, c.get(ctx, mr(project, iid), nil, &m)
}

// MRs is one page of a project's merge requests.
func (c *Client) MRs(ctx context.Context, project int, query url.Values) (ms []MR, err error) {
	return ms, c.get(ctx, fmt.Sprintf("projects/%d/merge_requests", project), query, &ms)
}

// Check asks for one page of something below a merge request, such as versions, notes or discussions, and tells how
// many came. It is for finding out what the token may read.
func (c *Client) Check(ctx context.Context, project, iid int, what string) (int, error) {
	var all []json.RawMessage
	err := c.get(ctx, mr(project, iid)+"/"+what, url.Values{"per_page": {"100"}}, &all)
	return len(all), err
}

// Events counts the user's own events on one page.
func (c *Client) Events(ctx context.Context) (int, error) {
	var all []json.RawMessage
	err := c.get(ctx, "events", url.Values{"per_page": {"100"}}, &all)
	return len(all), err
}

// Unmarked lists merged merge requests without a reaction from the user, through GraphQL as the list will use it.
func (c *Client) Unmarked(ctx context.Context, project, emoji string, since time.Time) ([]string, error) {
	const query = `query($p: ID!, $e: String!, $t: Time!) { project(fullPath: $p) {
		mergeRequests(state: merged, mergedAfter: $t, not: {myReactionEmoji: $e}, first: 100) { nodes { iid } } } }`
	var out struct {
		Data struct {
			Project *struct {
				MergeRequests *struct {
					Nodes []struct {
						IID string `json:"iid"`
					} `json:"nodes"`
				} `json:"mergeRequests"`
			} `json:"project"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	in := map[string]any{"query": query, "variables": map[string]any{"p": project, "e": emoji, "t": since.Format(time.RFC3339)}}
	if _, err := c.call(ctx, http.MethodPost, "graphql", nil, in, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 {
		return nil, errors.New(out.Errors[0].Message)
	}
	// A token without the permission gets null here, and no error. It must not look like an empty list.
	if out.Data.Project == nil || out.Data.Project.MergeRequests == nil {
		return nil, errors.New("GitLab gave no list: the token may not be allowed to read it")
	}
	var iids []string
	for _, n := range out.Data.Project.MergeRequests.Nodes {
		iids = append(iids, n.IID)
	}
	return iids, nil
}

// AddNote comments on a merge request. GitLab runs a line of body that starts with a slash as a command.
func (c *Client) AddNote(ctx context.Context, project, iid int, body string) (int, error) {
	var n struct {
		ID int `json:"id"`
	}
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/notes", nil, map[string]string{"body": body}, &n)
	return n.ID, err
}

// EditNote changes a comment.
func (c *Client) EditNote(ctx context.Context, project, iid, note int, body string) error {
	_, err := c.call(ctx, http.MethodPut, fmt.Sprintf("v4/%s/notes/%d", mr(project, iid), note), nil, map[string]string{"body": body}, nil)
	return err
}

// DeleteNote takes a comment away.
func (c *Client) DeleteNote(ctx context.Context, project, iid, note int) error {
	_, err := c.call(ctx, http.MethodDelete, fmt.Sprintf("v4/%s/notes/%d", mr(project, iid), note), nil, nil, nil)
	return err
}

// React adds a reaction to a merge request.
func (c *Client) React(ctx context.Context, project, iid int, emoji string) (int, error) {
	var a struct {
		ID int `json:"id"`
	}
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/award_emoji", nil, map[string]string{"name": emoji}, &a)
	return a.ID, err
}

// Unreact takes a reaction away.
func (c *Client) Unreact(ctx context.Context, project, iid, reaction int) error {
	_, err := c.call(ctx, http.MethodDelete, fmt.Sprintf("v4/%s/award_emoji/%d", mr(project, iid), reaction), nil, nil, nil)
	return err
}
