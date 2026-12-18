// Package filelink finds the file of a project that some words name, such as "app/main.go:12" in a comment or an answer, or
// that a link in one of its files leads to.
package filelink

import (
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

var lines = regexp.MustCompile(`^L(\d+)(?:-L?\d+)?$`)

var ref = regexp.MustCompile(`^(.*?)(?:(?::|#L)(\d+)(?:[-:,]L?\d+)*)?$`)

// Find is the place that words name, if it is in one of the files. The end of a path will do if only one file has it, and
// so will a path on disk that ends with the whole of a file's.
func Find(files []string, words string) (model.Spot, bool) {
	m := ref.FindStringSubmatch(strings.ReplaceAll(strings.TrimSpace(words), `\`, "/"))
	if m == nil {
		return model.Spot{}, false
	}
	if !strings.ContainsAny(m[1], "./") || strings.ContainsAny(m[1], " :") {
		return model.Spot{}, false
	}
	name := strings.TrimPrefix(m[1], "./")
	line, _ := strconv.Atoi(m[2])
	at := model.Spot{Line: max(0, line-1)}
	if slices.Contains(files, name) {
		at.Path = name
		return at, true
	}
	for _, f := range files {
		switch {
		case strings.HasSuffix(f, "/"+name), strings.HasPrefix(name, "/") && strings.HasSuffix(name, "/"+f) && strings.Contains(f, "/"):
			if at.Path != "" {
				return model.Spot{}, false
			}
			at.Path = f
		}
	}
	return at, at.Path != ""
}

// Follow is where a link in the file from leads within the project: a line of one of the files, or a heading of it by its
// name in a link. A link starts at the folder that from is in, or with a slash at the top of the project. One to a folder
// leads to its README.
func Follow(files []string, from, link string) (at model.Spot, heading string, ok bool) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return model.Spot{}, "", false
	}
	if m := lines.FindStringSubmatch(u.Fragment); m != nil {
		line, _ := strconv.Atoi(m[1])
		at.Line = max(0, line-1)
	} else {
		heading = u.Fragment
	}
	switch {
	case u.Path == "":
		at.Path = from
	case strings.HasPrefix(u.Path, "/"):
		at.Path = path.Clean(u.Path)[1:]
	default:
		at.Path = path.Join(path.Dir(from), u.Path)
	}
	if slices.Contains(files, at.Path) {
		return at, heading, true
	}
	for _, f := range files {
		if dir, name := path.Split(f); path.Join(dir, ".") == path.Join(at.Path, ".") && strings.EqualFold(name, "readme.md") {
			at.Path = f
			return at, heading, true
		}
	}
	return model.Spot{}, "", false
}
