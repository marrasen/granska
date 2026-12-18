package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/flow/home"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/ui/kit"
	"github.com/marrasen/granska/internal/ui/start"
)

// tokenFile is where the token for a server is kept.
func (a *app) tokenFile(base string) string { return lab.TokenFile(a.store.Dir, base) }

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
	l, err := lab.New(server, token)
	if err != nil {
		return err
	}
	h, err := home.New(server, l, a.store, time.Now)
	if err != nil {
		return err
	}
	a.setShared(h, l)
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
		a.openMR(in.Address, in.Token)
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
		l, err := lab.New(server, token)
		if err == nil {
			_, err = l.MyID(ctx)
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
				a.state.Error, a.state.NeedToken = err.Error(), a.state.NeedToken || lab.Refused(err)
				_ = a.refresh(ctx)
				return
			}
			a.state.NeedToken, a.state.Change, a.screen = false, false, ""
			a.front()
			a.checkToken(context.WithoutCancel(ctx), in.Token != "")
		}
	})
}
