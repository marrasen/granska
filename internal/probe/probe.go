// Package probe finds out, on the user's own computer and GitLab, whether the plan's numbers and decisions hold.
// It prints a report and writes the same to a file.
package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/mark"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/servers"
)

// Options says what to try.
type Options struct {
	MR        string // a merge request's web address
	Token     string
	Reference string    // a checkout of the same project, to save the download
	Address   string    // where to clone from, with the user's own git settings, instead of the project's address with the token
	Write     bool      // try the mark on MR: it comments and reacts, then takes both away
	Cache     string    // holds the language servers and, while it runs, the clones
	Live      io.Writer // a console to show a step's progress on, or nil
}

// Run does everything in order. What fails is written down, and the rest goes on.
func Run(ctx context.Context, o Options, w io.Writer) error {
	r := &report{w: w, live: o.Live}
	stop := make(chan struct{})
	defer close(stop)
	go r.tick(stop)
	base, name, iid, err := gitlab.ParseMR(o.MR)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.Cache, 0o755); err != nil {
		return err
	}
	// What an earlier run left is taken away if it can be. On Windows a program that still runs may hold it.
	old, _ := filepath.Glob(filepath.Join(o.Cache, "probe*"))
	for _, dir := range old {
		_ = os.RemoveAll(dir)
	}
	work, err := os.MkdirTemp(o.Cache, "probe-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()

	r.computer(ctx)
	c, err := gitlab.New(base, o.Token, http.DefaultTransport)
	if err != nil {
		return err
	}
	g := r.gitlab(ctx, c, name, iid, o.Write)
	if g.project.ID != 0 && g.mr.Refs.Head != "" {
		r.code(ctx, g, work, o)
	}
	if ctx.Err() != nil {
		return errors.New("stopped")
	}
	if proc.Windows {
		r.windows(ctx, work)
	}
	return nil
}

func (r *report) computer(ctx context.Context) {
	r.head("Computer")
	total, free := proc.SystemMemory()
	r.line("system", nil, "%s/%s, %d processors, %.1f GB memory, %.1f GB free", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), gb(total), gb(free))
	for _, t := range [][]string{{"git", "--version"}, {"go", "version"}, {"claude", "--version"}, {"t3", "--version"}} {
		at, err := proc.Find(t[0])
		if err != nil {
			r.line(t[0], errors.New("not found"), "")
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		out, err := proc.Run(ctx, proc.Spec{Kind: proc.Tool, Dir: os.TempDir(), Path: at, Args: t[1:]})
		cancel()
		r.line(t[0], err, "%s", strings.TrimSpace(string(out)))
	}
}

func gb(n int64) float64 { return float64(n) / (1 << 30) }

// found is what GitLab told us.
type found struct {
	project gitlab.Project
	mr      gitlab.MR
	old     gitlab.MR // merged so long ago that GitLab has deleted its refs
}

func (r *report) gitlab(ctx context.Context, c *gitlab.Client, name string, iid int, write bool) (g found) {
	r.head("GitLab")
	v, err := c.Version(ctx)
	r.line("version", err, "%s", v)
	me, err := c.Me(ctx)
	r.line("who the token belongs to", err, "%s", me.Username)
	t, err := c.Self(ctx)
	r.line("the token", err, "scopes %s, expires %s", strings.Join(t.Scopes, " "), t.Expires)
	if g.project, err = c.Project(ctx, name); !r.line("project", err, "found") {
		return g
	}
	id := g.project.ID
	if g.mr, err = c.MR(ctx, id, iid); !r.line("merge request", err, "%s, head %.8s", g.mr.State, g.mr.Refs.Head) {
		return g
	}
	for _, what := range []string{"versions", "commits", "discussions", "notes", "award_emoji"} {
		n, err := c.Check(ctx, id, iid, what)
		r.line("may read "+what, err, "%d", n)
	}
	n, err := c.Events(ctx)
	r.line("may read your activity", err, "%d events", n)

	from := time.Now()
	list, err := c.Unmarked(ctx, name, mark.Emoji, from.AddDate(0, -2, 0))
	r.line("merged, not marked by you", err, "%d in two months, in %d ms", len(list), time.Since(from).Milliseconds())

	// GitLab deletes the refs 14 days after a merge. The commits should still be there.
	ms, err := c.MRs(ctx, id, url.Values{"state": {"merged"}, "per_page": {"1"}, "order_by": {"updated_at"},
		"updated_before": {time.Now().AddDate(0, 0, -30).Format(time.RFC3339)}})
	switch {
	case err != nil:
		r.line("an old merged MR", err, "")
	case len(ms) == 0:
		r.line("an old merged MR", nil, "none older than 30 days, so fetching one isn't tested")
	default:
		g.old, err = c.MR(ctx, id, ms[0].IID)
		r.line("an old merged MR", err, "!%d, head %.8s", g.old.IID, g.old.Refs.Head)
	}
	if write {
		r.write(ctx, c, g)
	}
	return g
}

// write tries the mark and takes it away again.
func (r *report) write(ctx context.Context, c *gitlab.Client, g found) {
	id, iid := g.project.ID, g.mr.IID
	m := mark.Mark{Head: g.mr.Refs.Head, Base: g.mr.Refs.Base}
	note, err := c.AddNote(ctx, id, iid, m.Format())
	if r.line("writing the comment", err, "on a merge request that is %s", g.mr.State) {
		m.Tested = true
		r.line("changing it", c.EditNote(ctx, id, iid, note, m.Format()), "")
		r.line("deleting it", c.DeleteNote(ctx, id, iid, note), "")
	}
	reaction, err := c.React(ctx, id, iid, mark.Emoji)
	if r.line("reacting", err, "") {
		if g.mr.MergedAt != nil {
			list, err := c.Unmarked(ctx, g.project.Path, mark.Emoji, g.mr.MergedAt.Add(-time.Minute))
			for _, n := range list {
				if n == fmt.Sprint(iid) {
					err = errors.New("the merge request is still in the list")
				}
			}
			r.line("leaves the unmarked list", err, "")
		}
		r.line("taking the reaction away", c.Unreact(ctx, id, iid, reaction), "")
	}
}

// code clones the project, checks the merge request out and tries the language servers on it. It returns the checkout.
func (r *report) code(ctx context.Context, g found, work string, o Options) {
	r.head("git")
	from := time.Now()
	took := func() string { s := fmt.Sprintf("%.2f s", time.Since(from).Seconds()); from = time.Now(); return s }
	remote := repo.Remote{Address: o.Address}
	if o.Address == "" {
		remote = repo.Remote{Address: g.project.HTTP, Token: o.Token}
	}
	r.doing("reach it with git")
	if !r.line("reach it with git", repo.Reach(ctx, remote), "%s, with the token: %v", took(), remote.Token != "") {
		if o.Reference == "" {
			return
		}
		r.print("        Going on with what your own clone has. It is only read.")
		remote, o.Reference = repo.Remote{Address: o.Reference}, ""
		from = time.Now()
	}
	r.doing("clone")
	rp, err := repo.Clone(ctx, remote, filepath.Join(work, "repo.git"), o.Reference, r.progress)
	if !r.line("clone", err, "%s", took()) {
		return
	}
	r.doing("fetch the MR")
	head, base := g.mr.Refs.Head, g.mr.Refs.Base
	err = rp.Fetch(ctx, head, base)
	if !r.line("fetch the MR by its commits", err, "%s", took()) {
		head, base = g.old.Refs.Head, g.old.Refs.Base
		if head == "" || !r.line("use the old merged MR instead", rp.Fetch(ctx, head, base), "!%d", g.old.IID) {
			r.print("        Give a merge request whose commits your clone has, such as one merged before your last pull.")
			return
		}
		from = time.Now()
	}
	if old := g.old.Refs; old.Head != "" {
		r.doing("fetch the old MR")
		here := rp.Has(ctx, old.Head)
		err = rp.Fetch(ctx, old.Head, old.Base)
		r.line("fetch the old MR by its commits", err, "%s, already in the clone: %v", took(), here)
	}
	trees := filepath.Join(work, "trees")
	first, second := filepath.Join(trees, "1", "head"), filepath.Join(trees, "2", "head")
	from = time.Now()
	r.doing("check it out")
	if !r.line("check it out", rp.Checkout(ctx, first, head), "%s", took()) {
		return
	}
	r.doing("check it out again")
	err = rp.Checkout(ctx, second, head)
	r.line("check it out again", err, "%s", took())
	r.doing("diff")
	d, err := rp.Diff(ctx, base, head)
	changed, err2 := rp.Changed(ctx, base, head)
	r.line("diff", errors.Join(err, err2), "%s, %d files, %d KB", took(), len(changed), len(d)>>10)

	r.reading(ctx, rp, head, second)

	r.head("Language servers (a jump into a package that isn't installed here counts as not found)")
	all, err := rp.Files(ctx, head)
	if err != nil {
		r.line("files", err, "")
		return
	}
	dir := servers.Dir(filepath.Join(o.Cache, "servers"))
	for _, l := range languages {
		var files []string
		for _, f := range append(changed, all...) {
			if l.has(f) {
				files = append(files, f)
			}
		}
		if len(files) == 0 {
			r.line(l.name, nil, "no such code here")
			continue
		}
		if ctx.Err() != nil {
			return
		}
		from = time.Now()
		r.doing(l.name + " server, downloading it if it isn't here")
		s, err := l.start(ctx, dir, work)
		if !r.line(l.name+" server", err, "ready in %s", took()) {
			continue
		}
		for _, run := range []struct{ what, tree string }{{"new repo", first}, {"new MR", second}, {"same MR again", second}} {
			root, spots := l.spots(run.tree, files, 20)
			if len(spots) == 0 {
				r.line(l.name+", "+run.what, nil, "found no names to jump from")
				break
			}
			if l.name == "Go" && run.tree == first {
				need := goLine(filepath.Join(run.tree, filepath.FromSlash(root), "go.mod"))
				r.doing("Go for this project")
				goroot, err := dir.Go(ctx, need)
				if !r.line("Go for this project", err, "go.mod says %s, read with %s", need, filepath.Base(goroot)) {
					break
				}
				s.Env = append(s.Env, "PATH="+filepath.Join(goroot, "bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
				r.modules(ctx, s, filepath.Join(run.tree, filepath.FromSlash(root)))
			}
			r.doing(l.name + ", " + run.what)
			t, err := try(ctx, s, filepath.Join(run.tree, filepath.FromSlash(root)), spots)
			if err != nil {
				r.line(l.name+", "+run.what, err, "in %s:", path.Join("repo", root))
				continue
			}
			r.line(l.name+", "+run.what, nil, "%v", t)
		}
	}
}

// Go tries granska's own Go engine on a merge request of a project that is cloned already. It checks the code out in work,
// and deletes that at the end.
func Go(ctx context.Context, rp repo.Repo, base, head, self, work string, w, live io.Writer) error {
	r := &report{w: w, live: live}
	stop := make(chan struct{})
	defer close(stop)
	go r.tick(stop)
	total, free := proc.SystemMemory()
	r.line("system", nil, "%s/%s, %d processors, %.1f GB memory, %.1f GB free", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), gb(total), gb(free))
	r.doing("fetch the MR")
	if !r.line("fetch the MR", rp.Fetch(ctx, head, base), "") {
		return nil
	}
	changed, err := rp.Changed(ctx, base, head)
	all, err2 := rp.Files(ctx, head)
	if err := errors.Join(err, err2); err != nil {
		return err
	}
	l := languages[0]
	files := slices.DeleteFunc(append(changed, all...), func(f string) bool { return !l.has(f) })
	mods, err := modcache(ctx, work)
	if err != nil {
		return err
	}
	s := proc.Spec{Kind: proc.GoLookup, Path: self, Args: []string{"goserver"}, Env: []string{"GOMODCACHE=" + mods}}
	for i, what := range []string{"Go, first MR", "Go, next MR", "Go, the same MR again"} {
		tree := filepath.Join(work, fmt.Sprint(min(i, 1)+1), "head")
		if i < 2 {
			r.doing("check it out")
			if !r.line("check it out", rp.Checkout(ctx, tree, head), "") {
				return nil
			}
			defer func() { _ = rp.Remove(context.WithoutCancel(ctx), tree) }()
		}
		root, spots := l.spots(tree, files, 20)
		if len(spots) == 0 {
			return errors.New("found no Go names to jump from")
		}
		at := filepath.Join(tree, filepath.FromSlash(root))
		if i == 0 {
			r.doing("Go for this project")
			cache, err := os.UserCacheDir()
			if err != nil {
				return err
			}
			need := goLine(filepath.Join(at, "go.mod"))
			goroot, err := servers.Dir(filepath.Join(cache, "granska", "servers")).Go(ctx, need)
			if !r.line("Go for this project", err, "go.mod says %s, read with %s", need, filepath.Base(goroot)) {
				return nil
			}
			s.Env = append(s.Env, "PATH="+filepath.Join(goroot, "bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
		}
		r.doing(what)
		t, err := try(ctx, s, at, spots)
		r.line(what, err, "%v", t)
	}
	return ctx.Err()
}

// modcache is where the user's Go keeps the modules it has fetched. Lookups ignore the user's go settings, so they are
// told.
func modcache(ctx context.Context, dir string) (string, error) {
	out, err := proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: dir, Path: "go", Args: []string{"env", "GOMODCACHE"}})
	return strings.TrimSpace(string(out)), err
}

// goLine is the version of Go that a go.mod asks for.
func goLine(file string) string {
	b, _ := os.ReadFile(file)
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "go" {
			return f[1]
		}
	}
	return ""
}

// reading compares two ways to the text of 300 files: through git, and from a checkout nobody has read yet, where a
// virus scanner may want to look first.
func (r *report) reading(ctx context.Context, rp repo.Repo, head, tree string) {
	r.doing("read 300 files")
	files, err := rp.Files(ctx, head)
	var code []string
	for _, f := range files {
		if slices.Contains([]string{".go", ".ts", ".tsx", ".js", ".jsx", ".php"}, path.Ext(f)) && len(code) < 300 {
			code = append(code, f)
		}
	}
	from := time.Now()
	_, err2 := rp.Texts(ctx, head, code)
	git := time.Since(from)
	disk := func() time.Duration {
		from := time.Now()
		for _, f := range code {
			_, _ = os.ReadFile(filepath.Join(tree, filepath.FromSlash(f)))
		}
		return time.Since(from)
	}
	once, again := disk(), disk()
	r.line(fmt.Sprintf("read %d files", len(code)), errors.Join(err, err2), "%d ms through git, %d ms from disk, %d ms from disk again",
		git.Milliseconds(), once.Milliseconds(), again.Milliseconds())
}

// modules counts the packages the code uses and this computer doesn't have. Without them gopls finds too few usages,
// and doesn't say so.
func (r *report) modules(ctx context.Context, s proc.Spec, root string) {
	r.doing("Go packages it uses")
	for _, e := range s.Env { // started by its path, since a program is looked up on granska's own PATH
		if p, ok := strings.CutPrefix(e, "PATH="); ok {
			s.Path = filepath.Join(filepath.SplitList(p)[0], "go")
		}
	}
	s.Dir, s.Args = root, []string{"list", "-e", "-deps", "-f", "{{if .Error}}missing{{else}}here{{end}}", "./..."}
	out, err := proc.Run(ctx, s)
	missing := strings.Count(string(out), "missing")
	r.line("Go packages it uses", err, "%d, of which %d are missing here", strings.Count(string(out), "\n"), missing)
}
