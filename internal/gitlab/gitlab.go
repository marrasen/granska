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
	"slices"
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
		return nil, fmt.Errorf("%q isn't a valid server address", base)
	}
	c := &Client{base: u, token: token}
	c.http = &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Host != u.Host || r.URL.Scheme != u.Scheme {
			return fmt.Errorf("refused: %s redirects to %s, which must not receive the token", u.Host, r.URL.Host)
		}
		if via[0].Method != http.MethodGet { // it would go on as a question, and the answer look as if it had been done
			return fmt.Errorf("refused: %s redirects a change to another address", u.Host)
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
		return "", "", 0, fmt.Errorf("%q isn't a merge request address", address)
	}
	iid, err = strconv.Atoi(m[2])
	return u.Scheme + "://" + u.Host, m[1], iid, err
}

// ParseServer is the server of an address, which may be only its name, such as gitlab.example.com.
func ParseServer(address string) (string, error) {
	if address = strings.TrimSpace(address); address != "" && !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || !strings.ContainsAny(u.Host, ".:") && u.Host != "localhost" {
		return "", fmt.Errorf("%q isn't a valid server address", address)
	}
	return u.Scheme + "://" + u.Host, nil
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
		return "GitLab rejected the token. It may have expired, or belong to another server"
	case http.StatusForbidden:
		return "The token doesn't have permission for this: " + e.Message
	case http.StatusNotFound:
		return "Not found in GitLab, or the token doesn't have access to it"
	}
	return fmt.Sprintf("GitLab returned %d: %s", e.Status, e.Message)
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
		e := &Error{Status: a.StatusCode, Message: message(b)}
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

// message is what an error answer says, which GitLab writes in several ways.
func message(b []byte) string {
	var m struct {
		Message any    `json:"message"`
		Error   string `json:"error"`
		About   string `json:"error_description"`
	}
	_ = json.Unmarshal(b, &m)
	if m.About != "" {
		return m.About
	}
	if m.Message != nil {
		return fmt.Sprint(m.Message)
	}
	if m.Error != "" {
		return m.Error
	}
	return strings.TrimSpace(string(b[:min(len(b), 300)]))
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
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	Scopes   []string `json:"scopes"`
	Expires  string   `json:"expires_at"`
	Granular []struct {
		Permissions []string `json:"permissions"`
	} `json:"granular_scopes"` // GitLab says since 19.5
}

// Lack is something granska does that a token may not, with what it needs for that, in the words of GitLab's page.
type Lack struct {
	For  string
	Need []string
}

// needs are the fine-grained permissions granska uses, by what for.
var needs = []struct{ For, Name, Words string }{
	{"read", "read_project", "Project: Read"},
	{"read", "read_merge_request", "Merge request: Read"},
	{"read", "read_commit", "Commit: Read"},
	{"read", "read_event", "Event: Read"},
	{"read", "read_user", "User: Read"},
	{"read", "read_work_item", "Work item: Read"},
	{"read", "download_code", "Code: Download"},
	{"mark as reviewed", "create_work_item", "Work item: Create"},
	{"mark as reviewed", "update_work_item", "Work item: Update"},
	{"mark as reviewed", "delete_work_item", "Work item: Delete"},
	{"comment on and create issues", "create_work_item", "Work item: Create"},
	{"comment", "create_merge_request", "Merge request: Create"},
	{"resolve threads", "update_merge_request", "Merge request: Update"},
	{"approve", "approve_merge_request", "Merge request: Approve"},
	{"show issue boards", "read_label", "Label: Read"},
	{"show issue boards", "read_member", "Member: Read"},
	{"move issues on a board", "update_work_item", "Work item: Update"},
}

// Lacks says what the token may not do of what granska does. It says nothing when GitLab doesn't tell.
func (t Token) Lacks() []Lack {
	has := map[string]bool{}
	for _, s := range t.Scopes {
		has[s] = true
	}
	if !has["granular"] && len(t.Granular) == 0 {
		switch {
		case len(t.Scopes) == 0 || has["api"]:
			return nil
		case !has["read_api"] || !has["read_repository"]:
			return []Lack{{"read", []string{"read_api", "read_repository"}}}
		}
		return []Lack{{"mark as reviewed, comment and approve", []string{"api"}}}
	}
	if len(t.Granular) == 0 {
		return nil // a GitLab from before 19.5
	}
	has = map[string]bool{}
	for _, g := range t.Granular {
		for _, p := range g.Permissions {
			has[p] = true
		}
	}
	if has["write_work_item"] { // what came before create, update and delete
		has["create_work_item"], has["update_work_item"], has["delete_work_item"] = true, true, true
	}
	var lacks []Lack
	for _, n := range needs {
		if has[n.Name] {
			continue
		}
		if len(lacks) == 0 || lacks[len(lacks)-1].For != n.For {
			lacks = append(lacks, Lack{For: n.For})
		}
		l := &lacks[len(lacks)-1]
		l.Need = append(l.Need, n.Words)
	}
	return lacks
}

// Project is a project.
type Project struct {
	ID   int    `json:"id"`
	Path string `json:"path_with_namespace"`
	HTTP string `json:"http_url_to_repo"`
}

// MR is a merge request.
type MR struct {
	IID       int        `json:"iid"`
	Title     string     `json:"title"`
	State     string     `json:"state"`
	Author    User       `json:"author"`
	Draft     bool       `json:"draft"`
	Updated   time.Time  `json:"updated_at"`
	About     string     `json:"description"`
	Source    string     `json:"source_branch"`
	Target    string     `json:"target_branch"`
	URL       string     `json:"web_url"`
	MergedAt  *time.Time `json:"merged_at"`
	Created   time.Time  `json:"created_at"`
	SHA       string     `json:"sha"` // the head
	Labels    Labels     `json:"labels"`
	Comments  int        `json:"user_notes_count"`
	Reviewers []User     `json:"reviewers"`
	Conflicts bool       `json:"has_conflicts"`
	Refs      struct {
		Base  string `json:"base_sha"`
		Start string `json:"start_sha"`
		Head  string `json:"head_sha"`
	} `json:"diff_refs"` // only when a single merge request is asked for
}

// Labels are a merge request's. A list of merge requests gives them with their colours, if it is asked to, and else they
// come as names.
type Labels []Label

// UnmarshalJSON implements [json.Unmarshaler].
func (l *Labels) UnmarshalJSON(b []byte) error {
	var names []string
	if json.Unmarshal(b, &names) != nil {
		return json.Unmarshal(b, (*[]Label)(l))
	}
	*l = make(Labels, len(names))
	for i, n := range names {
		(*l)[i].Name = n
	}
	return nil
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

// MRs are a project's merge requests that a query finds, up to most.
func (c *Client) MRs(ctx context.Context, project int, query url.Values, most int) ([]MR, error) {
	return pages[MR](ctx, c, fmt.Sprintf("projects/%d/merge_requests", project), query, most)
}

// pages gets every page of a list, up to most entries.
func pages[T any](ctx context.Context, c *Client, path string, query url.Values, most int) ([]T, error) {
	var all []T
	q := url.Values{"per_page": {"100"}}
	for k, v := range query {
		q[k] = v
	}
	for page := "1"; page != ""; {
		q.Set("page", page)
		var some []T
		h, err := c.call(ctx, http.MethodGet, "v4/"+path, q, nil, &some)
		if err != nil {
			return nil, err
		}
		if all = append(all, some...); len(all) >= most {
			return all[:most], nil
		}
		page = h.Get("X-Next-Page")
	}
	return all, nil
}

// Projects are the projects the user is a member of, the one last active first.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return pages[Project](ctx, c, "projects", url.Values{"membership": {"true"}, "order_by": {"last_activity_at"}, "simple": {"true"}, "archived": {"false"}}, 1000)
}

// Note is a comment.
type Note struct {
	ID         int       `json:"id"`
	Body       string    `json:"body"`
	Author     User      `json:"author"`
	Created    time.Time `json:"created_at"`
	System     bool      `json:"system"`
	Resolvable bool      `json:"resolvable"`
	Resolved   bool      `json:"resolved"`
	Position   *struct {
		Type    string `json:"position_type"`
		Head    string `json:"head_sha"`
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
		OldLine int    `json:"old_line"`
		NewLine int    `json:"new_line"`
	} `json:"position"`
}

// Notes are a merge request's comments, the newest first.
func (c *Client) Notes(ctx context.Context, project, iid int) ([]Note, error) {
	return pages[Note](ctx, c, mr(project, iid)+"/notes", nil, 2000)
}

// Discussion is comments that belong together.
type Discussion struct {
	ID    string `json:"id"`
	Notes []Note `json:"notes"`
}

// Discussions are a merge request's threads, the oldest first.
func (c *Client) Discussions(ctx context.Context, project, iid int) ([]Discussion, error) {
	return pages[Discussion](ctx, c, mr(project, iid)+"/discussions", nil, 1000)
}

// Version is what a merge request was after one push. Two with the same patch change the same lines.
type Version struct {
	Head  string `json:"head_commit_sha"`
	Base  string `json:"base_commit_sha"`
	Start string `json:"start_commit_sha"`
	Patch string `json:"patch_id_sha"`
}

// Versions are a merge request's, the newest first.
func (c *Client) Versions(ctx context.Context, project, iid int) ([]Version, error) {
	return pages[Version](ctx, c, mr(project, iid)+"/versions", nil, 500)
}

// Event is something that happened in a project.
type Event struct {
	ID      int       `json:"id"`
	Project int       `json:"project_id"`
	Action  string    `json:"action_name"`
	At      time.Time `json:"created_at"`
	Author  User      `json:"author"`
	Type    string    `json:"target_type"`
	IID     int       `json:"target_iid"`
	Title   string    `json:"target_title"`
	Push    *struct {
		Ref     string `json:"ref"`
		To      string `json:"commit_to"`
		Commits int    `json:"commit_count"`
		Title   string `json:"commit_title"`
	} `json:"push_data"`
	Note *struct {
		Type string `json:"noteable_type"`
		IID  int    `json:"noteable_iid"`
		Body string `json:"body"`
	} `json:"note"`
}

// ProjectEvents are the newest things that happened in a project.
func (c *Client) ProjectEvents(ctx context.Context, project int) (all []Event, err error) {
	return all, c.get(ctx, fmt.Sprintf("projects/%d/events", project), url.Values{"per_page": {"50"}}, &all)
}

// Happened is what happened in a project from one time to another, the newest first, and at most most of it. With project 0
// it is what the user did in any, though GitLab may leave out what they did to merge requests there.
func (c *Client) Happened(ctx context.Context, project int, from, to time.Time, most int) ([]Event, error) {
	path := "events"
	if project != 0 {
		path = fmt.Sprintf("projects/%d/events", project)
	}
	// GitLab takes whole days, leaves the two named out, and counts them in a time zone of its own.
	q := url.Values{"after": {from.AddDate(0, 0, -2).Format(time.DateOnly)}, "before": {to.AddDate(0, 0, 2).Format(time.DateOnly)}}
	all, err := pages[Event](ctx, c, path, q, most)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(e Event) bool { return e.At.Before(from) || !e.At.Before(to) }), nil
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
		return nil, errors.New("GitLab returned no list. The token may not have access to it")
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

// Position is the lines of a version's diff that a thread is about.
type Position struct {
	Type    string `json:"position_type"` // "text", or "file" for one about no line
	Base    string `json:"base_sha"`
	Start   string `json:"start_sha"`
	Head    string `json:"head_sha"`
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
	OldLine int    `json:"old_line,omitempty"` // only for a line that was there before
	NewLine int    `json:"new_line,omitempty"` // only for one that is there after
	Range   *Range `json:"line_range,omitempty"`
}

// Range is the first and the last of several lines.
type Range struct {
	Start End `json:"start"`
	End   End `json:"end"`
}

// End is an end of a range. Code names its line: the SHA-1 of the path, and both numbers.
type End struct {
	Code    string `json:"line_code"`
	Type    string `json:"type,omitempty"` // "new" for a line that came and "old" for one that went
	OldLine int    `json:"old_line,omitempty"`
	NewLine int    `json:"new_line,omitempty"`
}

// AddDiscussion begins a thread about some lines.
func (c *Client) AddDiscussion(ctx context.Context, project, iid int, body string, at Position) error {
	in := map[string]any{"body": body, "position": at}
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/discussions", nil, in, nil)
	return err
}

func thread(project, iid int, id string) string {
	return "v4/" + mr(project, iid) + "/discussions/" + url.PathEscape(id)
}

// Reply adds a comment to a thread.
func (c *Client) Reply(ctx context.Context, project, iid int, id, body string) error {
	_, err := c.call(ctx, http.MethodPost, thread(project, iid, id)+"/notes", nil, map[string]string{"body": body}, nil)
	return err
}

// Resolve resolves a thread, or opens it again.
func (c *Client) Resolve(ctx context.Context, project, iid int, id string, on bool) error {
	_, err := c.call(ctx, http.MethodPut, thread(project, iid, id), nil, map[string]bool{"resolved": on}, nil)
	return err
}

// Approvals are who approved a merge request, and what the user did and may do.
type Approvals struct {
	By []struct {
		User User `json:"user"`
	} `json:"approved_by"`
	Mine bool `json:"user_has_approved"`
	May  bool `json:"user_can_approve"`
}

// Approvals asks who approved a merge request.
func (c *Client) Approvals(ctx context.Context, project, iid int) (a Approvals, err error) {
	return a, c.get(ctx, mr(project, iid)+"/approvals", nil, &a)
}

// Approve approves a merge request if its head is still the one given.
func (c *Client) Approve(ctx context.Context, project, iid int, head string) error {
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/approve", nil, map[string]string{"sha": head}, nil)
	return err
}

// Unapprove takes the user's approval back.
func (c *Client) Unapprove(ctx context.Context, project, iid int) error {
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/unapprove", nil, nil, nil)
	return err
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

// React adds a reaction to a merge request. It is no error if it is there already.
func (c *Client) React(ctx context.Context, project, iid int, emoji string) (int, error) {
	var a struct {
		ID int `json:"id"`
	}
	_, err := c.call(ctx, http.MethodPost, "v4/"+mr(project, iid)+"/award_emoji", nil, map[string]string{"name": emoji}, &a)
	var e *Error
	if errors.As(err, &e) && strings.Contains(e.Message, "already been taken") {
		return 0, nil
	}
	return a.ID, err
}

// Reaction is an emoji that somebody gave a merge request.
type Reaction struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	User User   `json:"user"`
}

// Reactions are those of a merge request.
func (c *Client) Reactions(ctx context.Context, project, iid int) ([]Reaction, error) {
	return pages[Reaction](ctx, c, mr(project, iid)+"/award_emoji", nil, 1000)
}

// Unreact takes a reaction away.
func (c *Client) Unreact(ctx context.Context, project, iid, reaction int) error {
	_, err := c.call(ctx, http.MethodDelete, fmt.Sprintf("v4/%s/award_emoji/%d", mr(project, iid), reaction), nil, nil, nil)
	return err
}
