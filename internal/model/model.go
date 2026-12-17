// Package model holds the plain values that the parts, the flows and the screens hand each other.
package model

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
}

// Place is some lines of a file as they are in a commit. Lines count from 1.
type Place struct {
	Commit      string
	Path        string
	First, Last int
	Code        string
}
