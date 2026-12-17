// Package mark writes and reads the comment that says somebody has reviewed a merge request by hand.
package mark

import (
	"fmt"
	"regexp"
	"strings"
)

// Emoji is the reaction that goes with the comment, so GitLab can list what has none.
const Emoji = "microscope"

// Mark is one review: the commits that were on screen, and whether the change was also tried out.
type Mark struct {
	Head, Base string
	Tested     bool
}

// Format is the comment's text.
func (m Mark) Format() string {
	tested := "no"
	if m.Tested {
		tested = "yes"
	}
	return fmt.Sprintf("Manually reviewed at `%.12s`.\n\n<!-- granska:v1 reviewed sha=%s base=%s tested=%s -->", m.Head, m.Head, m.Base, tested)
}

var (
	line = regexp.MustCompile(`(?m)^<!-- granska:v1 reviewed ((?:[a-z]+=[0-9a-zA-Z]+ )+)-->\r?$`)
	sha  = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

// Parse finds the newest mark in a comment. The caller checks who wrote the comment: only their own marks count.
func Parse(body string) (Mark, bool) {
	m := line.FindStringSubmatch(body)
	if m == nil {
		return Mark{}, false
	}
	var out Mark
	for _, pair := range strings.Fields(m[1]) {
		k, v, _ := strings.Cut(pair, "=")
		switch k {
		case "sha":
			out.Head = v
		case "base":
			out.Base = v
		case "tested":
			out.Tested = v == "yes"
		}
	}
	return out, sha.MatchString(out.Head) && sha.MatchString(out.Base)
}
