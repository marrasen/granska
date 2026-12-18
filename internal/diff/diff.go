// Package diff reads what git says changed between two commits.
package diff

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// File is one file that changed.
type File struct {
	Status           byte   // Added, Modified, Deleted, Renamed, Copied or Type changed, by git's letters
	Old, New         string // its path on each side, the same but for a rename or a copy
	OldBlob, NewBlob string // the names of its content, all zeros where there is none
	Link, Module     bool   // it is a symlink, or another repository's commit
	Binary           bool
	Added, Deleted   int
	Hunks            []Hunk
}

// Hunk is a run of lines that changed: which of the old went and which of the new came, as half-open ranges from 0.
type Hunk struct{ OldFrom, OldTo, NewFrom, NewTo int }

// Path is the path the file is known by: the new one, or the old one of a file that is gone.
func (f File) Path() string {
	if f.Status == 'D' {
		return f.Old
	}
	return f.New
}

var errShort = errors.New("git diff output ended unexpectedly")

// Parse reads the output of git diff --raw --no-abbrev -z --patch -U0.
func Parse(b []byte) ([]File, error) {
	var files []File
	field := func() (string, error) {
		s, rest, ok := bytes.Cut(b, []byte{0})
		if !ok {
			return "", errShort
		}
		b = rest
		return string(s), nil
	}
	for len(b) > 0 && b[0] == ':' {
		meta, err := field()
		if err != nil {
			return nil, err
		}
		m := strings.Fields(meta[1:])
		if len(m) != 5 {
			return nil, fmt.Errorf("unexpected line in git diff output: %q", meta)
		}
		f := File{Status: m[4][0], OldBlob: m[2], NewBlob: m[3]}
		f.Link, f.Module = m[0] == "120000" || m[1] == "120000", m[0] == "160000" || m[1] == "160000"
		if f.Old, err = field(); err != nil {
			return nil, err
		}
		f.New = f.Old
		if f.Status == 'R' || f.Status == 'C' {
			if f.New, err = field(); err != nil {
				return nil, err
			}
		}
		files = append(files, f)
	}
	return files, patches(files, bytes.TrimPrefix(b, []byte{0}))
}

// patches reads the hunks. The patches come in the files' order. A file whose type changed has two: it goes, and comes.
func patches(files []File, b []byte) error {
	at, again := -1, false
	line := func() string {
		s, rest, _ := bytes.Cut(b, []byte{'\n'})
		b = rest
		return string(s)
	}
	for len(b) > 0 {
		l := line()
		switch {
		case strings.HasPrefix(l, "diff --git "):
			if at >= 0 && files[at].Status == 'T' && !again {
				again = true
				continue
			}
			at, again = at+1, false
			if at >= len(files) {
				return errors.New("git diff output has more patches than files")
			}
		case at < 0:
			return fmt.Errorf("unexpected line in git diff output: %q", l)
		case strings.HasPrefix(l, "Binary files ") || l == "GIT binary patch":
			files[at].Binary = true
		case strings.HasPrefix(l, "@@ "):
			h, err := hunk(l)
			if err != nil {
				return err
			}
			f := &files[at]
			f.Deleted, f.Added = f.Deleted+h.OldTo-h.OldFrom, f.Added+h.NewTo-h.NewFrom
			// The lines are skipped by their number, as any of them may look like a header.
			for n := h.OldTo - h.OldFrom + h.NewTo - h.NewFrom; n > 0; {
				if len(b) == 0 {
					return errShort
				}
				if b[0] != '\\' { // "\ No newline at end of file"
					n--
				}
				line()
			}
			if again && len(f.Hunks) > 0 { // the second patch of a changed type: the same file, new from its start
				f.Hunks[len(f.Hunks)-1].NewTo = h.NewTo
			} else {
				f.Hunks = append(f.Hunks, h)
			}
		}
	}
	return nil
}

// hunk reads a line such as @@ -3,2 +3 @@.
func hunk(l string) (h Hunk, err error) {
	f := strings.Fields(l)
	if len(f) < 4 || f[1][0] != '-' || f[2][0] != '+' {
		return h, fmt.Errorf("unexpected line in git diff output: %q", l)
	}
	side := func(s string) (from, to int, err error) {
		first, count, some := strings.Cut(s[1:], ",")
		n := 1
		if some {
			if n, err = strconv.Atoi(count); err != nil {
				return 0, 0, err
			}
		}
		at, err := strconv.Atoi(first)
		if err != nil || at < 0 || n < 0 {
			return 0, 0, fmt.Errorf("unexpected line in git diff output: %q", l)
		}
		if n > 0 { // with no lines, the number is of the line before
			at--
		}
		return at, at + n, nil
	}
	if h.OldFrom, h.OldTo, err = side(f[1]); err != nil {
		return h, err
	}
	h.NewFrom, h.NewTo, err = side(f[2])
	return h, err
}

var madeNames = map[string]bool{
	"go.sum": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true, "composer.lock": true, "bun.lock": true,
	"npm-shrinkwrap.json": true, "go.work.sum": true, "Cargo.lock": true, "poetry.lock": true, "uv.lock": true,
}

// Generated reports whether a program wrote the file, so that few want to read it.
func Generated(file, text string) bool {
	base := path.Base(file)
	if madeNames[base] || strings.Contains("/"+file, "/vendor/") || strings.Contains("/"+file, "/node_modules/") ||
		strings.Contains(base, ".min.") || strings.HasSuffix(base, ".map") || strings.HasSuffix(base, ".snap") {
		return true
	}
	head := text[:min(len(text), 600)]
	return strings.Contains(head, "DO NOT EDIT") || strings.Contains(head, "@generated")
}
