package browse

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/marrasen/granska/internal/model"
)

// world has two files, and a server that always gives the same answers.
type world struct{ dir string }

func (w world) Checkout(context.Context, string, bool) (string, error)    { return w.dir, nil }
func (w world) Start(context.Context, string, string) (Server, error)     { return w, nil }
func (w world) Fetch(context.Context, string, string, func(string)) error { return nil }
func (w world) Read(string) ([]byte, error)                               { return nil, nil }
func (w world) Files(context.Context, string) ([]string, error)           { return nil, nil }
func (w world) Hover(context.Context, model.Point) (string, error)        { return "", nil }
func (w world) Gone() bool                                                { return false }
func (w world) Stop()                                                     {}
func (w world) at(file string, line, col int) model.Point {
	return model.Point{File: filepath.Join(w.dir, file), Line: line, Col: col, Len: 2}
}
func (w world) Definition(context.Context, model.Point) ([]model.Point, error) {
	return []model.Point{w.at("a.go", 0, 5)}, nil
}
func (w world) Usages(context.Context, model.Point) ([]model.Point, Missing, error) {
	return []model.Point{w.at("b.go", 0, 2), w.at("b.go", 1, 5)}, Missing{}, nil
}
func (w world) Texts(_ context.Context, _ string, files []string) (out [][]byte, err error) {
	for _, f := range files {
		out = append(out, []byte(map[string]string{"a.go": "func Hi() {}\n", "b.go": "  Hi()\n/*å*/Hi()\n"}[f]))
	}
	return out, nil
}

// A name leads to its declaration, and the declaration to where it is used, with columns in bytes.
func TestThereAndBack(t *testing.T) {
	ctx := context.Background()
	f := New(model.MR{}, nil, world{t.TempDir()})
	to, uses, err := f.Follow(ctx, model.Spot{Path: "b.go", Col: 2}, "Hi")
	if err != nil || uses != nil || to != (model.Spot{Path: "a.go", Col: 5, Len: 2}) {
		t.Fatalf("followed to %+v, %+v, %v", to, uses, err)
	}
	if _, uses, err = f.Follow(ctx, to, "Hi"); err != nil || uses == nil || len(uses.List) != 2 {
		t.Fatalf("a click on the declaration gave %+v, %v", uses, err)
	}
	if at := uses.List[1].At; at != (model.Spot{Path: "b.go", Line: 1, Col: 6, Len: 2}) {
		t.Errorf("the second usage is at %+v", at)
	}
}
