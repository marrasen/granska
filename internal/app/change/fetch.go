package change

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/flow/browse"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/store"
	askui "github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/review"
)

// Address is a merge request's address, from the topic that names it.
func Address(mr model.MR) string {
	return fmt.Sprintf("%s/%s/-/merge_requests/%d", mr.Server, mr.Project, mr.IID)
}

// openMR opens a merge request by its address, with a new token or the one kept.
func (w *Window) openMR(ctx context.Context, address, given string) {
	base, project, iid, err := gitlab.ParseMR(address)
	if err != nil {
		w.loading.Failed = "That isn't a merge request address. It should look like https://gitlab.example.com/group/project/-/merge_requests/123"
		w.refresh()
		return
	}
	file := lab.TokenFile(w.host.Store.Dir, base)
	token := given
	if token == "" {
		if token, err = keyseal.Read(file); err != nil || token == "" {
			w.loading.Failed = "No saved token for " + base + ". Add one in the main window's settings, then retry."
			if err != nil {
				w.loading.Failed = "Couldn't read the saved token: " + err.Error()
			}
			w.host.Refused()
			w.refresh()
			return
		}
	}
	unkept := w.host.Keep(func(s *store.Settings) { s.Last = address })
	title := w.o.Title
	if title == "" {
		title = fmt.Sprintf("!%d", iid)
	}
	w.open(ctx, title, func(ctx context.Context, say func(kit.Progress)) (work, error) {
		if unkept != nil {
			return work{}, unkept
		}
		l, err := lab.New(base, token)
		if err != nil {
			return work{}, err
		}
		got, err := fetchMR(ctx, l, project, iid, token, w.settings.Folder, say, func() error {
			if given == "" {
				return nil
			}
			return keyseal.Write(file, token)
		})
		if err != nil {
			return work{}, err
		}
		got.review, err = flow.Load(ctx, got.mr, telling{got.repo, say}, w.host.Store)
		return w.ready(ctx, got, err)
	})
}

// telling is a repository that says when the change is being read, after what may be a download.
type telling struct {
	repo.Repo
	say func(kit.Progress)
}

func (t telling) Diff(ctx context.Context, base, head string) ([]byte, error) {
	t.say(kit.Progress{Doing: "Reading the changes", Share: -1})
	return t.Repo.Diff(ctx, base, head)
}

// gitSays tells how far git has come with a download.
func gitSays(words string, say func(kit.Progress)) func(string) {
	return func(line string) {
		what, count, share, ok := repo.Phase(line)
		switch {
		case !ok:
		case what == "Receiving objects":
			say(kit.Progress{Doing: words, Count: count, Share: share})
		case what == "Resolving deltas":
			say(kit.Progress{Doing: "Unpacking", Count: count, Share: share})
		}
	}
}

// Fetched is a merge request with its project cloned.
type Fetched struct {
	MR   model.MR
	Repo repo.Repo
}

// fetchMR asks GitLab about a merge request and sees to it that the project is cloned in folder. It calls accepted once
// the token has got in, so that only one that works is kept.
func fetchMR(ctx context.Context, l *lab.Lab, project string, iid int, token, folder string, say func(kit.Progress), accepted func() error) (w work, err error) {
	say(kit.Progress{Doing: "Getting merge request details", Share: -1})
	p, err := l.Project(ctx, project)
	if err != nil {
		return w, err
	}
	if err := accepted(); err != nil {
		return w, fmt.Errorf("saving the token: %w", err)
	}
	m, err := l.MR(ctx, p.ID, iid)
	if err != nil {
		return w, err
	}
	w.from, w.project, w.mr = l, model.Project{ID: p.ID, Path: p.Path}, l.Model(p.Path, m)
	// The path comes from the server, so it must not lead out of the folder. The address that it gives for git is left alone,
	// as the token goes nowhere but to the server that it was given for.
	host, err := url.Parse(l.Server)
	if err != nil || !filepath.IsLocal(filepath.FromSlash(p.Path)) {
		return w, fmt.Errorf("%q isn't a valid folder name", p.Path)
	}
	dir := filepath.Join(folder, strings.ReplaceAll(host.Host, ":", "_"), filepath.FromSlash(p.Path)+".git")
	say(kit.Progress{Doing: "Fetching commits", Share: -1})
	w.repo = repo.Repo{Dir: dir, Remote: repo.Remote{Address: l.Server + "/" + p.Path + ".git", Token: token}, Progress: gitSays("Downloading commits", say)}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		words := "Cloning " + p.Path + " (first time only)"
		say(kit.Progress{Doing: words, Count: "Waiting for GitLab to prepare the repository", Share: -1})
		w.repo, err = repo.Clone(ctx, w.repo.Remote, dir, "", gitSays(words, say))
		return w, err
	}
	return w, nil
}

// Fetch is fetchMR for those outside the package, such as granska measure go.
func Fetch(ctx context.Context, l *lab.Lab, project string, iid int, token, folder string) (Fetched, error) {
	w, err := fetchMR(ctx, l, project, iid, token, folder, func(kit.Progress) {}, func() error { return nil })
	return Fetched{MR: w.mr, Repo: w.repo}, err
}

// local compares two commits of a repository on this computer.
func (w *Window) local(ctx context.Context, args []string) (work, error) {
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return work{}, err
	}
	title := w.o.Title
	if title == "" {
		title = fmt.Sprintf("%s: %.12s to %.12s", filepath.Base(dir), args[1], args[2])
	}
	got := work{repo: repo.Repo{Dir: dir}, mr: model.MR{Project: dir, Title: title}}
	if from, parent := strings.CutSuffix(args[1], "^"); parent {
		got.mr.Base, err = got.repo.Before(ctx, from)
	} else {
		got.mr.Base, err = got.repo.Resolve(ctx, args[1])
	}
	if err != nil {
		return work{}, err
	}
	if got.mr.Head, err = got.repo.Resolve(ctx, args[2]); err != nil {
		return work{}, err
	}
	got.review, err = flow.Load(ctx, got.mr, got.repo, w.host.Store)
	return w.ready(ctx, got, err)
}

// since shows what changed after the review, or the whole change again.
func (w *Window) since(ctx context.Context, on bool) {
	was := w.work
	h, _ := w.host.Home()
	if h == nil {
		return
	}
	i, _ := h.Item(was.mr.Project, was.mr.IID)
	if on && i.Mark == nil {
		return
	}
	w.open(ctx, "Comparing versions", func(ctx context.Context, _ func(kit.Progress)) (work, error) {
		var err error
		if on {
			was.review, err = flow.Since(ctx, was.mr, i.Mark.Head, i.Mark.Base, was.repo, w.host.Store)
		} else {
			was.review, err = flow.Load(ctx, was.mr, was.repo, w.host.Store)
		}
		return w.ready(ctx, was, err)
	})
}

// ready gets a change that was read ready to look around in.
func (w *Window) ready(ctx context.Context, got work, err error) (work, error) {
	if err != nil {
		return work{}, err
	}
	c := got.review.Change
	code, err := newWorld(ctx, c.MR, got.repo, w.host.Store.Lender(c.MR))
	if err != nil {
		return work{}, err
	}
	files := make([]diff.File, len(c.Files))
	for i, f := range c.Files {
		files[i] = f.File
	}
	got.chat = ask.New(c.MR, files, c.Since, &chatWorld{code, w.host.Store}, w.host.Store, func(v ask.View) { w.tell(askui.State{View: v}) })
	got.browse, got.said, got.marking = browse.New(c.MR, files, code), review.About{}, false
	return got, nil
}
