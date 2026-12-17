package servers

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/proc"
)

// GoTools is what it takes to look things up in one project's Go code.
type GoTools struct {
	Need    string // the Go that its go.mod asks for
	Root    string // the Go it is read with
	modules string // where the user's Go keeps the modules it has fetched
}

// GoTools finds the tools for the project whose go.mod is in dir. It may fetch a newer Go.
func (d Dir) GoTools(ctx context.Context, dir string) (t GoTools, err error) {
	t.Need = goLine(filepath.Join(dir, "go.mod"))
	if err := os.MkdirAll(string(d), 0o755); err != nil {
		return t, err
	}
	var wait sync.WaitGroup
	var err2 error
	wait.Go(func() { t.Root, err = d.Go(ctx, t.Need) })
	wait.Go(func() { // lookups ignore the user's go settings, so they are told
		var out []byte
		out, err2 = proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: string(d), Path: "go", Args: []string{"env", "GOMODCACHE"}})
		t.modules = strings.TrimSpace(string(out))
	})
	wait.Wait()
	return t, errors.Join(err, err2)
}

func (t GoTools) path() string {
	return "PATH=" + filepath.Join(t.Root, "bin") + string(filepath.ListSeparator) + os.Getenv("PATH")
}

// Server starts granska's own Go server. self is granska's program.
func (t GoTools) Server(self string) proc.Spec {
	return proc.Spec{Kind: proc.GoLookup, Path: self, Args: []string{"goserver"}, Env: []string{"GOMODCACHE=" + t.modules, t.path()}}
}

// Fetch downloads the modules that the go.mod in dir names and this computer lacks, as the user's own go would. env may let
// it in to a server whose modules are private, and host is that server's name.
func (t GoTools) Fetch(ctx context.Context, dir, host string, env []string, progress func(string)) error {
	own, err := proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: os.TempDir(), Path: "go", Args: []string{"env", "GOPRIVATE"}})
	if err != nil {
		return err
	}
	private := strings.Trim(strings.TrimSpace(string(own))+","+host, ",")
	_, err = proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: dir, Path: filepath.Join(t.Root, "bin", exe("go")), Args: []string{"mod", "download", "-x"},
		Env: append([]string{t.path(), "GOPRIVATE=" + private}, env...), Progress: modules(progress), Quiet: 2 * time.Minute})
	if err != nil { // after all that it did, go says what went wrong
		if _, why, ok := strings.Cut(err.Error(), "\ngo: "); ok {
			return errors.New(why)
		}
	}
	return err
}

// modules passes on the names of the modules in what go says it does.
func modules(say func(string)) func(string) {
	return func(line string) {
		_, at, ok := strings.Cut(line, "# get https://")
		at, _, _ = strings.Cut(at, "?")
		at, _, _ = strings.Cut(at, "/@v/")
		if ok && !strings.Contains(at, ": ") {
			say(strings.TrimPrefix(at, "proxy.golang.org/"))
		}
	}
}

// ModuleGroups are the first parts of the paths of the modules on host that the go.mod in dir names, such as "team" for
// git.example.com/team/log.
func ModuleGroups(dir, host string) (out []string) {
	b, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	seen := map[string]bool{}
	for _, f := range strings.Fields(string(b)) {
		rest, ok := strings.CutPrefix(f, host+"/")
		group, _, deeper := strings.Cut(rest, "/")
		if ok && deeper && !seen[group] && url.PathEscape(group) == group {
			seen[group] = true
			out = append(out, group)
		}
	}
	return out
}

// GoAuth is the setting that has go log in to a server with what self prints when it runs as "goauth". The user's own
// ways in are tried too.
func GoAuth(self string) string {
	own := os.Getenv("GOAUTH")
	if own == "" {
		own = "netrc"
	}
	return `GOAUTH="` + self + `" goauth; ` + own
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
