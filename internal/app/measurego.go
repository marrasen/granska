package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/marrasen/granska/internal/app/change"
	"github.com/marrasen/granska/internal/app/lab"
	"github.com/marrasen/granska/internal/gitlab"
	"github.com/marrasen/granska/internal/keyseal"
	"github.com/marrasen/granska/internal/probe"
	"github.com/marrasen/granska/internal/store"
)

// MeasureGo tries granska's own Go engine on a merge request, with the token and the folder the window was given. It
// writes what it finds to w, and shows on live, which may be nil, what it is doing.
func MeasureGo(ctx context.Context, address string, w, live io.Writer) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	a := &app{store: store.Store{Dir: filepath.Join(dir, "granska")}}
	if a.settings, err = a.store.Settings(); err != nil {
		return err
	}
	base, project, iid, err := gitlab.ParseMR(address)
	if err != nil {
		return err
	}
	token, err := keyseal.Read(a.tokenFile(base))
	if err != nil {
		return err
	}
	if token == "" || a.settings.Folder == "" {
		return errors.New("open a merge request of this project in the window first, so that granska has the token and the clone")
	}
	l, err := lab.New(base, token)
	if err != nil {
		return err
	}
	got, err := change.Fetch(ctx, l, project, iid, token, a.settings.Folder)
	if err != nil {
		return err
	}
	mr, r := got.MR, got.Repo
	r.Progress = nil
	self, err := os.Executable()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp(strings.TrimSuffix(r.Dir, filepath.Base(r.Dir)), "measure-")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "granska's own Go engine\n")
	return errors.Join(probe.Go(ctx, r, mr.Base, mr.Head, self, work, w, live), os.RemoveAll(work))
}
