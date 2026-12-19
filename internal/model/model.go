// Package model holds the plain values that the parts, the flows and the screens hand each other.
package model

import (
	"time"
	"unicode/utf8"
)

// MR is a merge request, or a change between two commits of a local repository, which has no Server.
type MR struct {
	Server  string // such as https://gitlab.example.com
	Project string // its path, such as group/app, or a local repository's folder
	IID     int
	Title   string
	State   string // opened, merged, closed or locked
	Author  string
	Source  string // branches
	Target  string
	URL     string
	Base    string // commits' full names
	Head    string
	Draft   bool
	Updated time.Time
	Merged  time.Time // or zero
	Created time.Time
	// What the list of merge requests shows besides. A single one asked for has them too.
	Labels    []string
	Colours   map[string]string `json:",omitempty"` // of the labels, such as #6699cc, as far as they are known
	Comments  int
	Reviewers []string
	Conflicts bool
}

// Project is a project on the server.
type Project struct {
	ID   int
	Path string // such as group/app
}

// Note is something said about a merge request.
type Note struct {
	Author string
	At     time.Time
	Body   string
}

// Thread is a conversation about a merge request, or with a Path about a line of it.
type Thread struct {
	ID       string
	Path     string
	Old      bool // the line is as it was before the change
	Line     int  // from 0
	Whole    bool // it is about all of the file, and no line
	Head     string
	Resolved bool
	Closes   bool // it can be resolved, and opened again
	Notes    []Note
}

// Remark is what the user says about a merge request: as a whole, about some lines, or in a Thread.
type Remark struct {
	Thread  string // its ID, or nothing for a new one
	On      *Lines
	Body    string
	Resolve *bool // resolve the thread, or open it again, or nil to leave it
}

// Lines are some lines of a diff, for a remark on them.
type Lines struct {
	Old, New    string // the file's path before and after
	First, Last Line
}

// Line is a line of a diff, its numbers from 1. One that came has the number of the old line it stands before, and one that
// went that of the new.
type Line struct {
	Old, New   int
	Came, Went bool
}

// Commit is one commit of a change, or of a file's history.
type Commit struct {
	SHA, Title, Author string
	At                 time.Time
}

// Blame is where the lines of a file come from: for each line, from 0, the index in Commits of the one that last changed it.
type Blame struct {
	Commits []Commit
	Of      []int
}

// Event is something that happened in a project.
type Event struct {
	At      time.Time
	Who     string
	What    string // such as "merged"
	Project string // or nothing, for one of the user's own whose project can't be read
	IID     int    // of the merge request it is about, or 0
	Title   string
	Issue   bool   // it is about an issue, and IID is that one's
	Mine    bool   // the user did it
	ID      int    // the server's, or 0
	Link    string // where to read of it, for one about neither, or nothing
}

// Reply is a bit of what an assistant answers.
type Reply struct {
	Text  string // more of the answer
	Looks string // what it looks at meanwhile, such as "Read app/main.go"
	End   bool   // the answer is over
	Lost  bool   // with End: it no longer knows the conversation
	Err   error  // with End: why there is no more
}

// Quote is some lines that a question is about.
type Quote struct {
	At          Spot
	First, Last int    // from 0
	Code        string // with some of the lines round them, and their numbers
}

// Place is some lines of a file as they are in a commit. Lines count from 1.
type Place struct {
	Commit      string
	Path        string
	First, Last int
	Code        string
	Library     bool // not of the project, so that no commit has it
}

// Spot is a name in a file: one of the repository, as it is before or after a change, or one outside it, such as of a
// library. Line and Col count from 0, Col and Len in bytes.
type Spot struct {
	Path           string // in the repository, with slashes, or the whole path on this computer
	Outside        bool   // of the repository
	Old            bool   // as it is before the change
	Line, Col, Len int
}

// Point is a name in a file on this computer as language servers count: Col and Len are in UTF-16 units.
type Point struct {
	File           string
	Line, Col, Len int
}

// Symbol is something that a file declares, found by how the line looks and not by what it means.
type Symbol struct {
	Name      string
	Path      string // in the repository
	Line, Col int    // from 0, Col in bytes
	Type      bool   // a type, a class or an interface
}

// Approval is who approved a merge request, and whether the user did and may.
type Approval struct {
	By        []string
	Mine, May bool
}

// Match is a place where a text was found.
type Match struct {
	At   Spot
	Text string // the line's
}

// Units is the UTF-16 column of byte col in line, and Bytes the way back.
func Units(line string, col int) int {
	n := 0
	for _, r := range line[:min(col, len(line))] {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// Bytes is the byte of UTF-16 column col in line.
func Bytes(line string, col int) int {
	i := 0
	for i < len(line) && col > 0 {
		r, size := utf8.DecodeRuneInString(line[i:])
		col--
		if r >= 0x10000 {
			col--
		}
		i += size
	}
	return i
}
