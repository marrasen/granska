package app

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/flow/browse"
	flow "github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/repo"
	"github.com/marrasen/granska/internal/store"
	"github.com/marrasen/granska/internal/ui/start"
)

// tokenFile is where the token for a server is kept.
func (a *app) tokenFile(base string) string {
	return filepath.Join(a.store.Dir, "token-"+url.QueryEscape(strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")))
}

func (a *app) hasToken(address string) bool {
	base, _, _, err := gitlab.ParseMR(address)
	if err != nil {
		return false
	}
	t, err := keyseal.Read(a.tokenFile(base))
	return err == nil && t != ""
}

func (a *app) openMR(ctx context.Context, in start.Open) {
	in.Address, in.Token, in.Folder = strings.TrimSpace(in.Address), strings.TrimSpace(in.Token), strings.TrimSpace(in.Folder)
	a.state.Address, a.state.Folder = in.Address, in.Folder
	base, project, iid, err := gitlab.ParseMR(in.Address)
	switch {
	case err != nil:
		a.state.Error = "That isn't a merge request's address. It looks like https://gitlab.example.com/group/project/-/merge_requests/123"
		return
	case !filepath.IsAbs(in.Folder):
		a.state.Error = "The folder needs its whole path, such as " + a.settings.Folder
		return
	}
	token := in.Token
	if token == "" {
		if token, err = keyseal.Read(a.tokenFile(base)); err != nil {
			a.state.Error, a.state.NeedToken = "The kept token can't be read: "+err.Error(), true
			return
		}
	}
	if token == "" {
		a.state.NeedToken = true
		return
	}
	a.settings = store.Settings{Folder: in.Folder, Last: in.Address}
	settings := a.settings
	a.open(ctx, func(ctx context.Context, say func(string)) (work, error) {
		if err := a.store.SetSettings(settings); err != nil {
			return work{}, err
		}
		mr, r, err := fetchMR(ctx, base, project, iid, token, settings.Folder, say, func() error {
			if in.Token == "" {
				return nil
			}
			return keyseal.Write(a.tokenFile(base), token)
		})
		if err != nil {
			return work{}, err
		}
		return a.load(ctx, mr, r)
	})
}

// fetchMR asks GitLab about a merge request and sees to it that the project is cloned in folder. It calls accepted once
// the token has got in, so that only one that works is kept.
func fetchMR(ctx context.Context, base, project string, iid int, token, folder string, say func(string), accepted func() error) (mr model.MR, r repo.Repo, err error) {
	c, err := gitlab.New(base, token, http.DefaultTransport)
	if err != nil {
		return mr, r, err
	}
	say("Asking GitLab about !" + fmt.Sprint(iid))
	p, err := c.Project(ctx, project)
	if err != nil {
		return mr, r, err
	}
	if err := accepted(); err != nil {
		return mr, r, fmt.Errorf("keeping the token: %w", err)
	}
	m, err := c.MR(ctx, p.ID, iid)
	if err != nil {
		return mr, r, err
	}
	mr = model.MR{Server: base, Project: p.Path, IID: iid, Title: m.Title, State: m.State, Author: m.Author.Name, Source: m.Source, Target: m.Target,
		URL: m.URL, Base: m.Refs.Base, Head: m.Refs.Head}
	// The path comes from the server, so it must not lead out of the folder.
	host, err := url.Parse(base)
	if err != nil || !filepath.IsLocal(filepath.FromSlash(p.Path)) {
		return mr, r, fmt.Errorf("%q can't be the name of a folder", p.Path)
	}
	dir := filepath.Join(folder, strings.ReplaceAll(host.Host, ":", "_"), filepath.FromSlash(p.Path)+".git")
	r = repo.Repo{Dir: dir, Remote: repo.Remote{Address: p.HTTP, Token: token}, Progress: func(s string) { say("Fetching !" + fmt.Sprint(iid) + ": " + s) }}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		say("Cloning " + p.Path + ", this first time")
		r, err = repo.Clone(ctx, r.Remote, dir, "", func(s string) { say("Cloning " + p.Path + ", this first time: " + s) })
		return mr, r, err
	}
	return mr, r, nil
}

// local compares two commits of a repository on this computer.
func (a *app) local(ctx context.Context, args []string) (work, error) {
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return work{}, err
	}
	r := repo.Repo{Dir: dir}
	mr := model.MR{Project: dir, Title: fmt.Sprintf("%s: %s to %s", filepath.Base(dir), args[1], args[2])}
	if mr.Base, err = r.Resolve(ctx, args[1]); err != nil {
		return work{}, err
	}
	if mr.Head, err = r.Resolve(ctx, args[2]); err != nil {
		return work{}, err
	}
	return a.load(ctx, mr, r)
}

// load reads a change, and gets ready to look around in its code.
func (a *app) load(ctx context.Context, mr model.MR, r repo.Repo) (work, error) {
	f, err := flow.Load(ctx, mr, r, a.store)
	if err != nil {
		return work{}, err
	}
	w, err := newWorld(ctx, mr, r, a.store.Lender(mr))
	if err != nil {
		return work{}, err
	}
	files := make([]diff.File, len(f.Change.Files))
	for i, c := range f.Change.Files {
		files[i] = c.File
	}
	return work{f, browse.New(mr, files, w)}, nil
}
