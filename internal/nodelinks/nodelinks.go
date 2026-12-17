// Package nodelinks puts links in a checkout's node_modules, so that TypeScript finds packages that nobody installed there:
// the repository's own, and those that a checkout of the user's has. It runs nothing.
package nodelinks

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// name is what npm lets a package be called. Anything else could place a link outside node_modules.
var name = regexp.MustCompile(`^(?:@[A-Za-z0-9_~-][A-Za-z0-9._~-]*/)?[A-Za-z0-9_~-][A-Za-z0-9._~-]*$`)

// Own links the repository's own workspace packages into node_modules at the top of dir, and returns how many there are.
// files are the repository's, with slashes.
func Own(dir string, files []string) (int, error) {
	n := 0
	for _, f := range files {
		if path.Base(f) != "package.json" || f == "package.json" || strings.Contains("/"+f, "/node_modules/") || !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return n, err
		}
		var p struct{ Name string }
		if json.Unmarshal(b, &p) != nil || !name.MatchString(p.Name) {
			continue // not one to import
		}
		at := filepath.Dir(filepath.Join(dir, filepath.FromSlash(f)))
		if err := place(filepath.Join(dir, "node_modules", filepath.FromSlash(p.Name)), at); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Clear takes away the links that were put in dir when it held files. They must go before git puts other files there: on
// Windows git would write through one, into the folder that it leads to.
func Clear(dir string, files []string) error {
	done := map[string]bool{}
	drop := func(at string) error {
		if _, err := os.Readlink(at); err != nil {
			return nil // not a link, or not there
		}
		return os.Remove(at)
	}
	for _, f := range append([]string{"package.json"}, files...) { // the top has some even without one
		sub := path.Dir(f)
		if base := path.Base(f); done[sub] || base != "package.json" && !slices.Contains(locks, base) || !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		done[sub] = true
		at := filepath.Join(dir, filepath.FromSlash(sub))
		for _, in := range []string{"vendor", "node_modules"} {
			if err := drop(filepath.Join(at, in)); err != nil {
				return err
			}
		}
		for _, in := range []string{"node_modules/*", "node_modules/@*/*"} {
			found, err := glob(at, in)
			if err != nil {
				return err
			}
			for _, l := range found {
				if err := drop(l); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// glob finds files below at, whose own name may hold anything.
func glob(at, pattern string) ([]string, error) {
	found, err := fs.Glob(os.DirFS(at), pattern)
	for i, f := range found {
		found[i] = filepath.Join(at, filepath.FromSlash(f))
	}
	return found, err
}

// locks are the files that say exactly which packages an install brings.
var locks = []string{"pnpm-lock.yaml", "package-lock.json", "yarn.lock", "bun.lock", "composer.lock"}

// ErrOther is the answer to a checkout whose packages are of other versions.
var ErrOther = errors.New("its packages aren't the ones that this code asks for: the lock files differ")

// Borrow links the packages installed in from, a checkout of the user's, into dir, for each folder of dir that has a lock
// file. Each package gets a link of its own, as a link to all of node_modules would lead to from's own code. It returns how
// many it linked.
func Borrow(dir, from string, files []string) (int, error) {
	n, other := 0, false
	for _, f := range files {
		if !slices.Contains(locks, path.Base(f)) || !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		sub := filepath.Dir(filepath.FromSlash(f))
		if sum(filepath.Join(dir, filepath.FromSlash(f))) != sum(filepath.Join(from, filepath.FromSlash(f))) {
			other = true
			continue
		}
		if path.Base(f) == "composer.lock" {
			if err := whole(filepath.Join(dir, sub, "vendor"), filepath.Join(from, sub, "vendor")); err == nil {
				n++
			}
			continue
		}
		// With workspaces each package has a node_modules of its own too.
		places := []string{sub}
		for _, p := range files {
			if d := filepath.Dir(filepath.FromSlash(p)); path.Base(p) == "package.json" && d != sub && filepath.IsLocal(filepath.FromSlash(p)) && (sub == "." || strings.HasPrefix(d, sub+string(filepath.Separator))) {
				places = append(places, d)
			}
		}
		for _, at := range places {
			m, err := packages(filepath.Join(dir, at, "node_modules"), filepath.Join(from, at, "node_modules"), from)
			if n += m; err != nil {
				return n, err
			}
		}
	}
	if n == 0 && other {
		return 0, ErrOther
	}
	return n, nil
}

// packages links each package in the folder from, save those that are the code of the checkout itself.
func packages(to, from, checkout string) (int, error) {
	top, err := os.ReadDir(from)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var names []string
	for _, e := range top {
		if !strings.HasPrefix(e.Name(), "@") {
			names = append(names, e.Name())
			continue
		}
		in, _ := os.ReadDir(filepath.Join(from, e.Name()))
		for _, s := range in {
			names = append(names, e.Name()+"/"+s.Name())
		}
	}
	checkout, err = filepath.EvalSymlinks(checkout)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range names {
		if !name.MatchString(p) {
			continue
		}
		real, err := filepath.EvalSymlinks(filepath.Join(from, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		if in, err := filepath.Rel(checkout, real); err == nil && filepath.IsLocal(in) && !strings.Contains(filepath.ToSlash(in), "node_modules/") {
			continue // a workspace package, which Own links to the code under review
		}
		if i, err := os.Stat(real); err != nil || !i.IsDir() {
			continue
		}
		if err := place(filepath.Join(to, filepath.FromSlash(p)), real); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// whole links a folder as it is.
func whole(at, to string) error {
	if i, err := os.Stat(to); err != nil || !i.IsDir() {
		return fs.ErrNotExist
	}
	return place(at, to)
}

// place makes a link at to the folder to. One that is there already is replaced, and a real folder is left.
func place(at, to string) error {
	if now, err := os.Readlink(at); err == nil {
		if now == to {
			return nil
		}
		if err := os.Remove(at); err != nil {
			return err
		}
	} else if _, err := os.Lstat(at); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	return link(at, to)
}

func sum(file string) [32]byte {
	b, _ := os.ReadFile(file)
	return sha256.Sum256(b)
}
