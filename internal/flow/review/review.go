// Package review gets one change ready to read and remembers which of its files were viewed.
package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/reference"
)

// Source is where a change's code comes from: a clone.
type Source interface {
	// Fetch gets the commits that aren't there yet.
	Fetch(ctx context.Context, commits ...string) error
	Diff(ctx context.Context, base, head string) ([]byte, error)
	// Texts are files as they are in a commit, in the order asked for, nil for one that can't be shown.
	Texts(ctx context.Context, commit string, files []string) ([][]byte, error)
}

// Keeper remembers which files were viewed.
type Keeper interface {
	Viewed(model.MR) (map[string]bool, error)
	SetViewed(model.MR, map[string]bool) error
}

// File is a file that changed, with both its texts.
type File struct {
	diff.File
	OldText, NewText string
	Note             string // why there are no lines to show
	Generated        bool   // written by a program
	Viewed           bool   // when the change was opened
}

// Change is what the screen shows. It isn't changed once made.
type Change struct {
	MR    model.MR
	Files []File
	Since bool // it is only what changed after a review, so that the MR's Base is the commit reviewed
}

// Flow is the work behind the screen.
type Flow struct {
	Change Change
	keep   Keeper
	viewed map[string]bool
}

// key names a file by its path and content, so that it counts as viewed until the content changes.
func key(f diff.File) string { return f.Path() + " " + f.OldBlob + " " + f.NewBlob }

// Since reads what has changed in a merge request after a commit that was reviewed. What its target branch brought in
// meanwhile is left out, save in the files that the merge request changes too, or changed when it was reviewed. base is
// what it was compared with then, or nothing if nobody knows.
func Since(ctx context.Context, mr model.MR, reviewed, base string, from Source, keep Keeper) (*Flow, error) {
	if base == "" {
		base = mr.Base
	}
	if err := from.Fetch(ctx, mr.Head, mr.Base, reviewed, base); err != nil {
		return nil, fmt.Errorf("getting the version that you reviewed: %w", err)
	}
	own := map[string]bool{}
	for _, v := range [][2]string{{mr.Base, mr.Head}, {base, reviewed}} { // a file may have been taken back since
		b, err := from.Diff(ctx, v[0], v[1])
		if err != nil {
			return nil, err
		}
		all, err := diff.Parse(b)
		if err != nil {
			return nil, err
		}
		for _, f := range all {
			own[f.Old], own[f.New] = true, true
		}
	}
	mr.Base = reviewed
	f, err := load(ctx, mr, from, keep, func(d diff.File) bool { return own[d.Old] || own[d.New] })
	if err != nil {
		return nil, err
	}
	f.Change.Since = true
	return f, nil
}

// Load reads a change.
func Load(ctx context.Context, mr model.MR, from Source, keep Keeper) (*Flow, error) {
	return load(ctx, mr, from, keep, func(diff.File) bool { return true })
}

func load(ctx context.Context, mr model.MR, from Source, keep Keeper, fits func(diff.File) bool) (*Flow, error) {
	if mr.Base == "" || mr.Head == "" {
		return nil, errors.New("GitLab has no diff for this merge request, perhaps as it has no commits")
	}
	if err := from.Fetch(ctx, mr.Head, mr.Base); err != nil {
		return nil, err
	}
	b, err := from.Diff(ctx, mr.Base, mr.Head)
	if err != nil {
		return nil, err
	}
	found, err := diff.Parse(b)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(found, func(d diff.File) bool { return !fits(d) })
	slices.SortStableFunc(found, func(a, b diff.File) int { return compare(a.Path(), b.Path()) })
	viewed, err := keep.Viewed(mr)
	if err != nil {
		return nil, fmt.Errorf("reading which files you have viewed: %w", err)
	}
	f := &Flow{Change: Change{MR: mr, Files: make([]File, len(found))}, keep: keep, viewed: viewed}
	var texts [2][][]byte
	var errs [2]error
	var wait sync.WaitGroup
	for side, commit := range []string{mr.Base, mr.Head} {
		paths := make([]string, len(found))
		for i, d := range found {
			if paths[i] = d.Old; side == 1 {
				paths[i] = d.New
			}
		}
		wait.Go(func() { texts[side], errs[side] = from.Texts(ctx, commit, paths) })
	}
	wait.Wait()
	for side := range texts {
		if errs[side] != nil {
			return nil, errs[side]
		}
	}
	for i, d := range found {
		n := File{File: d, Viewed: viewed[key(d)]}
		was, now := texts[0][i], texts[1][i]
		switch {
		case d.Module:
			n.Note = "Another repository's commit: from " + short(d.OldBlob) + " to " + short(d.NewBlob)
		case d.Binary:
			n.Note = "Not text, so there is nothing to show"
		case d.Status != 'A' && was == nil || d.Status != 'D' && now == nil:
			n.Note = "Too large to show"
		case len(d.Hunks) == 0 && d.Old != d.New:
			n.Note = "Renamed, with nothing else changed"
		case len(d.Hunks) == 0 && len(was)+len(now) == 0:
			n.Note = "An empty file"
		case len(d.Hunks) == 0:
			n.Note = "Only its permissions changed"
		default:
			if d.Status != 'A' {
				n.OldText = string(was)
			}
			if d.Status != 'D' {
				n.NewText = string(now)
			}
			n.Generated = diff.Generated(d.Path(), n.NewText)
		}
		f.Change.Files[i] = n
	}
	return f, nil
}

func short(commit string) string {
	if strings.Trim(commit, "0") == "" {
		return "nothing"
	}
	return commit[:min(len(commit), 12)]
}

// compare orders paths as the file list shows them: in each folder the folders first.
func compare(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	for i := range min(len(as), len(bs)) {
		if as[i] == bs[i] {
			continue
		}
		if la, lb := i == len(as)-1, i == len(bs)-1; la != lb {
			if la {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(as[i]), strings.ToLower(bs[i])), cmp.Compare(as[i], bs[i]))
	}
	return cmp.Compare(len(as), len(bs))
}

// SetViewed remembers whether a file was viewed.
func (f *Flow) SetViewed(file int, on bool) error {
	if file < 0 || file >= len(f.Change.Files) {
		return nil
	}
	now := maps.Clone(f.viewed)
	if k := key(f.Change.Files[file].File); on {
		now[k] = true
	} else {
		delete(now, k)
	}
	f.viewed = now
	return f.keep.SetViewed(f.Change.MR, now)
}

// Lines are some lines of one side of a file, counted from 0, as a remark on them names them.
func (c Change) Lines(file int, old bool, first, last int) *model.Lines {
	f := c.Files[file]
	line := func(n int) model.Line {
		by := 0 // how much further down a line is after the change, from what came above it
		for _, h := range f.Hunks {
			from, to := h.NewFrom, h.NewTo
			if old {
				from, to = h.OldFrom, h.OldTo
			}
			switch {
			case n < from:
			case n < to && old:
				return model.Line{Old: n + 1, New: h.NewFrom + 1, Went: true}
			case n < to:
				return model.Line{Old: h.OldTo + 1, New: n + 1, Came: true}
			default:
				by = h.NewTo - h.OldTo
				continue
			}
			break
		}
		if old {
			return model.Line{Old: n + 1, New: n + by + 1}
		}
		return model.Line{Old: n - by + 1, New: n + 1}
	}
	return &model.Lines{Old: f.Old, New: f.New, First: line(first), Last: line(last)}
}

// Reference is the text to paste into another chat about some lines of a file, counted from 0.
func (c Change) Reference(file int, old bool, first, last int, code string) string {
	f := c.Files[file]
	p := model.Place{Commit: c.MR.Head, Path: f.New, First: first + 1, Last: last + 1, Code: code}
	if old {
		p.Commit, p.Path = c.MR.Base, f.Old
	}
	return reference.Text(c.MR, p)
}
