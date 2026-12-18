package filelink

import (
	"fmt"
	"testing"
)

func TestFind(t *testing.T) {
	files := []string{"a/main.go", "b/main.go", "ui/App.tsx", "Makefile", "ui/[id].tsx"}
	for words, want := range map[string]string{"a/main.go:12": "a/main.go", "main.go:3": "", "App.tsx:7-9": "ui/App.tsx", "./Makefile": "Makefile",
		`ui\App.tsx#L7-L9`: "ui/App.tsx", "/tmp/x/head/ui/App.tsx:7:2": "ui/App.tsx", "main": "", "fmt.Println": "", "ui/[id].tsx:7": "ui/[id].tsx"} {
		at, ok := Find(files, words)
		if at.Path != want || ok != (want != "") {
			t.Errorf("%s: %+v", words, at)
		}
		if ok && want[:2] == "ui" && at.Line != 6 {
			t.Errorf("%s: line %d", words, at.Line)
		}
	}
}

func TestFollow(t *testing.T) {
	files := []string{"README.md", "docs/README.md", "docs/a b.md", "docs/setup.md", "main.go"}
	for link, want := range map[string]string{"setup.md": "docs/setup.md:0#", "./setup.md#first-steps": "docs/setup.md:0#first-steps", "../main.go#L12-L15": "main.go:11#",
		"/main.go": "main.go:0#", "a%20b.md?plain=1": "docs/a b.md:0#", "#usage": "docs/guide.md:0#usage", "..": "README.md:0#", "/docs/": "docs/README.md:0#",
		"../../etc/passwd": "", "gone.md": "", "https://example.com/main.go": "", "//example.com/main.go": "", "file:///main.go": "", "%zz": ""} {
		at, heading, ok := Follow(append(files, "docs/guide.md"), "docs/guide.md", link)
		got := ""
		if ok {
			got = fmt.Sprintf("%s:%d#%s", at.Path, at.Line, heading)
		}
		if got != want {
			t.Errorf("%s leads to %q, want %q", link, got, want)
		}
	}
}
