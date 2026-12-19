package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

func issue(project, iid int) string { return fmt.Sprintf("projects/%d/issues/%d", project, iid) }

// IssueThreads are what is said about an issue, the oldest first.
func (c *Client) IssueThreads(ctx context.Context, project, iid int) ([]Discussion, error) {
	return pages[Discussion](ctx, c, issue(project, iid)+"/discussions", nil, 1000)
}

// AddIssueNote comments on an issue, in a thread if it is told which. A lone comment becomes a thread by it. It returns
// no number when all of the body was commands, such as /close, which GitLab runs and doesn't keep.
func (c *Client) AddIssueNote(ctx context.Context, project, iid int, thread, body string) (int, error) {
	to := "v4/" + issue(project, iid)
	if thread != "" {
		to += "/discussions/" + url.PathEscape(thread)
	}
	var n struct {
		ID int `json:"id"`
	}
	_, err := c.call(ctx, http.MethodPost, to+"/notes", nil, map[string]string{"body": body}, &n)
	return n.ID, err
}

// EditIssueNote changes a comment.
func (c *Client) EditIssueNote(ctx context.Context, project, iid, note int, body string) error {
	_, err := c.call(ctx, http.MethodPut, fmt.Sprintf("v4/%s/notes/%d", issue(project, iid), note), nil, map[string]string{"body": body}, nil)
	return err
}

// DeleteIssueNote takes a comment away.
func (c *Client) DeleteIssueNote(ctx context.Context, project, iid, note int) error {
	_, err := c.call(ctx, http.MethodDelete, fmt.Sprintf("v4/%s/notes/%d", issue(project, iid), note), nil, nil, nil)
	return err
}

// said is an issue, or with a note a comment on it.
func said(project, iid, note int) string {
	if note == 0 {
		return issue(project, iid)
	}
	return fmt.Sprintf("%s/notes/%d", issue(project, iid), note)
}

// IssueReactions are those of an issue, or with a note of a comment on it.
func (c *Client) IssueReactions(ctx context.Context, project, iid, note int) ([]Reaction, error) {
	return pages[Reaction](ctx, c, said(project, iid, note)+"/award_emoji", nil, 1000)
}

// ReactIssue gives an issue an emoji, or with a note a comment on it, or takes the user's back.
func (c *Client) ReactIssue(ctx context.Context, project, iid, note int, emoji string, me int, on bool) error {
	at := "v4/" + said(project, iid, note) + "/award_emoji"
	if on {
		_, err := c.call(ctx, http.MethodPost, at, nil, map[string]string{"name": emoji}, nil)
		var e *Error
		if errors.As(err, &e) && strings.Contains(e.Message, "already been taken") {
			return nil
		}
		return err
	}
	all, err := c.IssueReactions(ctx, project, iid, note)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.Name == emoji && r.User.ID == me {
			_, err := c.call(ctx, http.MethodDelete, at+"/"+strconv.Itoa(r.ID), nil, nil, nil)
			return err
		}
	}
	return nil
}

// NoteExtra is what GitLab tells of a comment besides the comment.
type NoteExtra struct {
	Edited    bool
	Reactions []Reaction
}

// NoteExtras are the reactions to an issue's comments, by the comments' numbers, and whether each was edited. REST would
// take a question for each comment. Where GraphQL doesn't answer, as a token may not be let to ask it, that is what is
// done for the latest of notes, and whether they were edited isn't known.
func (c *Client) NoteExtras(ctx context.Context, of string, project, iid int, notes []int) map[int]NoteExtra {
	if out, err := c.noteExtras(ctx, of, iid); err == nil {
		return out
	}
	const latest = 30
	out := map[int]NoteExtra{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, 6)
	for _, id := range notes[max(0, len(notes)-latest):] {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			all, err := c.IssueReactions(ctx, project, iid, id)
			if err == nil && len(all) > 0 {
				mu.Lock()
				defer mu.Unlock()
				out[id] = NoteExtra{Reactions: all}
			}
		})
	}
	wg.Wait()
	return out
}

func (c *Client) noteExtras(ctx context.Context, project string, iid int) (map[int]NoteExtra, error) {
	const query = `query($p: ID!, $i: String!, $after: String) { project(fullPath: $p) { issue(iid: $i) { notes(first: 100, after: $after) {
		pageInfo { hasNextPage endCursor }
		nodes { id lastEditedAt awardEmoji { nodes { name user { username name } } } } } } } }`
	found := map[int]NoteExtra{}
	after := ""
	for range 10 {
		var out struct {
			Data struct {
				Project *struct {
					Issue *struct {
						Notes struct {
							Page struct {
								More bool   `json:"hasNextPage"`
								End  string `json:"endCursor"`
							} `json:"pageInfo"`
							Nodes []struct {
								ID     string     `json:"id"`
								Edited *time.Time `json:"lastEditedAt"`
								Awards struct {
									Nodes []Reaction `json:"nodes"`
								} `json:"awardEmoji"`
							} `json:"nodes"`
						} `json:"notes"`
					} `json:"issue"`
				} `json:"project"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		vars := map[string]any{"p": project, "i": strconv.Itoa(iid)}
		if after != "" {
			vars["after"] = after
		}
		if _, err := c.call(ctx, http.MethodPost, "graphql", nil, map[string]any{"query": query, "variables": vars}, &out); err != nil {
			return nil, err
		}
		if len(out.Errors) > 0 {
			return nil, errors.New(out.Errors[0].Message)
		}
		if out.Data.Project == nil || out.Data.Project.Issue == nil { // no permission says so without an error
			return nil, errors.New("GitLab returned no comments")
		}
		notes := out.Data.Project.Issue.Notes
		for _, n := range notes.Nodes {
			if id, err := strconv.Atoi(path.Base(n.ID)); err == nil && (n.Edited != nil || len(n.Awards.Nodes) > 0) {
				found[id] = NoteExtra{n.Edited != nil, n.Awards.Nodes}
			}
		}
		if after = notes.Page.End; !notes.Page.More || after == "" {
			break
		}
	}
	return found, nil
}
