package kit

import (
	"path"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
)

// Pane is a part of the window that a tab shows: a body, and over it a bar, or nil, which may fold away. The keyboard goes
// to the body first. A pane embeds it.
type Pane struct {
	body, bar gunim.Node
	keys      func(e input.KeyPress, u *gunim.UI) bool
}

// NewPane makes a pane. Keys hears each key pressed in it first, and says whether it took it.
func NewPane(body, bar gunim.Node, keys func(e input.KeyPress, u *gunim.UI) bool) *Pane {
	return &Pane{body, bar, keys}
}

// Children implements [gunim.Composite].
func (p *Pane) Children() []gunim.Node {
	if p.bar == nil {
		return []gunim.Node{p.body}
	}
	return []gunim.Node{p.body, p.bar}
}

// KeyFirst implements [gunim.KeyFirst].
func (p *Pane) KeyFirst(e input.KeyPress, u *gunim.UI) bool { return p.keys(e, u) }

// Layout implements [gunim.Node].
func (p *Pane) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	var top float32
	if p.bar != nil {
		top = kids.At(1).Layout(gunim.Constraints{Min: geom.Sz(c.Max.W, 0), Max: c.Max}).H
		kids.At(1).Place(geom.Point{})
	}
	kids.At(0).Layout(gunim.Tight(geom.Sz(c.Max.W, max(0, c.Max.H-top))))
	kids.At(0).Place(geom.Pt(0, top))
	return c.Max
}

// Paint implements [gunim.Node].
func (p *Pane) Paint(pr *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(pr)
	if p.bar != nil {
		kids.At(1).Paint(pr)
	}
}

// FileIcon is the icon for a file of a name.
func FileIcon(name string) *icon.Icon {
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".php", ".py", ".rs", ".c", ".h", ".cpp", ".cs", ".java", ".sh", ".ps1", ".sql",
		".html", ".twig", ".vue", ".svelte", ".css", ".scss", ".less", ".proto", ".graphql", ".xml":
		return icon.FileCode
	case ".json", ".jsonc":
		return icon.FileJson2
	case ".yml", ".yaml", ".toml", ".ini", ".env", ".conf", ".mod", ".sum", ".lock", ".neon":
		return icon.FileCog
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".bmp":
		return icon.FileImage
	case ".md", ".txt", ".rst", ".log":
		return icon.FileText
	}
	return icon.File
}
