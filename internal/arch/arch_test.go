// Package arch holds the repository's rules that a machine can check. Read CLAUDE.md for why.
package arch

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	module   = "github.com/marrasen/granska"
	gunim    = "github.com/marrasen/gunim"
	maxLines = 3000 // of code in one package, tests not counted
	maxRatio = 0.5  // lines of test for each line of code, over the whole repository
)

// pure packages touch no files, network or programs, so most others may import them.
var pure = []string{"diff", "mark", "reference", "filelink", "logo"}

// allowed says what each folder under internal may import of ours besides itself. The longest prefix wins. Any
// package may import model. "gunim" stands for the GUI library. PLAN.md, section 8, has the same table in words.
var allowed = map[string][]string{
	"":          append([]string{"proc"}, pure...), // a part
	"model":     {},
	"diff":      {},
	"mark":      {},
	"reference": {},
	"filelink":  {},
	"logo":      {},
	"codeview":  {"gunim"},
	"tsx":       {"gunim"},
	"flow/":     pure,
	"ui/":       append([]string{"codeview", "tsx", "ui/kit", "gunim", "flow/"}, pure...),
	"ui/kit":    {"gunim"},
	"ui/shell":  {"ui/", "gunim"},
	"app":       {"*"},
	"probe":     {"*"},
}

// execIn are the packages that may start programs: proc for the app, tools for work on the repository.
var execIn = []string{"proc", "tools/"}

func TestImportsAndSizes(t *testing.T) {
	var code, tests int
	perPkg := map[string]int{}
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".go" {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		pkg, _ := filepath.Rel("..", filepath.Dir(path))
		pkg = filepath.ToSlash(pkg)
		n := bytes.Count(src, []byte("\n"))
		if strings.HasSuffix(path, "_test.go") {
			tests += n
		} else {
			code += n
			perPkg[pkg] += n
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			if !may(pkg, p) {
				t.Errorf("%s may not import %s; see the table in arch_test.go", path, p)
			}
			if p == "os/exec" && !has(execIn, pkg) {
				t.Errorf("%s imports os/exec; only internal/proc starts programs", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for p, n := range perPkg {
		if n > maxLines {
			t.Errorf("internal/%s has %d lines of code, over %d: split it", p, n, maxLines)
		}
	}
	if code > 5000 && float64(tests) > maxRatio*float64(code) {
		t.Errorf("%d lines of test for %d of code, over %.1f: delete or merge tests of little worth", tests, code, maxRatio)
	}
}

func may(pkg, imp string) bool {
	var to string
	switch {
	case strings.HasPrefix(imp, gunim):
		to = "gunim"
	case strings.HasPrefix(imp, module+"/internal/"):
		to = strings.TrimPrefix(imp, module+"/internal/")
	default:
		return true
	}
	rule, best := allowed[""], 0
	for k, v := range allowed {
		if len(k) > best && strings.HasPrefix(pkg, k) {
			rule, best = v, len(k)
		}
	}
	if screen, ok := strings.CutPrefix(pkg, "ui/"); ok && strings.HasPrefix(to, "flow/") {
		if screen == "code" {
			screen = "browse"
		}
		return to == "flow/"+screen
	}
	return to == "model" || to == pkg || has(rule, to)
}

// has reports whether list holds name, a folder it is in, or "*" for anything.
func has(list []string, name string) bool {
	for _, a := range list {
		if a == name || a == "*" || strings.HasSuffix(a, "/") && strings.HasPrefix(name, a) {
			return true
		}
	}
	return false
}
