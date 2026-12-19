package kit

import (
	"hash/fnv"
	"image/color"
	"path"
	"strconv"
	"strings"

	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// The colours of what things are, the same on every screen: green is open or approved, violet merged, red closed, failed
// or broken, amber waiting or changed, and blue is what may be read.
var (
	Green  = theme.Foreground("granska.green", color.NRGBA{R: 0x56, G: 0xd3, B: 0x64, A: 0xff})
	Violet = theme.Foreground("granska.violet", color.NRGBA{R: 0xb3, G: 0x8c, B: 0xff, A: 0xff})
	Red    = theme.Foreground("granska.red", color.NRGBA{R: 0xff, G: 0x7b, B: 0x72, A: 0xff})
	Amber  = theme.Foreground("granska.amber", color.NRGBA{R: 0xe9, G: 0xb3, B: 0x4a, A: 0xff})
	Blue   = theme.Foreground("granska.blue", color.NRGBA{R: 0x6c, G: 0xb0, B: 0xff, A: 0xff})
	Teal   = theme.Foreground("granska.teal", color.NRGBA{R: 0x4f, G: 0xc7, B: 0xc0, A: 0xff})
	Pink   = theme.Foreground("granska.pink", color.NRGBA{R: 0xf0, G: 0x88, B: 0xb8, A: 0xff})
	// Muted is behind a label whose colour isn't known.
	Muted = theme.Color("granska.plain", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x16})
)

// Light sets them for a light theme.
var Light = []theme.Entry{
	theme.Set(Green, color.NRGBA{R: 0x1a, G: 0x7f, B: 0x37, A: 0xff}), theme.Set(Violet, color.NRGBA{R: 0x6f, G: 0x42, B: 0xc9, A: 0xff}),
	theme.Set(Red, color.NRGBA{R: 0xcf, G: 0x22, B: 0x2e, A: 0xff}), theme.Set(Amber, color.NRGBA{R: 0x9a, G: 0x5f, B: 0x00, A: 0xff}),
	theme.Set(Blue, color.NRGBA{R: 0x1f, G: 0x63, B: 0xd0, A: 0xff}), theme.Set(Teal, color.NRGBA{R: 0x0f, G: 0x76, B: 0x72, A: 0xff}),
	theme.Set(Pink, color.NRGBA{R: 0xb0, G: 0x36, B: 0x78, A: 0xff}), theme.Set(Muted, color.NRGBA{A: 0x10}),
}

// Hex reads a colour as GitLab writes it, as #1f75cb.
func Hex(s string) (color.NRGBA, bool) {
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	if err != nil || len(s) != 7 || s[0] != '#' {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, true
}

// LabelInks are the fill of a label of a colour, as GitLab writes it, and black or white for its words, whichever reads
// better. It reports false for a colour it can't read.
func LabelInks(hex string) (fill, ink theme.Token[color.NRGBA], ok bool) {
	c, ok := Hex(hex)
	if !ok {
		return fill, ink, false
	}
	on := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	if 299*int(c.R)+587*int(c.G)+114*int(c.B) > 150_000 {
		on = color.NRGBA{R: 0x1b, G: 0x1d, B: 0x23, A: 0xff}
	}
	return theme.Fixed(c), theme.Fixed(on), true
}

// Tag is a label of a colour, as GitLab writes it, or "".
func Tag(name, hex string) *widget.Badge {
	b := widget.NewBadge(name)
	if fill, ink, ok := LabelInks(hex); ok {
		b.Fill, b.Ink = fill, ink
	}
	return b
}

// TagSpans are labels in a table.
func TagSpans(names []string, hex map[string]string) (out []widget.GridSpan) {
	for i, name := range names {
		if i > 0 {
			out = append(out, widget.GridSpan{Text: " "})
		}
		sp := widget.GridSpan{Text: name}
		if fill, ink, ok := LabelInks(hex[name]); ok {
			sp.Fill, sp.Ink = fill, ink
		} else {
			sp.Fill = Muted
		}
		out = append(out, sp)
	}
	return out
}

// tints colour people. White reads on all of them, and so do they on a dark or a light ground.
var tints = []string{"#4a86e8", "#d9772b", "#2f9e74", "#a35fd6", "#d14b6f", "#2b93b5", "#8a8f2a", "#c0559e", "#5c6ad9", "#c2503d", "#4c9a3f", "#97704a"}

// Tint is somebody's colour, the same wherever they show.
func Tint(name string) color.NRGBA {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	c, _ := Hex(tints[h.Sum32()%uint32(len(tints))])
	return c
}

// PersonInk is [Tint] for a widget.
func PersonInk(name string) theme.Token[color.NRGBA] { return theme.Fixed(Tint(name)) }

// Avatar is somebody's round with their initials.
func Avatar(name string) *widget.Avatar {
	a := widget.NewAvatar(name)
	a.Fill = PersonInk(name)
	return a
}

// PersonSpan is somebody in a table.
func PersonSpan(name string) []widget.GridSpan {
	if name == "" {
		return nil
	}
	return []widget.GridSpan{{Icon: icon.CircleUserRound, Ink: PersonInk(name)}, {Text: " " + name}}
}

// FileInk is the colour of a file's icon, by what kind of file it is.
func FileInk(name string) theme.Token[color.NRGBA] {
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".ts", ".tsx", ".py", ".sql", ".c", ".h", ".cpp":
		return Blue
	case ".js", ".jsx", ".mjs", ".cjs", ".json", ".jsonc", ".sh", ".ps1":
		return Amber
	case ".php", ".cs", ".proto", ".graphql":
		return Violet
	case ".html", ".twig", ".vue", ".svelte", ".xml", ".rs", ".java":
		return Red
	case ".css", ".scss", ".less":
		return Pink
	case ".md", ".txt", ".rst":
		return Teal
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".bmp":
		return Green
	}
	return widget.Placeholder
}
