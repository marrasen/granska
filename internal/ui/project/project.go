// Package project is the pane with all files of the project, as they are after the change.
package project

import (
	"cmp"
	"image/color"
	"path"
	"slices"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/filelink"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Files are the paths of all files.
type Files struct{ List []string }

// Pane is a tree of the files. Those that the change touched are marked, and so are the folders they are in.
type Pane struct {
	*widget.Overlay
	OnPick func(path string, u *gunim.UI)

	tree    *widget.Tree
	doing   *kit.Doing          // until the files are known. Not the tree's Empty: gunim leaves that over the rows once they come, where it takes their clicks
	files   []string            // in order, so that those of a folder stand together
	changed map[string]byte     // by path: what git says happened, such as M. Folders end with a slash.
	open    map[string]bool     // folders
	kids    map[string][]string // what a folder holds, once it has been opened
}

// New makes an empty tree. Changed says what happened to the files that the change touched, as git does, by path.
func New(changed map[string]byte) *Pane {
	p := &Pane{tree: widget.NewTree(), changed: map[string]byte{}, open: map[string]bool{}, kids: map[string][]string{}}
	for f, how := range changed {
		p.changed[f] = how
		for _, d := range above(f) {
			p.changed[d] = 'M'
		}
	}
	p.doing = kit.NewDoing(true)
	p.doing.Set("Loading files", nil)
	p.tree.Item, p.tree.OnActivate = p.item, p.pick
	p.tree.DoubleClick = true
	p.Overlay = widget.NewOverlay(p.tree).Add(p.doing, widget.AtCenter, geom.Point{})
	return p
}

// above are the folders a file is in, the outermost first.
func above(file string) (out []string) {
	for i, c := range file {
		if c == '/' {
			out = append(out, file[:i+1])
		}
	}
	return out
}

// Set gives the tree its files.
func (p *Pane) Set(f Files, u *gunim.UI) {
	p.files = slices.Sorted(slices.Values(f.List))
	p.doing.Set("", u)
	clear(p.kids)
	p.list(u)
}

// Names are all files.
func (p *Pane) Names() []string { return p.files }

// Find is the place in one of the files that some words name.
func (p *Pane) Find(words string) (model.Spot, bool) { return filelink.Find(p.files, words) }

// Follow is where a link in a file leads, as [filelink.Follow] says.
func (p *Pane) Follow(from, link string) (at model.Spot, heading string, ok bool) {
	return filelink.Follow(p.files, from, link)
}

// Reveal opens the folders that a file is in, and puts the cursor on it.
func (p *Pane) Reveal(file string, u *gunim.UI) {
	if _, ok := slices.BinarySearch(p.files, file); !ok {
		return
	}
	news := false
	for _, d := range above(file) {
		news = news || !p.open[d]
		p.open[d] = true
	}
	if news {
		p.list(u)
	}
	p.tree.SetCursor(widget.Key(file), u)
}

// in is what a folder holds: folders, then files, each in order of name.
func (p *Pane) in(dir string) []string {
	if out, ok := p.kids[dir]; ok {
		return out
	}
	var out []string
	i, _ := slices.BinarySearch(p.files, dir)
	for i < len(p.files) && strings.HasPrefix(p.files[i], dir) {
		name, _, deeper := strings.Cut(p.files[i][len(dir):], "/")
		if !deeper {
			out = append(out, dir+name)
			i++
			continue
		}
		out = append(out, dir+name+"/")
		i, _ = slices.BinarySearch(p.files, dir+name+"0") // 0 comes right after the slash
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(strings.Count(b, "/")-strings.Count(a, "/"), strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	p.kids[dir] = out
	return out
}

func (p *Pane) list(u *gunim.UI) {
	var keys []widget.Key
	var walk func(dir string)
	walk = func(dir string) {
		for _, k := range p.in(dir) {
			keys = append(keys, widget.Key(k))
			if p.open[k] {
				walk(k)
			}
		}
	}
	walk("")
	p.tree.SetKeys(keys, kit.In(p.tree, u))
}

func (p *Pane) item(k widget.Key) widget.TreeItem {
	name := strings.TrimSuffix(string(k), "/")
	it := widget.TreeItem{Text: path.Base(name), Depth: strings.Count(name, "/"), Icon: kit.FileIcon(name)}
	if it.Branch = name != string(k); it.Branch {
		it.Open, it.Icon = p.open[string(k)], icon.Folder
		if it.Open {
			it.Icon = icon.FolderOpen
		}
	}
	ink := func(t theme.Token[color.NRGBA]) { it.IconInk = &t }
	switch p.changed[string(k)] {
	case 0:
		if it.Branch {
			ink(widget.Placeholder)
		} else {
			ink(kit.FileInk(name))
		}
	case 'A':
		ink(codeview.AddInk)
		it.Detail = "new"
	default:
		ink(widget.Accent)
		if !it.Branch {
			it.Detail = "changed"
		}
	}
	return it
}

func (p *Pane) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	name := string(k)
	if !strings.HasSuffix(name, "/") {
		p.OnPick(name, u)
		return nil
	}
	p.open[name] = !p.open[name]
	p.list(u)
	return nil
}
