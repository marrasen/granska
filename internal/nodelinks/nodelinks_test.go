package nodelinks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// put writes files, given as a path and a text after a space, and returns their paths.
func put(t *testing.T, dir string, files ...string) (names []string) {
	for _, f := range files {
		name, text, _ := strings.Cut(f, " ")
		at := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

// The code under review may name its packages as it likes, and must get no link outside node_modules. A borrowed package is
// linked to where it is installed, but never to the other checkout's own code.
func TestLinks(t *testing.T) {
	top, _ := filepath.EvalSymlinks(t.TempDir())
	dir, from := filepath.Join(top, "head"), filepath.Join(top, "mine")
	files := put(t, dir, `pnpm-lock.yaml 1`, `package.json {}`, `packages/a/package.json {"name":"@x/a"}`, `packages/b/package.json {"name":"../../../out"}`, `c/package.json {"name":".."}`)
	put(t, from, `pnpm-lock.yaml 1`, `packages/a/package.json {"name":"@x/a"}`, `node_modules/.pnpm/react/index.d.ts x`, `node_modules/.bin/tsc x`)
	if err := os.MkdirAll(filepath.Join(from, "node_modules", "@x"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = link(filepath.Join(from, "node_modules", "react"), filepath.Join(from, "node_modules", ".pnpm", "react"))
	_ = link(filepath.Join(from, "node_modules", "@x", "a"), filepath.Join(from, "packages", "a"))

	if n, err := Own(dir, files); n != 1 || err != nil {
		t.Errorf("linked %d of its own packages, %v", n, err)
	}
	if n, err := Borrow(dir, from, files); n != 1 || err != nil {
		t.Errorf("borrowed %d packages, %v", n, err)
	}
	for at, want := range map[string]string{"@x/a": filepath.Join(dir, "packages", "a"), "react": filepath.Join(from, "node_modules", ".pnpm", "react")} {
		if got, err := filepath.EvalSymlinks(filepath.Join(dir, "node_modules", at)); got != want {
			t.Errorf("%s leads to %s, not %s: %v", at, got, want, err)
		}
	}
	if err := Clear(dir, files); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "node_modules", "*", "a")); len(left) > 0 {
		t.Errorf("%q are left, where git would write through them", left)
	}
	if _, err := os.Stat(filepath.Join(from, "node_modules", ".pnpm", "react", "index.d.ts")); err != nil {
		t.Error("the lender's own files are gone too")
	}
	put(t, from, `pnpm-lock.yaml 2`)
	if _, err := Borrow(dir, from, files); err != ErrOther {
		t.Errorf("packages of other versions: %v", err)
	}
}
