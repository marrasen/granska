package kit

import (
	"fmt"
	"strings"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// What every pane with code asks of the application.
type (
	// Follow asks to go to where the name at a spot is declared.
	Follow struct {
		At   model.Spot
		Name string
	}
	// Usages asks where the name at a spot is used.
	Usages struct {
		At   model.Spot
		Name string
	}
	// Callers asks where the function at a spot is called.
	Callers struct {
		At   model.Spot
		Name string
	}
	// Implementations asks what fits the interface at a spot, or what interfaces the type there fits.
	Implementations struct {
		At   model.Spot
		Name string
	}
	// Peek asks what the name at a spot is declared as, to show in the pane In.
	Peek struct {
		In   string
		At   model.Spot
		Name string
	}
	// History asks for the commits that changed the file at a spot.
	History struct{ At model.Spot }
	// Compare opens what changed from one commit to another, of the change's repository, in a window of its own.
	Compare struct{ From, To, Title string }
	// Rest asks what the name at a spot is, for a pane. The answer names the pane too.
	Rest struct {
		In string
		At model.Spot
	}
	// Fetch asks for what was last said to be missing: the packages that the code needs, or a language's server.
	Fetch struct{}
	// Lend asks for a checkout of the user's to take the project's packages from.
	Lend struct{}
)

// OnName is what a key asks about the name it is pressed on, or nil.
func OnName(e input.KeyPress) func(model.Spot, string) gunim.Intent {
	switch shift := e.Mods.Has(input.ModShift); {
	case e.Key == input.KeyU && shift:
		return func(at model.Spot, name string) gunim.Intent { return Callers{at, name} }
	case e.Key == input.KeyU:
		return func(at model.Spot, name string) gunim.Intent { return Usages{at, name} }
	case e.Key == input.KeyI:
		return func(at model.Spot, name string) gunim.Intent { return Implementations{at, name} }
	}
	return nil
}

// What the application tells the panes' holder.
type (
	// Told is a notice. It may have a button, which asks the application to Do something.
	Told struct {
		Title, Body string
		Kind        widget.ToastKind
		Button      string
		Do          gunim.Intent
	}
	// Busy says what is being done, or with no words that it is over.
	Busy struct{ Words string }
)

// Tell shows a notice in a screen's toasts. A new one takes the place of the last.
func Tell(t *widget.Toasts, n Told, u *gunim.UI) {
	to := widget.Toast{Title: n.Title, Body: n.Body, Kind: n.Kind, Key: "told"}
	if n.Button != "" {
		to.Buttons = []widget.ToastButton{{Label: n.Button, OnClick: func(bool, *gunim.UI) gunim.Intent { return n.Do }}}
	}
	t.Show(to, u)
}

// Shorten cuts words to a length, so that a line of progress fits.
func Shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Lines names some lines, which count from 0.
func Lines(first, last int) string {
	if first == last {
		return fmt.Sprintf("line %d", first+1)
	}
	return fmt.Sprintf("lines %d to %d", first+1, last+1)
}

// NewQuote quotes some lines of a text, with a few of those round them.
func NewQuote(at model.Spot, line func(i int) string, count, first, last int) *model.Quote {
	const round, most = 10, 150
	var b strings.Builder
	for i := max(0, first-round); i <= min(count-1, last+round); i++ {
		if i == first+most && i < last {
			fmt.Fprintf(&b, "  (%d more lines)\n", last-i)
			i = last
		}
		mark := ' '
		if i >= first && i <= last {
			mark = '>'
		}
		fmt.Fprintf(&b, "%c %d  %s\n", mark, i+1, line(i))
	}
	return &model.Quote{At: at, First: first, Last: last, Code: b.String()}
}
