package browse

import (
	"context"
	"errors"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// ErrHere is the answer to a peek from the declaration itself.
var ErrHere = errors.New("this is where it is declared")

// Peek is a declaration to show without going there: the text of its file, and its last line.
type Peek struct {
	In   string     // the pane that asked, which the application keeps here
	From model.Spot // the name it was asked for at
	Text string
	Last int
}

// Peek finds where a name is declared, as [Flow.Follow] does, and reads it.
func (f *Flow) Peek(ctx context.Context, from model.Spot, name string) (Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, err := f.follow(ctx, from, name, func() (Answer, error) { return Answer{}, ErrHere })
	if err != nil || a.Uses != nil {
		return a, err
	}
	text, err := f.text(ctx, a.To)
	if err != nil {
		return Answer{}, err
	}
	a.Peek = &Peek{From: from, Text: text, Last: ends(strings.Split(text, "\n"), a.To.Line)}
	return a, nil
}

// ends is the last line of what is declared at a line, going by how far the lines are set in.
func ends(lines []string, at int) int {
	if at >= len(lines) {
		return at
	}
	in, last := inset(lines[at]), at
	for i := at + 1; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		if inset(lines[i]) <= in {
			if !strings.ContainsRune("{})]", rune(l[0])) {
				break // the next thing begins
			}
			if last = i; !strings.HasSuffix(l, "{") && !strings.HasSuffix(l, "(") {
				break
			}
		}
		last = i
	}
	return last
}
