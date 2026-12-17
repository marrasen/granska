// Package reference writes the text that points somebody, or an AI in another chat, to some lines of a change.
package reference

import (
	"fmt"
	"path"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// Text is the reference, without the code if p has none. It stands on its own: whoever gets it needs neither granska nor the branch, which may be gone.
func Text(mr model.MR, p model.Place) string {
	var b strings.Builder
	if mr.URL != "" {
		fmt.Fprintf(&b, "Merge request !%d: %s\n%s\n", mr.IID, mr.Title, mr.URL)
	}
	lines := fmt.Sprint(p.First)
	if p.Last > p.First {
		lines += fmt.Sprintf("-%d", p.Last)
	}
	when := "after the change"
	if p.Commit == mr.Base {
		when = "before the change"
	}
	if p.Library {
		fmt.Fprintf(&b, "%s:%s, in a library it uses\n", p.Path, lines)
	} else {
		fmt.Fprintf(&b, "%s:%s at commit %s (%s)\n", p.Path, lines, p.Commit, when)
	}
	if p.Code != "" {
		b.WriteString(fenced(p))
	}
	if mr.URL != "" && !p.Library {
		fmt.Fprintf(&b, "To see that version: git fetch origin %s && git show '%s:%s'\n", p.Commit, p.Commit, strings.ReplaceAll(p.Path, "'", `'\''`))
	}
	return b.String()
}

func fenced(p model.Place) string {
	// A fence longer than any in the code, so the code can't end it.
	fence := "```"
	for strings.Contains(p.Code, fence) {
		fence += "`"
	}
	return fmt.Sprintf("%s%s\n%s\n%s\n", fence, strings.TrimPrefix(path.Ext(p.Path), "."), strings.TrimRight(p.Code, "\n"), fence)
}
