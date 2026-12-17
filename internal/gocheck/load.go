package gocheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/marrasen/granska/internal/proc"
)

// setting is what decides which files are in a package: the system, and tags beside it.
type setting struct{ system, tags string }

// view is the packages as they are with one setting. More are added as they are needed.
type view struct {
	setting
	packages map[string]*pkg
	byFile   map[string][]*pkg
	whole    map[string]bool // the modules, by folder, whose every package is here, tests included
}

// pkg is a package as `go list` describes it, and what has been read of it.
type pkg struct {
	ImportPath, Dir, ForTest string
	GoFiles, Imports         []string
	ImportMap                map[string]string
	DepOnly                  bool
	Error                    *struct{ Err string } // why it can't be found

	ours bool           // the project's own, not a dependency
	api  *types.Package // its declarations, without what is in its functions
}

func (p *pkg) file(i int) string {
	if filepath.IsAbs(p.GoFiles[i]) {
		return p.GoFiles[i]
	}
	return filepath.Join(p.Dir, p.GoFiles[i])
}

// name is the import path without the mark of a test's own copy, as in "a/b [a/b.test]".
func (p *pkg) name() string { n, _, _ := strings.Cut(p.ImportPath, " "); return n }

// same is a path in the one form it is compared in.
func same(file string) string {
	if proc.Windows {
		return strings.ToLower(filepath.Clean(file))
	}
	return filepath.Clean(file)
}

// leaves reports whether a go.mod or go.work names a folder on another computer. Windows would log in there with the user's
// name to look.
func leaves(text string) bool {
	far := func(p string) bool {
		p = strings.ReplaceAll(p, "/", `\`)
		return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `\??\`)
	}
	for line := range strings.Lines(text) {
		for rest := strings.TrimSpace(line); rest != "" && !strings.HasPrefix(rest, "//"); rest = strings.TrimSpace(rest) {
			if rest[0] == '"' || rest[0] == '`' {
				q, err := strconv.QuotedPrefix(rest)
				if s, _ := strconv.Unquote(q); far(s) || err != nil && far(rest[1:]) {
					return true
				}
				rest = rest[max(1, len(q)):]
				continue
			}
			n := strings.IndexAny(rest, " \t(),\"`")
			if n < 0 {
				n = len(rest)
			}
			if far(rest[:n]) {
				return true
			}
			rest = rest[max(1, n):]
		}
	}
	return false
}

// afar refuses a project whose go.mod sends Go to another computer.
func (e *Engine) afar() error {
	if e.near {
		return nil
	}
	var bad error
	_ = filepath.WalkDir(e.root, func(at string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if strings.EqualFold(d.Name(), "go.mod") || strings.EqualFold(d.Name(), "go.work") {
			if b, err := os.ReadFile(at); err == nil && leaves(string(b)) {
				bad = fmt.Errorf("%s names a folder on another computer, so Go isn't started", d.Name())
				return filepath.SkipAll
			}
		}
		return nil
	})
	e.near = bad == nil
	return bad
}

// list adds what `go list` says about some packages and all they import.
func (e *Engine) list(ctx context.Context, v *view, dir string, tests bool, what string) error {
	if err := e.afar(); err != nil {
		return err
	}
	args := []string{"list", "-e", "-deps", "-json=ImportPath,Dir,ForTest,GoFiles,Imports,ImportMap,DepOnly,Error", "-tags=" + v.tags}
	if tests {
		args = append(args, "-test")
	}
	out, err := proc.Run(ctx, proc.Spec{Kind: proc.GoLookup, Dir: dir, Path: "go", Args: append(args, what), Env: []string{"GOOS=" + v.system}})
	if err != nil && len(out) == 0 {
		return err
	}
	for d := json.NewDecoder(bytes.NewReader(out)); ; {
		p := &pkg{}
		if err := d.Decode(p); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("reading what go list says: %w", err)
		}
		if old := v.packages[p.ImportPath]; old != nil {
			old.ours = old.ours || !p.DepOnly
			continue
		}
		p.ours = !p.DepOnly
		v.packages[p.ImportPath] = p
		if strings.HasSuffix(p.ImportPath, ".test") {
			continue // the program that go makes to run the tests
		}
		for i := range p.GoFiles {
			f := same(p.file(i))
			v.byFile[f] = append(v.byFile[f], p)
		}
	}
}

// find is the package a file is in, and the view it is in there. A file for another system, or behind a build tag, gets
// a view where it counts.
func (e *Engine) find(ctx context.Context, file string) (*view, *pkg, error) {
	tried := map[setting]bool{}
	for _, s := range append([]setting{{system: runtime.GOOS}}, settings(file)...) {
		if tried[s] {
			continue
		}
		tried[s] = true
		v := e.views[s]
		if v == nil {
			v = &view{setting: s, packages: map[string]*pkg{}, byFile: map[string][]*pkg{}, whole: map[string]bool{}}
			e.views[s] = v
			e.latest = append(e.latest, v)
		}
		if len(v.byFile[same(file)]) == 0 && e.inside(file) {
			if err := e.list(ctx, v, filepath.Dir(file), strings.HasSuffix(file, "_test.go"), "."); err != nil {
				return nil, nil, err
			}
		}
		if in := v.byFile[same(file)]; len(in) > 0 {
			e.use(v)
			return v, plain(in), nil
		}
	}
	return nil, nil, fmt.Errorf("%s is in no Go package that can be read here", filepath.Base(file))
}

// plain is the one of some packages with the same file that isn't a copy made for a test, if there is one.
func plain(some []*pkg) *pkg {
	return slices.MinFunc(some, func(a, b *pkg) int { return strings.Compare(a.ForTest, b.ForTest) })
}

// use marks v as the latest. Only two are kept, the usual one and that: each holds everything its packages import.
func (e *Engine) use(v *view) {
	e.latest = append(slices.DeleteFunc(e.latest, func(o *view) bool { return o == v }), v)
	for i := 0; len(e.latest) > 2 && i < len(e.latest)-1; {
		old := e.latest[i]
		if old.setting == (setting{system: runtime.GOOS}) {
			i++
			continue
		}
		e.latest = slices.Delete(e.latest, i, i+1)
		delete(e.views, old.setting)
		e.read = slices.DeleteFunc(e.read, func(r *reading) bool { return r.v == old })
	}
}

// all adds every package of the module that file is in, or of all the modules its go.work names.
func (e *Engine) all(ctx context.Context, v *view, file string) error {
	dir := filepath.Dir(file)
	for at := dir; e.inside(at); at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, "go.mod")); err == nil {
			dir = at
			break
		}
	}
	if v.whole[dir] {
		return nil
	}
	if err := e.list(ctx, v, dir, true, "work"); err != nil {
		return err
	}
	v.whole[dir] = true
	return nil
}

// Missing is the answer where code needs packages that aren't on this computer. A download may bring Packages. Lost are
// those that Go knows no place to get, such as generated code that isn't checked in. Unread are the project's files that
// hold the name asked about and were not read, as they are for another system or of another module.
type Missing struct{ Packages, Lost, Unread []string }

func (m *Missing) Error() string {
	return "can't find " + strings.Join(slices.Concat(m.Packages, m.Lost), ", ")
}

func (m *Missing) any() bool { return len(m.Packages)+len(m.Lost) > 0 }

// add notes a package that isn't here, where p is what go list says of it, or nil.
func (m *Missing) add(path string, p *pkg) {
	switch {
	case path == "C":
	case p != nil && p.Error != nil && strings.Contains(p.Error.Err, "GOPROXY=off"): // it would have asked a server
		m.Packages = append(m.Packages, path)
	default:
		m.Lost = append(m.Lost, path)
	}
}

// missing are the packages that aren't on this computer among all that p imports.
func (v *view) missing(p *pkg) *Missing {
	out := &Missing{}
	seen := map[*pkg]bool{}
	var walk func(*pkg)
	walk = func(p *pkg) {
		if seen[p] {
			return
		}
		if seen[p] = true; p.Dir == "" {
			out.add(p.ImportPath, p)
		}
		for _, q := range v.imports(p) {
			walk(q)
		}
	}
	walk(p)
	return out
}

func (e *Engine) inside(file string) bool {
	rel, err := filepath.Rel(e.root, file)
	return err == nil && filepath.IsLocal(rel)
}

// settings are those under which a file counts, the likeliest first.
func settings(file string) (out []setting) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var tags []string
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, "package ") {
			break
		}
		if x, err := constraint.Parse(strings.TrimSpace(line)); err == nil {
			x.Eval(func(tag string) bool { tags = append(tags, tag); return true })
		}
	}
	for _, with := range [][]string{nil, tags} {
		for _, system := range []string{"linux", "windows", "darwin"} {
			c := build.Default
			c.GOOS, c.CgoEnabled, c.BuildTags = system, false, with
			if ok, _ := c.MatchFile(filepath.Dir(file), filepath.Base(file)); ok {
				out = append(out, setting{system, strings.Join(with, ",")})
			}
		}
	}
	return out
}

// imports are the packages p imports that are known here.
func (v *view) imports(p *pkg) (out []*pkg) {
	for _, i := range p.Imports {
		if to := p.ImportMap[i]; to != "" {
			i = to
		}
		if q := v.packages[i]; q != nil {
			out = append(out, q)
		}
	}
	return out
}

// Import is an import as p's code writes it.
func (v *view) importer(p *pkg) importer {
	return func(path string) (*types.Package, error) {
		if to := p.ImportMap[path]; to != "" {
			path = to
		}
		if path == "unsafe" {
			return types.Unsafe, nil
		}
		if q := v.packages[path]; q != nil && q.api != nil {
			return q.api, nil
		}
		return nil, fmt.Errorf("%s isn't here", path)
	}
}

type importer func(string) (*types.Package, error)

func (f importer) Import(path string) (*types.Package, error) { return f(path) }

// ready reads the declarations of everything that some packages import, many at a time and each after its own imports.
func (e *Engine) ready(ctx context.Context, v *view, some ...*pkg) error {
	done := map[*pkg]chan struct{}{} // nil while a package's imports are being walked, so a circle of imports is cut
	var wg sync.WaitGroup
	var walk func(*pkg) []chan struct{}
	walk = func(p *pkg) (wait []chan struct{}) {
		for _, q := range v.imports(p) {
			if q.api != nil || q.ImportPath == "unsafe" {
				continue
			}
			if _, seen := done[q]; !seen {
				done[q] = nil
				first := walk(q)
				ch := make(chan struct{})
				done[q] = ch
				wg.Go(func() {
					defer close(ch)
					for _, c := range first {
						<-c
					}
					e.turn <- struct{}{}
					defer func() { <-e.turn }()
					if ctx.Err() == nil {
						q.api, _, _ = e.check(v, q, nil, func([]byte) bool { return false })
					}
				})
			}
			if ch := done[q]; ch != nil {
				wait = append(wait, ch)
			}
		}
		return wait
	}
	for _, p := range some {
		walk(p)
	}
	wg.Wait()
	return ctx.Err()
}

// check reads a package's files and works out its types. The functions whose text body says no to are left empty. Code
// that doesn't compile gives as much as can be had. With info nil the files' trees aren't kept.
func (e *Engine) check(v *view, p *pkg, info *types.Info, body func([]byte) bool) (out *types.Package, files []*ast.File, err error) {
	defer func() {
		if r := recover(); r != nil { // strange code can be too much for go/types, and must not end the engine
			out, err = types.NewPackage(p.name(), filepath.Base(p.Dir)), fmt.Errorf("reading %s: %v", p.ImportPath, r)
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	mode := parser.SkipObjectResolution
	for i := range p.GoFiles {
		src, err := os.ReadFile(p.file(i))
		if err != nil {
			continue
		}
		empty(src, body)
		if f, _ := parser.ParseFile(e.files, p.file(i), src, mode); f != nil {
			files = append(files, f)
		}
	}
	c := types.Config{FakeImportC: true, Error: func(error) {}, Importer: v.importer(p), IgnoreFuncBodies: info == nil}
	out, _ = c.Check(p.name(), e.files, files, info)
	if info == nil {
		files = nil
	}
	return out, files, nil
}

// empty blanks the bodies of the functions in src that keep says no to, so that they needn't be parsed. Every position
// stays as it was. It knows of Go only what starts a function, and what can hide a brace.
func empty(src []byte, keep func([]byte) bool) {
	line := func(i int) int { // the start of the next line that isn't inside a text or a comment
		for i < len(src) && src[i] != '\n' {
			i = next(src, i)
		}
		return i + 1
	}
	for at := 0; at < len(src); {
		// gofmt starts a declaration at the line's start, and what isn't found costs time only.
		if !bytes.HasPrefix(src[at:], []byte("func ")) {
			at = line(at)
			continue
		}
		open := -1
		for i, depth := at, 0; i < len(src) && open < 0; i = next(src, i) {
			switch src[i] {
			case '(', '[':
				depth++
			case ')', ']', '}':
				depth--
			case '{':
				if depth == 0 && !typeBrace(src[at:i]) {
					open = i
				}
				depth++
			case '\n':
				if depth == 0 { // a function without a body
					open = len(src)
				}
			}
		}
		if open < 0 || open == len(src) {
			at = line(at)
			continue
		}
		depth, end := 0, open
		for ; end < len(src); end = next(src, end) {
			if src[end] == '{' {
				depth++
			} else if src[end] == '}' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if depth == 0 && !keep(src[open:end]) {
			for i := open + 1; i < end; i++ {
				if src[i] != '\n' {
					src[i] = ' '
				}
			}
		}
		at = line(end)
	}
}

// typeBrace reports whether the brace after text begins a type, as in "func f() struct{ a int } {".
func typeBrace(text []byte) bool {
	text = bytes.TrimRight(text, " \t")
	return bytes.HasSuffix(text, []byte("struct")) || bytes.HasSuffix(text, []byte("interface"))
}

// next is the place after the byte, the text in quotes or the comment at i.
func next(src []byte, i int) int {
	switch c := src[i]; {
	case c == '`':
		if n := bytes.IndexByte(src[i+1:], '`'); n >= 0 {
			return i + n + 2
		}
		return len(src)
	case c == '"' || c == '\'':
		for j := i + 1; j < len(src) && src[j] != '\n'; j++ {
			switch src[j] {
			case '\\':
				j++
			case c:
				return j + 1
			}
		}
	case c == '/' && i+1 < len(src) && src[i+1] == '/':
		if n := bytes.IndexByte(src[i:], '\n'); n >= 0 {
			return i + n
		}
		return len(src)
	case c == '/' && i+1 < len(src) && src[i+1] == '*':
		if n := bytes.Index(src[i+2:], []byte("*/")); n >= 0 {
			return i + n + 4
		}
		return len(src)
	}
	return i + 1
}
