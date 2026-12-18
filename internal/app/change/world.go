package change

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/lsp"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/nodelinks"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/servers"
	"github.com/marrasen/granska/internal/symbols"
)

// world gives the browse flow the checkouts, the servers and the files.
type world struct {
	mr     model.MR
	repo   repo.Repo
	remote repo.Remote // GitLab's, to fetch private modules from, or nothing
	mu     sync.Mutex
	tools  map[string]servers.GoTools
	lender string     // a checkout of the user's whose packages are used, or nothing
	trees  sync.Mutex // for the checkouts
	listed sync.Mutex
	files  map[string][]string // of the commits asked about
}

// newWorld has the checkouts beside the clone. A repository of the user's own gets neither a file nor a setting from us, so
// it is borrowed from in our own cache folder.
func newWorld(ctx context.Context, mr model.MR, r repo.Repo, lender string) (*world, error) {
	w := &world{lender: lender, mr: mr, repo: r, remote: r.Remote, tools: map[string]servers.GoTools{}, files: map[string][]string{}}
	if r.Remote.Address != "" {
		return w, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	name := sha256.Sum256([]byte(r.Dir))
	w.repo, err = r.Share(ctx, filepath.Join(cache, "granska", "local", fmt.Sprintf("%x.git", name[:10])))
	return w, err
}

// kept is how many merge requests keep their checkout. Coming back to one is then quicker.
const kept = 10

// Checkout implements [browse.World].
func (w *world) Checkout(ctx context.Context, commit string, old bool) (string, error) {
	w.trees.Lock()
	defer w.trees.Unlock()
	trees := strings.TrimSuffix(w.repo.Dir, ".git") + ".trees"
	mine := filepath.Join(trees, fmt.Sprint(w.mr.IID))
	if err := os.MkdirAll(mine, 0o755); err != nil {
		return "", err
	}
	_ = os.Chtimes(mine, time.Now(), time.Now())
	if all, err := os.ReadDir(trees); err == nil && len(all) > kept {
		age := func(e os.DirEntry) time.Time {
			i, err := e.Info()
			if err != nil {
				return time.Now()
			}
			return i.ModTime()
		}
		slices.SortFunc(all, func(a, b os.DirEntry) int { return age(b).Compare(age(a)) })
		for _, e := range all[kept:] {
			for _, side := range []string{"head", "base"} {
				_ = w.repo.Remove(ctx, filepath.Join(trees, e.Name(), side)) // one in use elsewhere stays
			}
			_ = os.Remove(filepath.Join(trees, e.Name(), patchFile))
			_ = os.Remove(filepath.Join(trees, e.Name()))
		}
	}
	dir := filepath.Join(mine, "head")
	if old {
		dir = filepath.Join(mine, "base")
	}
	if was := w.repo.At(ctx, dir); was != "" && was != commit {
		files, err := w.repo.Files(ctx, was)
		if err == nil {
			err = nodelinks.Clear(dir, files)
		}
		if err != nil { // then all of it goes
			if err := w.repo.Remove(ctx, dir); err != nil {
				return "", err
			}
		}
	}
	if err := w.repo.Checkout(ctx, dir, commit); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

// projectOf is the nearest folder above a file that has a file of a name, such as go.mod, in a checkout.
func projectOf(dir, file, name string) string {
	for at := filepath.Dir(file); ; at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, name)); err == nil {
			return at
		}
		if rel, err := filepath.Rel(dir, at); err != nil || rel == "." || !filepath.IsLocal(rel) {
			return dir
		}
	}
}

// serversDir is where the language servers are kept.
func serversDir() (servers.Dir, error) {
	cache, err := os.UserCacheDir()
	return servers.Dir(filepath.Join(cache, "granska", "servers")), err
}

func (w *world) goTools(ctx context.Context, dir, file string) (servers.GoTools, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	at := projectOf(dir, file, "go.mod")
	if t, ok := w.tools[at]; ok {
		return t, nil
	}
	d, err := serversDir()
	if err != nil {
		return servers.GoTools{}, err
	}
	t, err := d.GoTools(ctx, at)
	if err == nil {
		w.tools[at] = t
	}
	return t, err
}

// Engine implements [browse.World]. Go's and TypeScript's servers find a file's project by themselves.
func (w *world) Engine(dir, file string) browse.Engine {
	e := browse.Engine{Language: symbols.Language(file), Root: dir}
	if e.Language == "php" && dir != "" {
		e.Root = projectOf(dir, file, "composer.json")
	}
	return e
}

// download is the server for a language that isn't Go.
func download(language string) (servers.Download, error) {
	d, err := serversDir()
	if language == "php" {
		return d.PHPantom(), err
	}
	return d.TypeScript(), err
}

// Install implements [browse.World].
func (w *world) Install(ctx context.Context, language string, say func(string)) error {
	s, err := download(language)
	if err != nil {
		return err
	}
	return s.Get(ctx, say)
}

// Start implements [browse.World].
func (w *world) Start(ctx context.Context, dir string, e browse.Engine, file string) (browse.Server, error) {
	var spec proc.Spec
	if e.Language == "go" {
		t, err := w.goTools(ctx, dir, file)
		if err != nil {
			return nil, err
		}
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		spec = t.Server(self)
	} else {
		d, err := download(e.Language)
		if err != nil {
			return nil, err
		}
		if !d.Here() {
			return nil, &browse.Absent{Language: e.Language, Name: d.Name, Size: d.Size}
		}
		spec = d.Spec
		w.link(ctx, dir)
	}
	s, err := lsp.Start(ctx, spec, e.Root)
	if err != nil {
		return nil, err
	}
	return server{s, e.Language == "go"}, nil
}

// Lend implements [browse.World].
func (w *world) Lend(ctx context.Context, from string) error {
	files, err := w.Files(ctx, w.mr.Head)
	if err != nil {
		return err
	}
	dir, err := w.Checkout(ctx, w.mr.Head, false)
	if err != nil {
		return err
	}
	n, err := nodelinks.Borrow(dir, from, files)
	if err == nil && n == 0 {
		err = errors.New("no dependencies are installed in " + from)
	}
	if err == nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.lender = from
	}
	return err
}

// Lent implements [browse.World].
func (w *world) Lent() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lender != ""
}

// link gives a checkout the packages it can have without a download. Where that fails, jumps into them end at the import.
func (w *world) link(ctx context.Context, dir string) {
	commit := w.mr.Head
	if filepath.Base(dir) == "base" {
		commit = w.mr.Base
	}
	files, err := w.Files(ctx, commit)
	if err != nil {
		return
	}
	_, _ = nodelinks.Own(dir, files)
	w.mu.Lock()
	from := w.lender
	w.mu.Unlock()
	if from != "" {
		_, _ = nodelinks.Borrow(dir, from, files)
	}
}

// Symbols implements [browse.World].
func (w *world) Symbols(ctx context.Context, commit string) ([]model.Symbol, error) {
	all, err := w.Files(ctx, commit)
	if err != nil {
		return nil, err
	}
	var code []string
	for _, f := range all {
		if symbols.Language(f) != "" && !strings.Contains("/"+f, "/node_modules/") && !strings.Contains("/"+f, "/vendor/") && !strings.HasSuffix(f, ".min.js") {
			code = append(code, f)
		}
	}
	// In parts, so that not all of a project's text is in memory at once.
	const part = 500
	parts := slices.Collect(slices.Chunk(code, part))
	found, errs := make([][]model.Symbol, len(parts)), make([]error, len(parts))
	next := make(chan int)
	var wait sync.WaitGroup
	for range min(4, len(parts)) {
		wait.Go(func() {
			for i := range next {
				var texts [][]byte
				texts, errs[i] = w.repo.Texts(ctx, commit, parts[i])
				for j, b := range texts {
					found[i] = append(found[i], symbols.Of(parts[i][j], string(b))...)
				}
			}
		})
	}
	for i := range parts {
		next <- i
	}
	close(next)
	wait.Wait()
	return slices.Concat(found...), errors.Join(errs...)
}

// Search implements [browse.World].
func (w *world) Search(ctx context.Context, commit, text string, most int) ([]model.Match, bool, error) {
	return w.repo.Grep(ctx, commit, text, most)
}

// Fetch implements [browse.World]. GitLab's own modules are fetched with the token.
func (w *world) Fetch(ctx context.Context, dir, file string, say func(string)) error {
	t, err := w.goTools(ctx, dir, file)
	if err != nil {
		return err
	}
	at, host := projectOf(dir, file, "go.mod"), ""
	var env []string
	if u, err := url.Parse(w.remote.Address); err == nil && u.Scheme == "https" && w.remote.Token != "" {
		host = u.Host
		if env, err = w.remote.LetIn(servers.ModuleGroups(at, host)); err != nil {
			return err
		}
		self, err := os.Executable()
		if err != nil {
			return err
		}
		env = append(env, servers.GoAuth(self), "GRANSKA_GOAUTH_URL=https://"+host, "GRANSKA_GOAUTH="+w.remote.Basic())
	}
	return t.Fetch(ctx, at, host, env, say)
}

// GoAuth answers go when it asks granska how to log in to a server, as go help goauth tells.
func GoAuth(w io.Writer) error {
	_, err := fmt.Fprintf(w, "%s\n\nAuthorization: %s\n\n", os.Getenv("GRANSKA_GOAUTH_URL"), os.Getenv("GRANSKA_GOAUTH"))
	return err
}

// Texts implements [browse.World].
func (w *world) Texts(ctx context.Context, commit string, files []string) ([][]byte, error) {
	return w.repo.Texts(ctx, commit, files)
}

// Blame implements [browse.World].
func (w *world) Blame(ctx context.Context, commit, file string) (model.Blame, error) {
	return w.repo.Blame(ctx, commit, file)
}

// History implements [browse.World].
func (w *world) History(ctx context.Context, commit, file string) ([]model.Commit, error) {
	return w.repo.History(ctx, commit, file)
}

// Files implements [browse.World].
func (w *world) Files(ctx context.Context, commit string) ([]string, error) {
	w.listed.Lock()
	defer w.listed.Unlock()
	if all, ok := w.files[commit]; ok {
		return all, nil
	}
	all, err := w.repo.Files(ctx, commit)
	if err == nil {
		w.files[commit] = all
	}
	return all, err
}

// Read implements [browse.World].
func (w *world) Read(file string) ([]byte, error) { return os.ReadFile(file) }

// server is a language server as the browse flow knows it.
type server struct {
	*lsp.Server
	own bool // granska's own, which says what its answers lack
}

func place(p model.Point) lsp.Place { return lsp.Place{File: p.File, Line: p.Line, Units: p.Col} }

func points(all []lsp.Location) ([]model.Point, error) {
	out := make([]model.Point, len(all))
	for i, l := range all {
		file, err := lsp.Path(l.URI)
		if err != nil {
			return nil, err
		}
		out[i] = model.Point{File: file, Line: l.Range.Start.Line, Col: l.Range.Start.Character}
		if l.Range.End.Line == l.Range.Start.Line {
			out[i].Len = l.Range.End.Character - l.Range.Start.Character
		}
	}
	return out, nil
}

// heard turns the answer of our own server that packages are missing into the flow's word for it.
func heard(err error) error {
	var e *lsp.Error
	if errors.As(err, &e) {
		m := &browse.Missing{}
		if e.Code == missingCode && json.Unmarshal(e.Data, m) == nil {
			return m
		}
		return errors.New(e.Message)
	}
	return err
}

func (s server) Definition(ctx context.Context, at model.Point) ([]model.Point, error) {
	all, err := s.Server.Definition(ctx, place(at))
	if err != nil {
		return nil, heard(err)
	}
	return points(all)
}

func (s server) Usages(ctx context.Context, at model.Point) ([]model.Point, browse.Missing, error) {
	return s.list(ctx, at, s.References, usagesMethod)
}

func (s server) Implementations(ctx context.Context, at model.Point) ([]model.Point, browse.Missing, error) {
	return s.list(ctx, at, s.Server.Implementations, fittingMethod)
}

// list asks another's server with ask, and our own with a method that is answered with usages.
func (s server) list(ctx context.Context, at model.Point, ask func(context.Context, lsp.Place) ([]lsp.Location, error), method string) ([]model.Point, browse.Missing, error) {
	if !s.own {
		all, err := ask(ctx, place(at))
		if err != nil {
			return nil, browse.Missing{}, heard(err)
		}
		found, err := points(all)
		return found, browse.Missing{}, err
	}
	var got usages
	if err := s.Ask(ctx, method, place(at), &got); err != nil {
		return nil, browse.Missing{}, heard(err)
	}
	all, err := points(got.Places)
	return all, browse.Missing(got.Missing), err
}

func (s server) Hover(ctx context.Context, at model.Point) (string, error) {
	var got struct{ Contents struct{ Value string } }
	err := s.Ask(ctx, "textDocument/hover", place(at), &got)
	return got.Contents.Value, heard(err)
}

func (s server) Gone() bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}
