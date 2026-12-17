// Package gocheck finds out what names in Go code mean: where they are declared, where they are used and what they are.
// It reads source with Go's own type checker, and only as much as an answer needs: the functions of the package asked
// about, and nothing but declarations of what that imports. `go list` says which files belong together. No code it
// reads is ever run.
package gocheck

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/marrasen/granska/internal/proc"
)

// Place is a spot in a file: a line and a byte in it, both from 0. Len is the length of the name there.
type Place struct {
	File           string
	Line, Col, Len int
}

// Engine answers questions about the code in one folder, which must not change meanwhile.
type Engine struct {
	root string
	turn chan struct{} // as many as may read at the same time

	mu     sync.Mutex // one question at a time
	files  *token.FileSet
	views  map[setting]*view
	latest []*view    // the views, the latest last
	read   []*reading // the packages last asked about, the latest last
	goroot string     // where Go's own source is, once it has been needed
	near   bool       // no go.mod of it leads to another computer
	source []string   // the project's Go files, once they have been needed
}

// New is an engine for the project in root.
func New(root string) *Engine {
	return &Engine{root: root, turn: make(chan struct{}, runtime.GOMAXPROCS(0)), files: token.NewFileSet(), views: map[setting]*view{}}
}

// reading is a package read whole.
type reading struct {
	v     *view
	p     *pkg
	files []*ast.File
	info  *types.Info
}

// keep is how many packages stay read whole. Going back to one is then at once.
const keep = 6

func (e *Engine) reading(ctx context.Context, v *view, p *pkg) (*reading, error) {
	if i := slices.IndexFunc(e.read, func(r *reading) bool { return r.v == v && r.p == p }); i >= 0 {
		r := e.read[i]
		e.read = append(slices.Delete(e.read, i, i+1), r)
		return r, nil
	}
	if err := e.ready(ctx, v, p); err != nil {
		return nil, err
	}
	r := &reading{v: v, p: p, info: &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}, Implicits: map[ast.Node]types.Object{}}}
	var err error
	if _, r.files, err = e.check(v, p, r.info, func([]byte) bool { return true }); err != nil {
		return nil, err
	}
	if e.read = append(e.read, r); len(e.read) > keep {
		e.forget(e.read[0].files)
		e.read = slices.Delete(e.read, 0, 1)
	}
	return r, nil
}

func (e *Engine) forget(files []*ast.File) {
	for _, f := range files {
		e.files.RemoveFile(e.files.File(f.FileStart))
	}
}

// name is what stands at a place: a name in the code and what it stands for, or an imported path.
type name struct {
	*reading
	ident *ast.Ident
	what  types.Object
	path  string // the path of an import, when the place is in one
}

// ErrNothing is the answer where no name is.
var ErrNothing = errors.New("there is no name here")

func (e *Engine) at(ctx context.Context, at Place) (n name, err error) {
	v, p, err := e.find(ctx, at.File)
	if err != nil {
		return n, err
	}
	if n.reading, err = e.reading(ctx, v, p); err != nil {
		return n, err
	}
	for _, f := range n.files {
		tf := e.files.File(f.FileStart)
		if same(tf.Name()) != same(at.File) {
			continue
		}
		if at.Line < 0 || at.Line >= tf.LineCount() {
			return n, ErrNothing
		}
		pos := tf.LineStart(at.Line+1) + token.Pos(at.Col)
		for node := range ast.Preorder(f) {
			switch node := node.(type) {
			case *ast.Ident:
				if node.Pos() <= pos && pos <= node.End() && (n.ident == nil || pos < node.End()) {
					n.ident = node
				}
			case *ast.ImportSpec:
				if node.Path.Pos() <= pos && pos <= node.Path.End() {
					n.path = strings.Trim(node.Path.Value, "`\"")
					return n, nil
				}
			}
		}
		if n.ident == nil {
			return n, ErrNothing
		}
		if n.what = n.info.Uses[n.ident]; n.what == nil {
			n.what = n.info.Defs[n.ident]
		}
		if n.what == nil { // the x of "switch x := y.(type)" is one variable in each case
			for node, o := range n.info.Implicits {
				if _, ok := node.(*ast.CaseClause); ok && o.Pos() == n.ident.Pos() {
					n.what = o
				}
			}
		}
		if n.ident == f.Name {
			return n, ErrNothing
		}
		if n.what == nil {
			if gone := v.missing(p); gone.any() {
				return n, gone
			}
			return n, fmt.Errorf("can't tell what %s is", n.ident.Name)
		}
		return n, nil
	}
	return n, ErrNothing
}

// Definition is where the name at a place is declared. An imported package is at its package clause.
func (e *Engine) Definition(ctx context.Context, at Place) (Place, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, err := e.at(ctx, at)
	if err != nil {
		return Place{}, err
	}
	if im, ok := n.what.(*types.PkgName); ok {
		n.path = im.Imported().Path()
		for _, p := range n.v.imports(n.p) {
			if p.api == im.Imported() {
				n.path = p.ImportPath
			}
		}
	}
	if n.path != "" {
		return n.packagePlace()
	}
	if !n.what.Pos().IsValid() {
		return e.builtin(ctx, n)
	}
	return e.place(n.what.Pos(), len(n.what.Name())), nil
}

func (e *Engine) place(pos token.Pos, length int) Place {
	p := e.files.PositionFor(pos, false)
	return Place{File: p.Filename, Line: p.Line - 1, Col: p.Column - 1, Len: length}
}

// packagePlace is the file that tells most about an imported package: doc.go, or the one with the package's name.
func (n name) packagePlace() (Place, error) {
	path := n.path
	if to := n.p.ImportMap[path]; to != "" {
		path = to
	}
	p := n.v.packages[path]
	if p == nil || len(p.GoFiles) == 0 {
		gone := &Missing{}
		if gone.add(path, p); gone.any() {
			return Place{}, gone
		}
		return Place{}, errors.New("code in C can't be looked up")
	}
	best := 0
	for i, f := range p.GoFiles {
		if f == "doc.go" || f == filepath.Base(p.Dir)+".go" && p.GoFiles[best] != "doc.go" {
			best = i
		}
	}
	files := token.NewFileSet()
	f, err := parser.ParseFile(files, p.file(best), nil, parser.PackageClauseOnly)
	if err != nil {
		return Place{}, err
	}
	at := files.PositionFor(f.Name.Pos(), false)
	return Place{File: at.Filename, Line: at.Line - 1, Col: at.Column - 1, Len: len(f.Name.Name)}, nil
}

// builtin is the place of what is in Go itself, such as len and error. Go's source describes those in a file of its own.
func (e *Engine) builtin(ctx context.Context, n name) (Place, error) {
	none := fmt.Errorf("%s is a part of Go itself", n.what.Name())
	if e.goroot == "" {
		out, err := proc.Run(ctx, proc.Spec{Kind: proc.GoLookup, Dir: n.p.Dir, Path: "go", Args: []string{"env", "GOROOT"}})
		if err != nil {
			return Place{}, err
		}
		e.goroot = strings.TrimSpace(string(out))
	}
	dir := "builtin"
	if p := n.what.Pkg(); p == types.Unsafe {
		dir = "unsafe"
	}
	files := token.NewFileSet()
	f, err := parser.ParseFile(files, filepath.Join(e.goroot, "src", dir, dir+".go"), nil, 0)
	if err != nil {
		return Place{}, none
	}
	o := f.Scope.Lookup(n.what.Name()) //nolint:staticcheck // enough for one file with no imports
	if o == nil {
		return Place{}, none
	}
	at := files.PositionFor(o.Pos(), false)
	return Place{File: at.Filename, Line: at.Line - 1, Col: at.Column - 1, Len: len(o.Name)}, nil
}

// References are the places in the project where the name at a place is used, its declaration left out. For a method
// they include the calls through an interface, which may be meant for another type. Code that
// needs the missing packages may use it too, as may the files Unread, and neither are in the list.
func (e *Engine) References(ctx context.Context, at Place) (uses []Place, missing Missing, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, err := e.at(ctx, at)
	if err != nil {
		return nil, missing, err
	}
	if n.what == nil {
		return nil, missing, errors.New("usages of a whole package aren't listed")
	}
	if !n.what.Pos().IsValid() {
		return nil, missing, fmt.Errorf("%s is a part of Go itself", n.what.Name())
	}
	declared := e.place(n.what.Pos(), len(n.what.Name()))
	home := filepath.Dir(declared.File)
	local := !ast.IsExported(n.what.Name()) || n.what.Parent() != nil && n.what.Pkg() != nil && n.what.Parent() != n.what.Pkg().Scope()
	v := n.v
	// Asked from inside a dependency, the project's usages are of what was listed before.
	if e.inside(at.File) {
		if err := e.all(ctx, v, at.File); err != nil {
			return nil, missing, err
		}
	}
	look, missing := e.project(v, home)
	if local {
		look = slices.DeleteFunc(look, func(p *pkg) bool { return same(p.Dir) != same(home) })
	}
	word := []byte(n.what.Name())

	// Only packages with the word in them are read, and of those only the functions that have it.
	has := make([]bool, len(look))
	e.each(len(look), func(i int) {
		for j := range look[i].GoFiles {
			if b, err := os.ReadFile(look[i].file(j)); err == nil && bytes.Contains(b, word) {
				has[i] = true
				return
			}
		}
	})
	some := look[:0]
	for i, p := range look {
		if has[i] {
			some = append(some, p)
		}
	}
	if err := e.ready(ctx, v, some...); err != nil {
		return nil, missing, err
	}
	targets := map[Place]bool{declared: true}
	others, err := e.through(ctx, v, n, declared, some)
	if err != nil {
		return nil, missing, err
	}
	for _, p := range others {
		targets[p] = true
	}
	found := make([][]Place, len(some))
	e.each(len(some), func(i int) {
		if ctx.Err() != nil {
			return
		}
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
		_, files, _ := e.check(v, some[i], info, func(body []byte) bool { return bytes.Contains(body, word) })
		for id, o := range info.Uses {
			if id.Name != n.what.Name() || !o.Pos().IsValid() {
				continue
			}
			if targets[e.place(o.Pos(), len(id.Name))] {
				found[i] = append(found[i], e.place(id.Pos(), len(id.Name)))
			}
		}
		e.forget(files)
	})
	if within := n.what.Parent(); within == nil || within == n.what.Pkg().Scope() { // it isn't a function's own
		in := ""
		if local {
			in = home
		}
		missing.Unread = e.unread(v, word, in)
	}
	return inOrder(slices.Concat(found...)), missing, ctx.Err()
}

// unread are the Go files of the project that have a word in them and were not read: those for other systems, behind build
// tags, with C in them, or of another module. With in, only those in that folder.
func (e *Engine) unread(v *view, word []byte, in string) (out []string) {
	for _, f := range e.sources() {
		if len(v.byFile[same(f)]) > 0 || in != "" && same(filepath.Dir(f)) != same(in) {
			continue
		}
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, word) {
			out = append(out, f)
		}
	}
	return out
}

// sources are the project's Go files, as go build ./... would find them.
func (e *Engine) sources() []string {
	if e.source == nil {
		e.source = []string{}
		_ = filepath.WalkDir(e.root, func(at string, d fs.DirEntry, err error) error {
			name := d.Name()
			switch {
			case err != nil:
				return filepath.SkipDir
			case d.IsDir() && at != e.root && (name[0] == '.' || name[0] == '_' || name == "testdata" || name == "vendor" || name == "node_modules"):
				return filepath.SkipDir
			case d.Type().IsRegular() && strings.HasSuffix(name, ".go"):
				e.source = append(e.source, at)
			}
			return nil
		})
	}
	return e.source
}

// inOrder sorts places, and leaves out those that come twice.
func inOrder(all []Place) []Place {
	slices.SortFunc(all, func(a, b Place) int {
		return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	return slices.Compact(all)
}

// project is the packages of the project and the one in the folder home, each once, and those that aren't on this computer.
func (e *Engine) project(v *view, home string) (out []*pkg, missing Missing) {
	inTests := map[string]bool{} // packages whose copy made for tests holds all the plain one does
	for _, p := range v.packages {
		if p.ForTest == p.name() {
			inTests[p.name()] = true
		}
	}
	for _, p := range v.packages {
		switch {
		case p.Dir == "":
			missing.add(p.ImportPath, p)
		case !p.ours && !e.inside(p.Dir) && same(p.Dir) != same(home), strings.HasSuffix(p.ImportPath, ".test"),
			p.ForTest != "" && p.ForTest != strings.TrimSuffix(p.name(), "_test"), p.ForTest == "" && inTests[p.name()]:
		default:
			out = append(out, p)
		}
	}
	slices.Sort(missing.Packages)
	slices.Sort(missing.Lost)
	return out, missing
}

// each calls do for every number below n, many at a time.
func (e *Engine) each(n int, do func(int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			e.turn <- struct{}{}
			defer func() { <-e.turn }()
			do(i)
		})
	}
	wg.Wait()
}

// Hover is what the name at a place is, as Go code, and what its comment says.
func (e *Engine) Hover(ctx context.Context, at Place) (code, doc string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, err := e.at(ctx, at)
	if err != nil {
		return "", "", err
	}
	if n.what == nil {
		return "import " + `"` + n.path + `"`, "", nil
	}
	code = types.ObjectString(n.what, func(p *types.Package) string {
		if n.what.Pkg() != nil && p.Path() == n.what.Pkg().Path() {
			return ""
		}
		return p.Name()
	})
	if c, ok := n.what.(*types.Const); ok && c.Val().Kind() != constant.Unknown {
		code += " = " + c.Val().String()
	}
	if n.what.Pos().IsValid() {
		source, comment := declaration(e.place(n.what.Pos(), 0))
		if _, ok := n.what.(*types.TypeName); ok && source != "" {
			code = "type " + source // as it was written, with the comments on its fields
		}
		doc = comment
	}
	return code, doc, nil
}

// declaration is the comment of what is declared at a place and, for a type, its source.
func declaration(at Place) (source, doc string) {
	src, err := os.ReadFile(at.File)
	if err != nil {
		return "", ""
	}
	files := token.NewFileSet()
	f, _ := parser.ParseFile(files, at.File, src, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		return "", ""
	}
	tf := files.File(f.FileStart)
	if at.Line < 0 || at.Line >= tf.LineCount() {
		return "", ""
	}
	pos := tf.LineStart(at.Line+1) + token.Pos(at.Col)
	is := func(names ...*ast.Ident) bool {
		return slices.ContainsFunc(names, func(n *ast.Ident) bool { return n.Pos() == pos })
	}
	text := func(some ...*ast.CommentGroup) string {
		for _, c := range some {
			if t := c.Text(); t != "" {
				return strings.TrimSpace(t)
			}
		}
		return ""
	}
	var group *ast.CommentGroup
	for node := range ast.Preorder(f) {
		switch node := node.(type) {
		case *ast.FuncDecl:
			if is(node.Name) {
				return "", text(node.Doc)
			}
		case *ast.GenDecl:
			group = node.Doc
		case *ast.TypeSpec:
			if is(node.Name) {
				return string(src[tf.Offset(node.Pos()):tf.Offset(node.End())]), text(node.Doc, group, node.Comment)
			}
		case *ast.ValueSpec:
			if is(node.Names...) {
				return "", text(node.Doc, node.Comment, group)
			}
		case *ast.Field:
			if is(node.Names...) {
				return "", text(node.Doc, node.Comment)
			}
		}
	}
	return "", ""
}
