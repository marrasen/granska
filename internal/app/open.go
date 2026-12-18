package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/flow/ask"
	"github.com/marrasen/granska/internal/flow/browse"
	"github.com/marrasen/granska/internal/flow/home"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	askui "github.com/marrasen/granska/internal/ui/ask"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/review"
	"github.com/marrasen/granska/internal/ui/start"
)

// tokenFile is where the token for a server is kept. One given for https is never sent where all can read it, as http://
// with the same name would have it, so that is another server with a token of its own.
func (a *app) tokenFile(base string) string {
	return filepath.Join(a.store.Dir, "token-"+url.QueryEscape(strings.TrimPrefix(base, "https://")))
}

// connect gets ready to ask a server with the token kept for it. Without one, home stays as it is.
func (a *app) connect(server string) error {
	if server == "" {
		return nil
	}
	token, err := keyseal.Read(a.tokenFile(server))
	if err != nil {
		return fmt.Errorf("couldn't read the saved token: %w", err)
	}
	if token == "" {
		return nil
	}
	l, err := newLab(server, token)
	if err != nil {
		return err
	}
	h, err := home.New(server, l, a.store, time.Now)
	if err != nil {
		return err
	}
	a.lab, a.home = l, h
	if a.settings.Server != server {
		a.settings.Server = server
		return a.store.SetSettings(a.settings)
	}
	return nil
}

// begin takes what was typed in the start screen: the address of a merge request, or only of a server.
func (a *app) begin(ctx context.Context, in start.Open) {
	in.Address, in.Token, in.Folder = strings.TrimSpace(in.Address), strings.TrimSpace(in.Token), strings.TrimSpace(in.Folder)
	a.state.Address, a.state.Folder = in.Address, in.Folder
	if !filepath.IsAbs(in.Folder) {
		a.state.Error = "Enter the folder's full path, such as " + a.settings.Folder
		return
	}
	a.settings.Folder = in.Folder
	if err := a.store.SetSettings(a.settings); err != nil {
		a.state.Error = err.Error()
		return
	}
	if _, _, _, err := gitlab.ParseMR(in.Address); err == nil {
		a.openMR(ctx, in.Address, in.Token)
		return
	}
	server, err := gitlab.ParseServer(in.Address)
	if err != nil {
		a.state.Error = "That isn't a valid address. Enter a GitLab address, such as https://gitlab.example.com, or the address of a merge request"
		return
	}
	token := in.Token
	if token == "" {
		if token, err = keyseal.Read(a.tokenFile(server)); err != nil || token == "" {
			a.state.NeedToken = true
			return
		}
	}
	a.stop()
	a.turn++
	turn := a.turn
	ctx, a.stop = context.WithCancel(ctx)
	a.state.Working = kit.Progress{Title: "Signing in", Doing: "Connecting to GitLab", Share: -1}
	a.apart(ctx, func() func() {
		l, err := newLab(server, token)
		if err == nil {
			_, err = l.me(ctx)
		}
		if err == nil && in.Token != "" {
			err = keyseal.Write(a.tokenFile(server), token)
		}
		return func() {
			if turn != a.turn {
				return
			}
			if a.state.Working = (kit.Progress{}); err == nil {
				err = a.connect(server)
			}
			if err != nil {
				a.state.Error, a.state.NeedToken = err.Error(), a.state.NeedToken || refused(err)
				_ = a.refresh(ctx)
				return
			}
			a.state.NeedToken, a.state.Change = false, false
			_ = a.front(context.WithoutCancel(ctx))
			a.checkToken(context.WithoutCancel(ctx), in.Token != "")
		}
	})
}

// refused reports whether another token might help.
func refused(err error) bool {
	var e *gitlab.Error
	return errors.As(err, &e) && e.Token() || errors.Is(err, repo.ErrToken)
}

// openMR opens a merge request by its address, with a new token or the one kept.
func (a *app) openMR(ctx context.Context, address, given string) {
	if address == a.opening && given == "" {
		return // a second click on it
	}
	a.state.Address = address
	base, project, iid, err := gitlab.ParseMR(address)
	if err != nil {
		a.state.Error = "That isn't a merge request address. It should look like https://gitlab.example.com/group/project/-/merge_requests/123"
		return
	}
	token := given
	if token == "" {
		if token, err = keyseal.Read(a.tokenFile(base)); err != nil {
			a.state.Error, a.state.NeedToken = "Couldn't read the saved token: "+err.Error(), true
			return
		}
	}
	if token == "" {
		a.state.NeedToken = true
		return
	}
	a.settings.Last = address
	settings := a.settings
	title := fmt.Sprintf("Opening !%d", iid)
	if a.home != nil {
		if i, ok := a.home.Item(project, iid); ok {
			title += "  " + kit.Shorten(i.MR.Title, 60)
		}
	}
	a.open(ctx, title, func(ctx context.Context, say func(kit.Progress)) (work, error) {
		if err := a.store.SetSettings(settings); err != nil {
			return work{}, err
		}
		l, err := newLab(base, token)
		if err != nil {
			return work{}, err
		}
		w, err := fetchMR(ctx, l, project, iid, token, settings.Folder, say, func() error {
			if given == "" {
				return nil
			}
			return keyseal.Write(a.tokenFile(base), token)
		})
		if err != nil {
			return work{}, err
		}
		w.review, err = flow.Load(ctx, w.mr, telling{w.repo, say}, a.store)
		return a.ready(ctx, w, err)
	})
	a.opening = address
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

// fetchMR asks GitLab about a merge request and sees to it that the project is cloned in folder. It calls accepted once
// the token has got in, so that only one that works is kept.
func fetchMR(ctx context.Context, l *lab, project string, iid int, token, folder string, say func(kit.Progress), accepted func() error) (w work, err error) {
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
	w.from, w.project, w.mr = l, model.Project{ID: p.ID, Path: p.Path}, l.model(p.Path, m)
	// The path comes from the server, so it must not lead out of the folder. The address that it gives for git is left alone,
	// as the token goes nowhere but to the server that it was given for.
	host, err := url.Parse(l.server)
	if err != nil || !filepath.IsLocal(filepath.FromSlash(p.Path)) {
		return w, fmt.Errorf("%q isn't a valid folder name", p.Path)
	}
	dir := filepath.Join(folder, strings.ReplaceAll(host.Host, ":", "_"), filepath.FromSlash(p.Path)+".git")
	say(kit.Progress{Doing: "Fetching commits", Share: -1})
	w.repo = repo.Repo{Dir: dir, Remote: repo.Remote{Address: l.server + "/" + p.Path + ".git", Token: token}, Progress: gitSays("Downloading commits", say)}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		words := "Cloning " + p.Path + " (first time only)"
		say(kit.Progress{Doing: words, Count: "Waiting for GitLab to prepare the repository", Share: -1})
		w.repo, err = repo.Clone(ctx, w.repo.Remote, dir, "", gitSays(words, say))
		return w, err
	}
	return w, nil
}

// local compares two commits of a repository on this computer.
func (a *app) local(ctx context.Context, args []string) (work, error) {
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return work{}, err
	}
	w := work{repo: repo.Repo{Dir: dir}, mr: model.MR{Project: dir, Title: fmt.Sprintf("%s: %s to %s", filepath.Base(dir), args[1], args[2])}}
	if w.mr.Base, err = w.repo.Resolve(ctx, args[1]); err != nil {
		return work{}, err
	}
	if w.mr.Head, err = w.repo.Resolve(ctx, args[2]); err != nil {
		return work{}, err
	}
	w.review, err = flow.Load(ctx, w.mr, w.repo, a.store)
	return a.ready(ctx, w, err)
}

// since shows what changed after the review, or the whole change again.
func (a *app) since(ctx context.Context, on bool) {
	w := a.work
	i, _ := a.home.Item(w.mr.Project, w.mr.IID)
	if on && i.Mark == nil {
		return
	}
	a.open(ctx, "Comparing versions", func(ctx context.Context, _ func(kit.Progress)) (work, error) {
		var err error
		if on {
			w.review, err = flow.Since(ctx, w.mr, i.Mark.Head, i.Mark.Base, w.repo, a.store)
		} else {
			w.review, err = flow.Load(ctx, w.mr, w.repo, a.store)
		}
		return a.ready(ctx, w, err)
	})
}

// ready gets a change that was read ready to look around in.
func (a *app) ready(ctx context.Context, w work, err error) (work, error) {
	if err != nil {
		return work{}, err
	}
	c := w.review.Change
	code, err := newWorld(ctx, c.MR, w.repo, a.store.Lender(c.MR))
	if err != nil {
		return work{}, err
	}
	files := make([]diff.File, len(c.Files))
	for i, f := range c.Files {
		files[i] = f.File
	}
	w.chat = ask.New(c.MR, files, c.Since, &chatWorld{code, a.store}, a.store, func(v ask.View) { a.tell(askui.State{View: v}) })
	w.browse, w.said, w.marking = browse.New(c.MR, files, code), review.About{}, false
	return w, nil
}
