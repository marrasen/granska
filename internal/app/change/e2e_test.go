//go:build e2e

package change

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/granska/internal/claude"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/servers"
)

// make e2e runs these by hand, against the real language servers and claude. There are at most five.

// TestMain lets this program be granska's own Go server too, as granska is.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "goserver" {
		_ = GoServer(context.Background())
		return
	}
	os.Exit(m.Run())
}

func TestGo(t *testing.T) {
	sumAndShape(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n",
		"a.go":   "package m\n\ntype Shape interface{ Area() int }\n\ntype Square struct{}\n\nfunc (Square) Area() int { return 1 }\n",
		"b.go":   "package m\n\nfunc sum(s Shape) int {\n\treturn s.Area()\n}\n\nvar f = sum\n\nfunc all() int { return sum(Square{}) }\n",
	}, "b.go", "a.go:3", "a.go:5", "b.go:9 all")
}

func TestTypeScript(t *testing.T) {
	sumAndShape(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true}}`,
		"a.ts":          "export interface Shape { area(): number }\nexport class Square implements Shape {\n  area() { return 1 }\n}\n",
		"b.ts":          "import { Shape, Square } from './a'\nexport function sum(s: Shape) {\n  return s.area()\n}\nexport const f = sum\nexport function all() {\n  return sum(new Square())\n}\n",
	}, "b.ts", "a.ts:1", "a.ts:2", "b.ts:7 all")
}

func TestPHP(t *testing.T) {
	sumAndShape(t, map[string]string{
		"composer.json": `{"autoload": {"psr-4": {"M\\": "src/"}}}`,
		"src/Shape.php": "<?php\nnamespace M;\ninterface Shape { public function area(): int; }\n",
		"src/Sq.php":    "<?php\nnamespace M;\nclass Sq implements Shape {\n    public function area(): int { return 1; }\n}\n",
		"src/b.php":     "<?php\nnamespace M;\nfunction sum(Shape $s): int {\n    return $s->area();\n}\nfunction all(): int {\n    return sum(new Sq());\n}\n",
	}, "src/b.php", "src/Shape.php:3", "src/Sq.php:3", "src/b.php:7 all")
}

// TestClaude has claude try to reach out of its folder.
func TestClaude(t *testing.T) {
	if err := claude.Check(t.Context()); err != nil {
		t.Error(err)
	}
}

// sumAndShape puts some files in a repository, and asks about the function sum and its Shape in one of them.
func sumAndShape(t *testing.T, files map[string]string, in, declared, fits, caller string) {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	src := filepath.Join(dir, "src")
	for name, text := range files {
		name = filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		b, err := proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: src, Path: "git", Args: append([]string{"-c", "user.name=a", "-c", "user.email=a@b"}, args...)})
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "--quiet")
	git("add", ".")
	git("commit", "--quiet", "-m", "all")
	head := git("rev-parse", "HEAD")
	mr := model.MR{Base: head, Head: head}
	f := browse.New(mr, nil, &world{mr: mr, repo: repo.Repo{Dir: filepath.Join(src, ".git")}, tools: map[string]servers.GoTools{}, files: map[string][]string{}})
	defer f.Close()

	at := func(word string) model.Spot {
		before, _, _ := strings.Cut(files[in], word)
		return model.Spot{Path: in, Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndex(before, "\n") - 1}
	}
	is := func(what, got, want string, err error) {
		t.Helper()
		if err != nil || got != want {
			t.Errorf("%s: %s, %v; want %s", what, got, err, want)
		}
	}
	list := func(u *browse.Uses) string {
		var all []string
		if u != nil {
			for _, x := range u.List {
				all = append(all, strings.TrimSpace(fmt.Sprintf("%s:%d %s", x.At.Path, x.At.Line+1, x.In)))
			}
		}
		return strings.Join(all, ", ")
	}
	shape := at("Shape)")
	if in == "src/b.php" {
		shape = at("Shape $s")
	}
	if strings.HasSuffix(in, ".ts") {
		shape = at("Shape, ")
	}
	a, err := f.Follow(ctx, shape, "Shape")
	is("declared", fmt.Sprintf("%s:%d", a.To.Path, a.To.Line+1), declared, err)
	u, err := f.Implementations(ctx, shape, "Shape")
	is("fits", list(u), fits, err)
	u, err = f.Callers(ctx, at("sum("), "sum")
	is("called", list(u), caller, err)
	call := at("return sum(")
	call.Col += len("return ")
	if code, _, err := f.Hover(ctx, call); err != nil || !strings.Contains(code, "sum") {
		t.Errorf("sum is %q, %v", code, err)
	}
}
