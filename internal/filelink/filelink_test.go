package filelink

import "testing"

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
