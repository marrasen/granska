package model

import "time"

// Comment is what somebody wrote about an issue. Its description is one too, with no ID.
type Comment struct {
	ID        int
	Thread    string // what GitLab knows the conversation by, to answer in it
	Answers   int    // the comment that began the conversation, or 0 for that one
	Author    Person
	At        time.Time
	Body      string
	Edited    bool
	Reactions []Reaction
}

// Reaction is an emoji that people gave a comment.
type Reaction struct {
	Name string // GitLab's, such as thumbsup
	Who  []Person
}
