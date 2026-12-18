package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/granska/internal/app/change"
	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/ui/kit"
)

// tokens is GitLab's page that makes a fine-grained token: a copy of the one with id, or a new one with id 0.
func tokens(server string, id int) string {
	page := server + "/-/user_settings/personal_access_tokens/granular/new"
	if id != 0 {
		page += fmt.Sprintf("?source_token_id=%d", id)
	}
	return page
}

// makeToken opens GitLab's page for a new token. With a token kept for the server, the page starts as a copy of it.
func (a *app) makeToken(ctx context.Context, server string) {
	a.apart(ctx, func() func() {
		id := 0
		if token, err := keyseal.Read(a.tokenFile(server)); err == nil && token != "" {
			if l, err := lab.New(server, token); err == nil {
				t, _ := l.Self(ctx)
				id = t.ID
			}
		}
		return func() {
			change.Link(a.client, kit.Link{URL: tokens(server, id), Sure: true}, a.settings.Server, func(t kit.Told) { a.say(t) })
		}
	})
}

// checkToken asks GitLab about the token, and tells if it runs out soon. With all, it also tells what it may not do.
func (a *app) checkToken(ctx context.Context, all bool) {
	l := a.lab
	if l == nil {
		return
	}
	a.apart(ctx, func() func() {
		t, err := l.Self(ctx)
		return func() {
			if err == nil && l == a.lab {
				if told, ok := tokenNotice(l.Server, t, all, time.Now()); ok {
					a.say(told)
				}
			}
		}
	})
}

// tokenNotice is what to tell about a token, if anything.
func tokenNotice(server string, t gitlab.Token, all bool, now time.Time) (kit.Told, bool) {
	var told kit.Told
	if end, err := time.Parse(time.DateOnly, t.Expires); err == nil && end.Sub(now) < 14*24*time.Hour {
		told = kit.Told{Title: "The token expires on " + end.Format("2 January"), Kind: widget.ToastWarning,
			Body: "Create a new token in GitLab, then paste it in the settings (the gear at the top right).", Button: "Create new token"}
	}
	if lacks := t.Lacks(); all && len(lacks) > 0 {
		var can, need []string
		by := map[string]int{} // GitLab's resource, to where its actions are
		for _, l := range lacks {
			can = append(can, l.For)
			for _, n := range l.Need {
				what, act, ok := strings.Cut(n, ": ")
				if i, seen := by[what]; seen && ok {
					need[i] += ", " + act
					continue
				}
				by[what] = len(need)
				need = append(need, n)
			}
		}
		told.Kind = widget.ToastWarning
		if lacks[0].For == "read" {
			told.Kind = widget.ToastError
		}
		told.Title = "The token can't " + strings.Join(can, ", ")
		told.Body, told.Button = "Create a new token with "+strings.Join(need, "; ")+".", "Create new token"
	}
	told.Do = kit.Link{URL: tokens(server, t.ID), Sure: true}
	return told, told.Title != ""
}
