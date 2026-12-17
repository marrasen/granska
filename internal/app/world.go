package app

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
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/servers"
)

// world gives the browse flow the checkouts, the servers and the files.
type world struct {
	mr     model.MR
	repo   repo.Repo
	remote repo.Remote // GitLab's, to fetch private modules from, or nothing
	mu     sync.Mutex
	tools  map[string]servers.GoTools
}

// newWorld has the checkouts beside the clone. A repository of the user's own gets neither a file nor a setting from us, so
// it is borrowed from in our own cache folder.
func newWorld(ctx context.Context, mr model.MR, r repo.Repo) (*world, error) {
	w := &world{mr: mr, repo: r, remote: r.Remote, tools: map[string]servers.GoTools{}}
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
			_ = os.Remove(filepath.Join(trees, e.Name()))
		}
	}
	dir := filepath.Join(mine, "head")
	if old {
		dir = filepath.Join(mine, "base")
	}
	if err := w.repo.Checkout(ctx, dir, commit); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

// projectOf is the nearest folder above a file that has a go.mod, in a checkout.
func projectOf(dir, file string) string {
	for at := filepath.Dir(file); ; at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, "go.mod")); err == nil {
			return at
		}
		if rel, err := filepath.Rel(dir, at); err != nil || rel == "." || !filepath.IsLocal(rel) {
			return dir
		}
	}
}

func (w *world) goTools(ctx context.Context, dir, file string) (servers.GoTools, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	at := projectOf(dir, file)
	if t, ok := w.tools[at]; ok {
		return t, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return servers.GoTools{}, err
	}
	t, err := servers.Dir(filepath.Join(cache, "granska", "servers")).GoTools(ctx, at)
	if err == nil {
		w.tools[at] = t
	}
	return t, err
}

// Start implements [browse.World].
func (w *world) Start(ctx context.Context, dir, file string) (browse.Server, error) {
	if filepath.Ext(file) != ".go" {
		return nil, browse.ErrLanguage
	}
	t, err := w.goTools(ctx, dir, file)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	s, err := lsp.Start(ctx, t.Server(self), dir)
	if err != nil {
		return nil, err
	}
	return server{s}, nil
}

// Fetch implements [browse.World]. GitLab's own modules are fetched with the token.
func (w *world) Fetch(ctx context.Context, dir, file string, say func(string)) error {
	t, err := w.goTools(ctx, dir, file)
	if err != nil {
		return err
	}
	at, host := projectOf(dir, file), ""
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

// Files implements [browse.World].
func (w *world) Files(ctx context.Context, commit string) ([]string, error) {
	return w.repo.Files(ctx, commit)
}

// Read implements [browse.World].
func (w *world) Read(file string) ([]byte, error) { return os.ReadFile(file) }

// server is a language server as the browse flow knows it.
type server struct{ *lsp.Server }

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
	var got usages
	if err := s.Ask(ctx, usagesMethod, place(at), &got); err != nil {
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
