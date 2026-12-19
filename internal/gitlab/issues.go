package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Issue is an issue.
type Issue struct {
	ID          int        `json:"id"`
	IID         int        `json:"iid"`
	Title       string     `json:"title"`
	State       string     `json:"state"`
	Labels      []string   `json:"labels"`
	Assignees   []User     `json:"assignees"`
	Milestone   *Milestone `json:"milestone"`
	Author      User       `json:"author"`
	URL         string     `json:"web_url"`
	Description string     `json:"description"`
	Created     time.Time  `json:"created_at"`
	Updated     time.Time  `json:"updated_at"`
	ClosedAt    *time.Time `json:"closed_at"`
}

// Milestone is a milestone.
type Milestone struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Due   string `json:"due_date"`
}

// Label is a label.
type Label struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Board is an issue board with its lists. Which of Label, Assignee and Milestone a list has says what it is.
type Board struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Lists []List `json:"lists"`
}

// List is a list of a board.
type List struct {
	ID        int        `json:"id"`
	Label     *Label     `json:"label"`
	Assignee  *User      `json:"assignee"`
	Milestone *Milestone `json:"milestone"`
	Position  int        `json:"position"`
}

// Issues are a project's issues that a query finds, up to most. With order_by relative_position and sort asc they come
// in the boards' order.
func (c *Client) Issues(ctx context.Context, project int, query url.Values, most int) ([]Issue, error) {
	return pages[Issue](ctx, c, fmt.Sprintf("projects/%d/issues", project), query, most)
}

// OneIssue is an issue, by its number in the project.
func (c *Client) OneIssue(ctx context.Context, project, iid int) (Issue, error) {
	var is Issue
	return is, c.get(ctx, fmt.Sprintf("projects/%d/issues/%d", project, iid), nil, &is)
}

// Boards are a project's issue boards.
func (c *Client) Boards(ctx context.Context, project int) ([]Board, error) {
	return pages[Board](ctx, c, fmt.Sprintf("projects/%d/boards", project), nil, 100)
}

// Labels are those a project's issues may carry, its group's included.
func (c *Client) Labels(ctx context.Context, project int) ([]Label, error) {
	return pages[Label](ctx, c, fmt.Sprintf("projects/%d/labels", project), url.Values{"include_ancestor_groups": {"true"}}, 1000)
}

// Milestones are a project's active milestones.
func (c *Client) Milestones(ctx context.Context, project int) ([]Milestone, error) {
	return pages[Milestone](ctx, c, fmt.Sprintf("projects/%d/milestones", project), url.Values{"state": {"active"}, "include_ancestors": {"true"}}, 500)
}

// Members are those who may work in a project, through its groups too.
func (c *Client) Members(ctx context.Context, project int) ([]User, error) {
	return pages[User](ctx, c, fmt.Sprintf("projects/%d/members/all", project), url.Values{"state": {"active"}}, 1000)
}

// IssueChange is a change to an issue. Unset fields leave what they are about.
type IssueChange struct {
	Title        *string
	Description  *string
	AddLabels    []string
	RemoveLabels []string
	Assignees    []int // all of them, or nil to leave them
	Milestone    *int  // 0 for none
	Event        string
}

// EditIssue changes an issue, and returns it as it then is, or nothing if there was nothing to change.
func (c *Client) EditIssue(ctx context.Context, project, iid int, ch IssueChange) (is Issue, err error) {
	in := map[string]any{}
	if ch.Title != nil {
		in["title"] = *ch.Title
	}
	if ch.Description != nil {
		in["description"] = *ch.Description
	}
	if len(ch.AddLabels) > 0 {
		in["add_labels"] = strings.Join(ch.AddLabels, ",")
	}
	if len(ch.RemoveLabels) > 0 {
		in["remove_labels"] = strings.Join(ch.RemoveLabels, ",")
	}
	if ch.Assignees != nil {
		in["assignee_ids"] = ch.Assignees
		if len(ch.Assignees) == 0 {
			in["assignee_ids"] = []int{0} // an empty list is left out by some versions
		}
	}
	if ch.Milestone != nil {
		in["milestone_id"] = *ch.Milestone
	}
	if ch.Event != "" {
		in["state_event"] = ch.Event
	}
	if len(in) == 0 {
		return Issue{}, nil
	}
	_, err = c.call(ctx, http.MethodPut, fmt.Sprintf("v4/projects/%d/issues/%d", project, iid), nil, in, &is)
	return is, err
}

// AddIssue makes an issue. People and the milestone are by their numbers, and no milestone is 0.
func (c *Client) AddIssue(ctx context.Context, project int, title, description string, labels []string, people []int, milestone int) (is Issue, err error) {
	in := map[string]any{"title": title, "description": description}
	if len(labels) > 0 {
		in["labels"] = strings.Join(labels, ",")
	}
	if len(people) > 0 {
		in["assignee_ids"] = people
	}
	if milestone != 0 {
		in["milestone_id"] = milestone
	}
	_, err = c.call(ctx, http.MethodPost, fmt.Sprintf("v4/projects/%d/issues", project), nil, in, &is)
	return is, err
}

// Reorder puts an issue between two others in the boards' order: above is the issue it comes after, and below the one
// it comes before, by ID, or 0.
func (c *Client) Reorder(ctx context.Context, project, iid, above, below int) error {
	in := map[string]int{}
	if above != 0 {
		in["move_before_id"] = above // GitLab's words: the issue placed before this one
	}
	if below != 0 {
		in["move_after_id"] = below
	}
	if len(in) == 0 {
		return nil
	}
	_, err := c.call(ctx, http.MethodPut, fmt.Sprintf("v4/projects/%d/issues/%d/reorder", project, iid), nil, in, nil)
	return err
}

// AddList puts a list of a label at the end of a board.
func (c *Client) AddList(ctx context.Context, project, board, label int) error {
	_, err := c.call(ctx, http.MethodPost, fmt.Sprintf("v4/projects/%d/boards/%d/lists", project, board), nil, map[string]int{"label_id": label}, nil)
	return err
}

// DropList takes a list away from a board. The label stays.
func (c *Client) DropList(ctx context.Context, project, board, list int) error {
	_, err := c.call(ctx, http.MethodDelete, fmt.Sprintf("v4/projects/%d/boards/%d/lists/%s", project, board, strconv.Itoa(list)), nil, nil, nil)
	return err
}
