package review

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// The list's keys are "d" and a folder's path, or "f" and a file's number.

func fileKey(file int) widget.Key { return widget.Key("f" + strconv.Itoa(file)) }

// folders are the folders a file is listed under, the outermost first. A folder that holds nothing but one other is listed
// together with it.
func (s *Diff) folders(file int) []string {
	parts := strings.Split(s.files[file].Name, "/")
	var out []string
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/") + "/"
		if i < len(parts)-1 && s.alone(dir, dir+parts[i]+"/") {
			continue
		}
		out = append(out, dir)
	}
	return out
}

// alone reports whether every file below dir is below inner. The files are in order, so the first and the last below dir tell.
func (s *Diff) alone(dir, inner string) bool {
	for _, f := range s.files {
		if strings.HasPrefix(f.Name, dir) && !strings.HasPrefix(f.Name, inner) {
			return false
		}
	}
	return true
}

// list gives the tree its rows.
func (s *Diff) list(u *gunim.UI) {
	var keys []widget.Key
	listed := map[string]bool{}
	for i := range s.files {
		shut := false
		for _, d := range s.dirs[i] {
			if shut {
				break
			}
			if !listed[d] {
				listed[d] = true
				keys = append(keys, widget.Key("d"+d))
			}
			shut = s.closed[d]
		}
		if !shut {
			keys = append(keys, fileKey(i))
		}
	}
	s.tree.SetKeys(keys, kit.In(s.tree, u))
}

// row is the key of the row that stands for a file: its own, or that of the folder it is shut in.
func (s *Diff) row(file int) widget.Key {
	for _, d := range s.dirs[file] {
		if s.closed[d] {
			return widget.Key("d" + d)
		}
	}
	return fileKey(file)
}

func (s *Diff) item(k widget.Key) widget.TreeItem {
	if k[0] == 'd' {
		dir := string(k[1:])
		n, viewed, up := 0, 0, []string(nil)
		for i, f := range s.files {
			if !strings.HasPrefix(f.Name, dir) {
				continue
			}
			if n++; f.Ticked {
				viewed++
			}
			if up == nil {
				up = s.dirs[i]
			}
		}
		depth, above := 0, ""
		for _, d := range up {
			if len(d) < len(dir) {
				depth, above = depth+1, d
			}
		}
		return widget.TreeItem{Text: strings.TrimSuffix(dir[len(above):], "/"), Depth: depth, Branch: true, Open: !s.closed[dir],
			Detail: fmt.Sprintf("%d/%d", viewed, n), Faint: viewed == n}
	}
	i, _ := strconv.Atoi(string(k[1:]))
	f := s.files[i]
	it := widget.TreeItem{Text: f.Name[strings.LastIndexByte(f.Name, '/')+1:], Depth: len(s.dirs[i]), Faint: f.Ticked}
	ink := func(t theme.Token[color.NRGBA]) { it.IconInk = &t }
	switch s.change.Files[i].Status {
	case 'A':
		it.Icon = icon.FilePlus
		ink(codeview.AddInk)
	case 'D':
		it.Icon = icon.FileMinus
		ink(codeview.DelInk)
	case 'R', 'C':
		it.Icon = icon.FileSymlink
		ink(widget.Placeholder)
	default:
		it.Icon = kit.FileIcon(f.Name)
		ink(kit.FileInk(f.Name))
	}
	if f.Ticked {
		it.Icon = icon.Check
		ink(widget.Accent)
	}
	var counts []string
	if f.Added > 0 {
		counts = append(counts, "+"+strconv.Itoa(f.Added))
	}
	if f.Deleted > 0 {
		counts = append(counts, "−"+strconv.Itoa(f.Deleted))
	}
	it.Detail = strings.Join(counts, " ")
	return it
}

func (s *Diff) pick(k widget.Key, u *gunim.UI) gunim.Intent {
	if k[0] == 'd' {
		dir := string(k[1:])
		s.closed[dir] = !s.closed[dir]
		s.list(u)
		return nil
	}
	i, _ := strconv.Atoi(string(k[1:]))
	s.Pick(func() { s.view.ShowFile(i, u) }, u)
	return nil
}

// listKeys are the keys in the list. There v and x are about the file under the cursor, wherever the diff is.
func (s *Diff) listKeys(e input.KeyPress, u *gunim.UI) bool {
	plain := !e.Mods.Has(input.ModControl) && !e.Mods.Has(input.ModAlt)
	if plain && (e.Key == input.KeyV || e.Key == input.KeyX) {
		if k, ok := s.tree.Cursor(); ok && k[0] == 'f' {
			i, _ := strconv.Atoi(string(k[1:]))
			s.view.ShowFile(i, u)
			return s.onFile(e, i, u)
		}
		s.Tell(kit.Told{Title: "Select a file first", Kind: widget.ToastInfo}, u)
		return true
	}
	return s.keys(e, u)
}
