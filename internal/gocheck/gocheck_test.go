package gocheck

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The code asked about. A name to ask at stands between « and ».
var code = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.27\n",
	"c/c.go": "package c\n\nimport _ \"example.com/m/generated\"\n",
	"a/a.go": `package a

import "unsafe"

// Box holds things.
type Box struct {
	N int // how many
}

type Filler interface{ Fill(n int) }

// Fill puts things in.
func (b *Box) Fill(n int) { b.N += n; text := "}"; _ = text }

func Brace() struct{ A int } { return struct{ A int }{1} }

const Size = unsafe.Sizeof(0)

func asm()
`,
	"b/b.go": `package b

import "example.com/m/a"

func use(f a.«Filler», v any) int {
	b := a.Box{N: 1}
	b.«Fill»(2)
	f.Fill(3)
	switch x := v.(type) {
	case a.«Box»:
		return «x».N + a.Brace().«A»
	}
	return «len»("") + «missing».Thing
}
`,
	"b/b_test.go":    "package b\n\nimport \"example.com/m/«a»\"\n\nfunc helper(b *a.Box) { b.Fill(4) }\n",
	"b/b_windows.go": "package b\n\nfunc other() { _ = «use»; plan9() }\n",
	"b/mock_test.go": "package b\n\ntype mock[T any] struct{}\n\nfunc (mock[T]) Fill(int) {}\n",
	"b/b_js.go":      "package b\n\nfunc js(f interface{ Fill(int) }) { f.Fill(1) }\n",
	"b/b_plan9.go":   "package b\n\nfunc plan9() {}\n",
}

// TestAnswers asks about each marked name. It runs the real go list, which fetches nothing.
func TestAnswers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	asked := map[string]Place{}
	for name, text := range code {
		file := filepath.Join(root, filepath.FromSlash(name))
		for i, line := range strings.Split(text, "\n") {
			for before := 0; ; {
				at := strings.Index(line[before:], "«")
				if at < 0 {
					break
				}
				at += before
				word, _, _ := strings.Cut(line[at+len("«"):], "»")
				clean := strings.NewReplacer("«", "", "»", "")
				asked[word] = Place{File: file, Line: i, Col: len(clean.Replace(line[:at]))}
				before = at + len("«")
			}
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(strings.NewReplacer("«", "", "»", "").Replace(text)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := New(root)
	short := func(p Place) string {
		file, err := filepath.Rel(root, p.File)
		if err != nil || !filepath.IsLocal(file) {
			return filepath.Base(p.File)
		}
		return fmt.Sprintf("%s:%d", filepath.ToSlash(file), p.Line+1)
	}
	for word, want := range map[string]string{
		"Fill": "a/a.go:13", "x": "b/b.go:9", "A": "a/a.go:15", "len": "builtin.go", "a": "a/a.go:1", "use": "b/b.go:5",
	} {
		if p, err := e.Definition(t.Context(), asked[word]); err != nil || short(p) != want {
			t.Errorf("%s is declared at %s, %v; want %s", word, short(p), err, want)
		}
	}
	if _, err := e.Definition(t.Context(), asked["missing"]); err == nil {
		t.Error("a name that isn't declared was found")
	}
	uses, missing, err := e.References(t.Context(), asked["Fill"])
	got := make([]string, len(uses))
	for i, p := range uses {
		got[i] = short(p)
	}
	if want := "b/b.go:7 b/b.go:8 b/b_test.go:5"; err != nil || strings.Join(got, " ") != want {
		t.Errorf("Fill is used at %v, %v; want %s", got, err, want)
	}
	if got := fmt.Sprint(missing); got != "{[] [example.com/m/generated] ["+filepath.Join(root, "b", "b_js.go")+"]}" {
		t.Errorf("what wasn't read is %s", got)
	}
	for word, want := range map[string]string{"Filler": "[a/a.go:6 b/mock_test.go:3]", "Box": "[a/a.go:10]", "Fill": "[a/a.go:10]"} {
		fits, _, err := e.Implementations(t.Context(), asked[word])
		var got []string
		for _, p := range fits {
			got = append(got, short(p))
		}
		if err != nil || fmt.Sprint(got) != want {
			t.Errorf("%s fits %v, %v; want %s", word, got, err, want)
		}
	}
	is, doc, err := e.Hover(t.Context(), asked["Fill"])
	if want := "func (*Box).Fill(n int)"; err != nil || is != want || doc != "Fill puts things in." {
		t.Errorf("Fill is %q, %q, %v; want %q", is, doc, err, want)
	}
}

// Windows would log in to another computer that the code under review names.
func TestLeaves(t *testing.T) {
	for line, want := range map[string]bool{"replace x => ../y // \\\\host\\a": false, "require a.b/c v1.0.0//indirect": false, `replace x => \\host\share`: true,
		`replace x => "\x2f\x2fhost/share"`: true, "replace x => `//host/share`": true, `use (/\host\share)`: true, `use "\\??\\UNC\\host\\share"`: true} {
		if got := leaves("module m\n" + line + "\n"); got != want {
			t.Errorf("%s leaves this computer: %v", line, got)
		}
	}
}
