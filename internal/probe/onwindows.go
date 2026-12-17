package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/repo"
)

// windows tries what the plan needs and Windows does in its own way: links to folders, long paths, and deleting a
// folder a program runs in. It touches nothing outside work.
func (r *report) windows(ctx context.Context, work string) {
	r.head("Windows")
	packages, tree := filepath.Join(work, "packages"), filepath.Join(work, "linked")
	kept := filepath.Join(packages, "kept.txt")
	link := filepath.Join(tree, "node_modules", "left-pad")
	err := errors.Join(os.MkdirAll(packages, 0o755), os.MkdirAll(filepath.Dir(link), 0o755), os.WriteFile(kept, []byte("x"), 0o644))
	if err == nil {
		_, err = proc.Run(ctx, proc.Spec{Kind: proc.Tool, Dir: work, Path: "cmd", Args: []string{"/c", "mklink", "/J", link, packages}})
	}
	if r.line("link to a folder", err, "without administrator rights") {
		_, err = os.ReadFile(filepath.Join(link, "kept.txt"))
		r.line("read through it", err, "")
		err = os.RemoveAll(tree)
		if _, gone := os.Stat(kept); gone != nil {
			err = errors.Join(err, errors.New("DELETED WHAT THE LINK POINTS TO"))
		}
		r.line("delete the folder with the link", err, "what it points to is still there")
	}

	long := filepath.Join(work, "long")
	err = longPath(ctx, long)
	r.line("a path over 260 characters", err, "checked out and read")

	busy := filepath.Join(work, "busy")
	err = os.MkdirAll(busy, 0o755)
	if err == nil {
		var p *proc.Process
		p, err = proc.Start(ctx, proc.Spec{Kind: proc.Tool, Dir: busy, Path: "cmd", Args: []string{"/k"}})
		if err == nil {
			time.Sleep(300 * time.Millisecond)
			held := os.RemoveAll(busy) != nil
			p.Stop()
			err = os.RemoveAll(busy)
			r.line("delete a folder in use", err, "refused while the program ran: %v; worked once it was stopped", held)
			return
		}
	}
	r.line("delete a folder in use", err, "")
}

func longPath(ctx context.Context, dir string) error {
	const source = "source"
	deep := filepath.Join(strings.Repeat("a-rather-long-folder-name"+string(filepath.Separator), 10), "file.txt")
	src := filepath.Join(dir, source)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(src, deep)), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(src, deep), []byte("x"), 0o644); err != nil {
		return err
	}
	git := func(args ...string) (string, error) {
		args = append([]string{"-c", "core.longpaths=true", "-c", "user.name=probe", "-c", "user.email=probe@localhost", "-c", "commit.gpgsign=false"}, args...)
		b, err := proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: src, Path: "git", Args: args})
		return strings.TrimSpace(string(b)), err
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "."}, {"commit", "--quiet", "-m", "x"}} {
		if _, err := git(args...); err != nil {
			return err
		}
	}
	commit, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	out := filepath.Join(dir, "out")
	if err := (repo.Repo{Dir: filepath.Join(src, ".git")}).Checkout(ctx, out, commit); err != nil {
		return err
	}
	_, err = os.ReadFile(filepath.Join(out, deep))
	return err
}
