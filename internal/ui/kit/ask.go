package kit

import (
	"strings"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// What every screen with code asks of the application.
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
	// Rest asks what the name at a spot is. It is answered with About.
	Rest struct{ At model.Spot }
	// Fetch asks for the packages that the code needs and this computer lacks.
	Fetch struct{}
)

// What the application tells a screen with code.
type (
	// Told is a notice. Fetch offers to download what is missing.
	Told struct {
		Title, Body string
		Kind        widget.ToastKind
		Fetch       bool
	}
	// Back says that the screen over this one has gone.
	Back struct{}
	// Busy says what is being done, or with no words that it is over.
	Busy struct{ Words string }
)

// Tell shows a notice in a screen's toasts. A new one takes the place of the last.
func Tell(t *widget.Toasts, n Told, u *gunim.UI) {
	to := widget.Toast{Title: n.Title, Body: n.Body, Kind: n.Kind, Key: "told"}
	if n.Fetch {
		to.Buttons = []widget.ToastButton{{Label: "Download them", OnClick: func(bool, *gunim.UI) gunim.Intent { return Fetch{} }}}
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
