// Package filelink finds the file of a project that some words name, such as "app/main.go:12" in a comment or an answer.
package filelink

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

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
