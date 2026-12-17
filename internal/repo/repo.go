// Package repo keeps a bare clone of a project and the folders checked out from it. Nothing else runs git.
package repo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/proc"
)

// Repo is a bare clone of our own. The user's checkouts are never touched.
type Repo struct {
	Dir      string
	Progress func(string) // gets git's own words on how far a download is; may be nil
}

// safe turns off what a repository or a setting could make git run, and what Windows can't do.
var safe = []string{
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.symlinks=false", "-c", "core.longpaths=true",
	"-c", "core.autocrlf=false", "-c", "submodule.recurse=false", "-c", "protocol.ext.allow=never",
}

// openssh matches a command that is OpenSSH's own ssh, which takes the options below. PuTTY's plink doesn't.
var openssh = regexp.MustCompile(`(?i)^\s*("[^"]*[/\\]ssh(\.exe)?"|'[^']*[/\\]ssh(\.exe)?'|(\S*[/\\])?ssh(\.exe)?)(\s|$)`)

// fetch runs git with the user's own settings, to reach the server. Nobody sees a question ssh may ask, such as for a
// passphrase, so ssh is told to fail instead. Whatever else goes silent is stopped after quiet.
func fetch(ctx context.Context, quiet time.Duration, progress func(string), args ...string) error {
	s := proc.Spec{Kind: proc.GitFetch, Path: "git", Quiet: quiet, Progress: progress,
		Args: append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.longpaths=true"}, args...)}
	command := os.Getenv("GIT_SSH_COMMAND")
	if command == "" {
		own, _ := proc.Run(ctx, proc.Spec{Kind: proc.GitFetch, Dir: os.TempDir(), Path: "git", Args: []string{"config", "core.sshCommand"}})
		command = strings.TrimSpace(string(own))
	}
	if own := os.Getenv("GIT_SSH"); command == "" && own != "" {
		command = `"` + filepath.ToSlash(own) + `"` // a program's path, where the other two are shell commands
	} else if command == "" {
		command = "ssh"
	}
	if openssh.MatchString(command) {
		s.Env = []string{"GIT_SSH_COMMAND=" + command + " -o BatchMode=yes -o ConnectTimeout=15"}
	}
	_, err := proc.Run(ctx, s)
	return err
}

// Reach finds out in a moment whether git gets in at address, before a download that may take minutes.
func Reach(ctx context.Context, address string) error {
	return fetch(ctx, 30*time.Second, nil, "ls-remote", "--quiet", "--", address, "HEAD")
}

// silence is how long a download may say nothing. Git reports at least every few seconds while data comes.
const silence = 2 * time.Minute

func local(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: dir, Path: "git", Args: append(append([]string{}, safe...), args...)})
}

// Clone makes a bare clone in dir. A checkout the user has saves the download when reference names it. It is only
// read, and shares no files with the clone, so deleting the clone can't touch it.
func Clone(ctx context.Context, address, dir, reference string, progress func(string)) (Repo, error) {
	r := Repo{dir, progress}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return r, err
	}
	args := []string{"clone", "--progress", "--bare", "--no-hardlinks"}
	if reference != "" {
		args = append(args, "--reference", reference, "--dissociate")
	}
	return r, fetch(ctx, silence, progress, append(args, "--", address, dir)...)
}

var sha = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// Fetch gets commits by their full names. GitLab still hands them out after it has deleted a merge request's refs. A
// ref of our own keeps each from git's clean-up.
func (r Repo) Fetch(ctx context.Context, commits ...string) error {
	args := []string{"--git-dir", r.Dir, "fetch", "--progress", "--no-tags", "origin"}
	n := len(args)
	for _, c := range commits {
		if !sha.MatchString(c) {
			return fmt.Errorf("%q is not a commit's full name", c)
		}
		if !r.Has(ctx, c) {
			args = append(args, c+":refs/granska/"+c)
		} else if _, err := local(ctx, r.Dir, "update-ref", "refs/granska/"+c, c); err != nil {
			return err
		}
	}
	if len(args) == n {
		return nil
	}
	return fetch(ctx, silence, r.Progress, args...)
}

// Has reports whether a commit is here already.
func (r Repo) Has(ctx context.Context, commit string) bool {
	_, err := local(ctx, r.Dir, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// hostile are files that make a language server run programs. They are left out of every checkout.
var hostile = map[string]bool{".phpantom.toml": true}

// Checkout puts a commit's files in dir, or moves dir to that commit.
func (r Repo) Checkout(ctx context.Context, dir, commit string) error {
	if !sha.MatchString(commit) {
		return fmt.Errorf("%q is not a commit's full name", commit)
	}
	var err error
	if _, gone := os.Stat(filepath.Join(dir, ".git")); gone != nil {
		_, err = local(ctx, r.Dir, "worktree", "add", "--quiet", "--force", "--detach", dir, commit)
	} else {
		_, err = local(ctx, dir, "checkout", "--quiet", "--force", "--detach", commit)
	}
	if err != nil {
		return err
	}
	files, err := r.Files(ctx, commit)
	if err != nil {
		return err
	}
	for _, f := range files {
		if hostile[strings.ToLower(path.Base(f))] {
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(f))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Remove deletes a checkout. On Windows that fails while a program runs in it.
func (r Repo) Remove(ctx context.Context, dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_, err := local(ctx, r.Dir, "worktree", "prune")
	return err
}

// Files are the paths of all files in a commit.
func (r Repo) Files(ctx context.Context, commit string) ([]string, error) {
	b, err := local(ctx, r.Dir, "ls-tree", "-r", "-z", "--name-only", commit)
	return split(b), err
}

// Diff is git's description of what changed between two commits: the files, then the hunks without context. Renames
// are found as GitLab finds them, so line numbers agree.
func (r Repo) Diff(ctx context.Context, base, head string) ([]byte, error) {
	if !sha.MatchString(base) || !sha.MatchString(head) {
		return nil, fmt.Errorf("%q and %q are not two commits' full names", base, head)
	}
	return local(ctx, r.Dir, "diff", "-U0", "--raw", "-z", "--patch", "--full-index", "--find-renames=30%", "--no-ext-diff", "--no-textconv", "--no-color", base, head)
}

// Changed are the paths of the files that differ between two commits and exist in head.
func (r Repo) Changed(ctx context.Context, base, head string) ([]string, error) {
	if !sha.MatchString(base) || !sha.MatchString(head) {
		return nil, fmt.Errorf("%q and %q are not two commits' full names", base, head)
	}
	b, err := local(ctx, r.Dir, "diff", "--name-only", "-z", "--diff-filter=d", "--no-ext-diff", base, head)
	return split(b), err
}

// Texts reads files as they are in a commit, in the order asked for, without a checkout. One that isn't there is nil.
func (r Repo) Texts(ctx context.Context, commit string, files []string) ([][]byte, error) {
	if !sha.MatchString(commit) {
		return nil, fmt.Errorf("%q is not a commit's full name", commit)
	}
	var ask bytes.Buffer
	for _, f := range files {
		if strings.ContainsAny(f, "\r\n") {
			return nil, fmt.Errorf("%q: can't ask git for a name with a line break", f)
		}
		ask.WriteString(commit + ":" + f + "\n")
	}
	p, err := proc.Start(ctx, proc.Spec{Kind: proc.GitLocal, Dir: r.Dir, Path: "git", Args: append(append([]string{}, safe...), "cat-file", "--batch")})
	if err != nil {
		return nil, err
	}
	defer p.Stop()
	go func() { // beside the reading, or both sides could wait for the other to empty a full pipe
		_, _ = p.In.Write(ask.Bytes())
		_ = p.In.Close()
	}()
	in := bufio.NewReaderSize(p.Out, 1<<16)
	out := make([][]byte, 0, len(files))
	for _, f := range files {
		head, err := in.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %s", f, err, p.Complaint())
		}
		if strings.HasSuffix(head, " missing\n") {
			out = append(out, nil)
			continue
		}
		var name, kind string
		var size int64
		if _, err := fmt.Sscanf(head, "%s %s %d\n", &name, &kind, &size); err != nil {
			return nil, fmt.Errorf("%s: git answered %q", f, head)
		}
		b := make([]byte, size+1) // and the line break after it
		if _, err := io.ReadFull(in, b); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, b[:size])
	}
	return out, nil
}

func split(b []byte) []string {
	var out []string
	for f := range bytes.SplitSeq(b, []byte{0}) {
		if len(f) > 0 {
			out = append(out, string(f))
		}
	}
	return out
}
