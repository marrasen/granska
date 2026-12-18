package browse

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/granska/internal/model"
)

// world has some files, and a server for Go that always gives the same answers. The server for TypeScript isn't here.
type world struct{ dir string }

var files = map[string]string{
	"a.go": "func Hi() {}\n", "b.go": "  Hi()\n/*å*/Hi()\n",
	"src/app.tsx":          "import {\n  Button as B,\n} from \"parts/Button\"\n<B/>\nopen()",
	"src/parts/Button.tsx": "//\nexport function Button() {}\n", "old/parts/Button.tsx": "function open() {}",
	"b_windows.go": "Hi(Hi, This)",
	"src/open.ts":  "function open() {}", "other.go": "func open() {}",
}

func (w world) Engine(dir, file string) Engine {
	return Engine{map[string]string{".go": "go", ".ts": "ts", ".tsx": "ts"}[filepath.Ext(file)], dir}
}
func (w world) Start(_ context.Context, _ string, e Engine, _ string) (Server, error) {
	if e.Language != "go" {
		return nil, &Absent{Language: e.Language}
	}
	return w, nil
}
func (w world) Checkout(context.Context, string, bool) (string, error)     { return w.dir, nil }
func (w world) Install(context.Context, string, func(string)) error        { return nil }
func (w world) Fetch(context.Context, string, string, func(string)) error  { return nil }
func (w world) Lend(context.Context, string) error                         { return nil }
func (w world) Lent() bool                                                 { return false }
func (w world) Read(string) ([]byte, error)                                { return nil, nil }
func (w world) Blame(context.Context, string, string) (model.Blame, error) { return model.Blame{}, nil }
func (w world) History(context.Context, string, string) ([]model.Commit, error) {
	return nil, nil
}
func (w world) Files(context.Context, string) ([]string, error) {
	return slices.Sorted(maps.Keys(files)), nil
}
func (w world) Symbols(context.Context, string) ([]model.Symbol, error) {
	return []model.Symbol{{Name: "open", Path: "old/parts/Button.tsx", Col: 9}, {Name: "open", Path: "other.go", Col: 5}, {Name: "Button", Path: "src/parts/Button.tsx", Line: 1, Col: 16}, {Name: "open", Path: "src/open.ts", Col: 9}}, nil
}
func (w world) Search(context.Context, string, string, int) ([]model.Match, bool, error) {
	return nil, false, nil
}
func (w world) Hover(context.Context, model.Point) (string, error) { return "", nil }
func (w world) Gone() bool                                         { return false }
func (w world) Stop()                                              {}
func (w world) at(file string, line, col int) model.Point {
	return model.Point{File: filepath.Join(w.dir, file), Line: line, Col: col, Len: 2}
}
func (w world) Definition(context.Context, model.Point) ([]model.Point, error) {
	return []model.Point{w.at("a.go", 0, 5)}, nil
}
func (w world) Usages(context.Context, model.Point) ([]model.Point, Missing, error) {
	return []model.Point{w.at("b.go", 0, 2), w.at("b.go", 1, 5)}, Missing{Unread: []string{filepath.Join(w.dir, "b_windows.go")}}, nil
}
func (w world) Implementations(context.Context, model.Point) ([]model.Point, Missing, error) {
	return nil, Missing{}, nil
}
func (w world) Texts(_ context.Context, _ string, names []string) (out [][]byte, err error) {
	for _, f := range names {
		out = append(out, []byte(files[f]))
	}
	return out, nil
}

// A name leads to its declaration, and the declaration to where it is used, with columns in bytes. What the server hasn't
// read is looked through for the name.
func TestThereAndBack(t *testing.T) {
	ctx := context.Background()
	f := New(model.MR{}, nil, world{t.TempDir()})
	to, err := f.Follow(ctx, model.Spot{Path: "b.go", Col: 2}, "Hi")
	if err != nil || to.Uses != nil || to.To != (model.Spot{Path: "a.go", Col: 5, Len: 2}) {
		t.Fatalf("followed to %+v, %v", to, err)
	}
	if to, err = f.Follow(ctx, to.To, "Hi"); err != nil || to.Uses == nil || len(to.Uses.List) != 4 || to.Uses.Guessed != 2 {
		t.Fatalf("a click on the declaration gave %+v, %v", to, err)
	}
	if at := to.Uses.List[1].At; at != (model.Spot{Path: "b.go", Line: 1, Col: 6, Len: 2}) {
		t.Errorf("the second usage is at %+v", at)
	}
}

// Without a server a name gives a guess, which is said to be one: through the import that brings it, under the name it has
// there, or all that is called so in files of the language, the nearest first.
func TestByName(t *testing.T) {
	ctx := context.Background()
	f := New(model.MR{}, nil, world{t.TempDir()})
	a, err := f.Follow(ctx, model.Spot{Path: "src/app.tsx", Line: 1, Col: 12}, "B")
	if err != nil || !a.ByName || a.Why == nil || a.To != (model.Spot{Path: "src/parts/Button.tsx", Line: 1, Col: 16, Len: 6}) {
		t.Errorf("the import led to %+v, %v", a, err)
	}
	a, err = f.Follow(ctx, model.Spot{Path: "src/app.tsx", Line: 4}, "open")
	if err != nil || !a.ByName || a.Uses == nil || len(a.Uses.List) != 2 || a.Uses.List[0].At.Path != "src/open.ts" {
		t.Errorf("the name led to %+v, %v", a, err)
	}
}

// What stands right after an import isn't one, and a name that is first a part of another is still found.
func TestLines(t *testing.T) {
	text := "import {\n  a as b, // don't\n} from 'x'\nexport const c = {\n  d,\n}"
	for at, want := range []bool{true, true, true, false, false, false} {
		if got := imports(text, at); got != want {
			t.Errorf("line %d is in an import: %v", at+1, got)
		}
	}
	if at := word("userID, ID2, xID, ID", "ID", 4); at != 18 {
		t.Errorf("the name is at %d", at)
	}
}
