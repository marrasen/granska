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

// Back leads to where the reader left each place, past the usages looked through, and at last out to the change.
func TestThereAndBack(t *testing.T) {
	ctx := context.Background()
	f := New(model.MR{}, nil, world{t.TempDir()})
	change := model.Spot{Path: "b.go", Col: 2}
	s, err := f.Follow(ctx, change, "Hi")
	if err != nil || s.At != (model.Spot{Path: "a.go", Col: 5, Len: 2}) {
		t.Fatalf("followed to %+v, %v", s.At, err)
	}
	if s, err = f.Follow(ctx, s.At, "Hi"); err != nil || s.Uses == nil || len(s.Trail) != 2 {
		t.Fatalf("a click on the declaration gave %+v, %v", s, err)
	}
	if s, err = f.Usages(ctx, s.Trail[0].At, "Hi"); err != nil || len(s.Trail) != 2 {
		t.Fatalf("the same question again, as after a download, gave the trail %+v, %v", s.Trail, err)
	}
	if s, err = f.Show(ctx, 1); err != nil || s.At != (model.Spot{Path: "b.go", Line: 1, Col: 6, Len: 2}) || len(s.Trail) != 2 {
		t.Fatalf("the second usage is at %+v, %v", s.At, err)
	}
	if s, in, err := f.Back(ctx); err != nil || !in || s.At.Path != "a.go" || s.Uses != nil {
		t.Errorf("back led to %+v, %v, %v", s.At, in, err)
	}
	if _, in, err := f.Back(ctx); err != nil || in {
		t.Errorf("still in the code, %v", err)
	}
}
