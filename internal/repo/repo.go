// Package repo keeps a bare clone of a project and the folders checked out from it. Nothing else runs git.
package repo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/proc"
)

// Remote is where a clone comes from. With a token git goes over https and needs no key. Without one it gets in as the
// user's own git does.
type Remote struct{ Address, Token string }

// Repo is a bare clone of our own, or a repository of the user's that is only read, apart from [Repo.Before].
type Repo struct {
	Dir      string
	Remote   Remote
	Progress func(string) // gets git's own words on how far a download is; may be nil
}

// safe turns off what a repository or a setting could make git run, and what Windows can't do.
var safe = []string{
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.symlinks=false", "-c", "core.longpaths=true",
	"-c", "core.autocrlf=false", "-c", "submodule.recurse=false", "-c", "protocol.ext.allow=never",
}

// openssh matches a command that is OpenSSH's own ssh, which takes the options below. PuTTY's plink doesn't.
var openssh = regexp.MustCompile(`(?i)^\s*("[^"]*[/\\]ssh(\.exe)?"|'[^']*[/\\]ssh(\.exe)?'|(\S*[/\\])?ssh(\.exe)?)(\s|$)`)

// login is the settings that let git in with the token. They go in its environment, where other users can't see them as
// they could a command line, and name the server, so that git sends the token to no other.
func (r Remote) login() ([]string, error) {
	u, err := url.Parse(r.Address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("%q is not an address a token is for", r.Address)
	}
	return settings([][2]string{
		{"http." + u.Scheme + "://" + u.Host + "/.extraHeader", "Authorization: " + r.Basic()},
		{"http.followRedirects", "false"},
		{"credential.helper", ""}, // none of the user's, which could open a window to ask
		// A user's own rule may turn https into ssh, as is common for Go's private modules. The longest rule wins.
		{"url." + r.Address + ".insteadOf", r.Address},
	}), nil
}

// Basic is the token as a web server's login.
func (r Remote) Basic() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+r.Token))
}

// LetIn is the environment in which a program that runs git, such as go, gets in with the token to the repositories on the
// same server whose paths start with one of groups, such as "team". Others it reaches with the user's own settings.
func (r Remote) LetIn(groups []string) ([]string, error) {
	u, err := url.Parse(r.Address)
	if err != nil || u.Scheme != "https" || u.Host == "" || r.Token == "" {
		return nil, fmt.Errorf("no token for %q", r.Address)
	}
	at := "https://" + u.Host + "/"
	all := [][2]string{{"http." + at + ".extraHeader", "Authorization: " + r.Basic()}, {"http." + at + ".followRedirects", "false"}}
	for _, g := range groups {
		all = append(all, [2]string{"url." + at + g + "/.insteadOf", at + g + "/"})
	}
	return settings(all), nil
}

// settings are git settings as an environment, where they win over those in files.
func settings(all [][2]string) []string {
	env := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(all))}
	for i, s := range all {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, s[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, s[1]))
	}
	return env
}

// ssh is the setting that has ssh fail where it would ask something, such as for a passphrase, since nobody sees it.
func ssh(ctx context.Context) []string {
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
		return []string{"GIT_SSH_COMMAND=" + command + " -o BatchMode=yes -o ConnectTimeout=15"}
	}
	return nil
}

// ErrToken is the answer to a token that may not read code.
var ErrToken = errors.New("GitLab rejected git's access with this token. It needs the read_repository scope, or Code: Download on a fine-grained token")

// fetch runs git with the user's own settings, to reach the server. It is stopped once it says nothing for quiet.
func (r Remote) fetch(ctx context.Context, quiet time.Duration, progress func(string), args ...string) error {
	s := proc.Spec{Kind: proc.GitFetch, Path: "git", Quiet: quiet, Progress: progress,
		Args: append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.longpaths=true"}, args...)}
	if r.Token != "" {
		var err error
		if s.Env, err = r.login(); err != nil {
			return err
		}
	} else {
		s.Env = ssh(ctx)
	}
	_, err := proc.Run(ctx, s)
	if err != nil && r.Token != "" && (strings.Contains(err.Error(), "could not read Username") || strings.Contains(err.Error(), "Authentication failed")) {
		return ErrToken
	}
	return err
}

// phase is a line of git's progress: what it does, how much of it is done, and for a download how much came and how fast.
var phase = regexp.MustCompile(`^(?:remote: )?([A-Z][a-z]+ [a-z]+): +(\d+)% \(\d+/\d+\)(?:, ([\d.]+ \w+) \| ([\d.]+ \w+/s))?`)

// Phase reads a line of git's progress. It is false for a line that tells no share, or is cut short.
func Phase(line string) (what, count string, share float32, ok bool) {
	m := phase.FindStringSubmatch(line)
	if m == nil {
		return "", "", 0, false
	}
	n, _ := strconv.Atoi(m[2])
	if count = m[2] + "%"; m[3] != "" {
		count += ", " + m[3] + " at " + m[4]
	}
	return m[1], count, float32(n) / 100, true
}

// Reach finds out in a moment whether git gets in, before a download that may take minutes.
func Reach(ctx context.Context, r Remote) error {
	return r.fetch(ctx, 30*time.Second, nil, "ls-remote", "--quiet", "--", r.Address, "HEAD")
}

// silence is how long a download may say nothing. Git reports at least every few seconds while data comes.
const silence = 2 * time.Minute

func local(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: dir, Path: "git", Args: append(append([]string{}, safe...), args...)})
}

// Clone makes a bare clone in dir. A checkout the user has saves the download when reference names it. It is only
// read, and shares no files with the clone, so deleting the clone can't touch it.
func Clone(ctx context.Context, from Remote, dir, reference string, progress func(string)) (Repo, error) {
	r := Repo{dir, from, progress}
	part := dir + ".part" // moved into place once whole, so a clone cut short is never taken for one
	if err := errors.Join(os.MkdirAll(filepath.Dir(dir), 0o755), os.RemoveAll(part)); err != nil {
		return r, err
	}
	args := []string{"clone", "--progress", "--bare", "--no-hardlinks"}
	if reference != "" {
		args = append(args, "--reference", reference, "--dissociate")
	}
	if err := from.fetch(ctx, silence, progress, append(args, "--", from.Address, part)...); err != nil {
		return r, errors.Join(err, os.RemoveAll(part))
	}
	return r, os.Rename(part, dir)
}

// Share is a clone in dir of a repository on this computer that borrows its content, so that checkouts can be made
// without a change to the repository itself. One made before sees new commits too, and is used again.
func (r Repo) Share(ctx context.Context, dir string) (Repo, error) {
	if _, err := local(ctx, dir, "rev-parse", "--git-dir"); err == nil {
		return Repo{Dir: dir}, nil
	}
	if err := errors.Join(os.RemoveAll(dir), os.MkdirAll(filepath.Dir(dir), 0o755)); err != nil {
		return r, err
	}
	_, err := local(ctx, r.Dir, "clone", "--quiet", "--bare", "--shared", "--no-tags", "--", r.Dir, dir)
	return Repo{Dir: dir}, err
}

var sha = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// Fetch gets commits by their full names. GitLab still hands them out after it has deleted a merge request's refs. A
// ref of our own keeps each from git's clean-up. A repository without a Remote is the user's own, and nothing is done to it.
func (r Repo) Fetch(ctx context.Context, commits ...string) error {
	if r.Remote.Address == "" {
		return nil
	}
	args := []string{"--git-dir", r.Dir, "fetch", "--progress", "--no-tags", "--", r.Remote.Address}
	n := len(args)
	for _, c := range commits {
		if !sha.MatchString(c) {
			return fmt.Errorf("%q isn't a full commit hash", c)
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
	return r.Remote.fetch(ctx, silence, r.Progress, args...)
}

// Resolve is the full name of the commit that a name such as main or HEAD~2 stands for.
func (r Repo) Resolve(ctx context.Context, name string) (string, error) {
	b, err := local(ctx, r.Dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("commit %q not found in %s", name, r.Dir)
	}
	return strings.TrimSpace(string(b)), nil
}

// Before is the commit before one: its first parent. A first commit has none, so it gets an empty commit to be compared
// with. That one is made here, the same each time, and git throws it away in time, as nothing refers to it.
func (r Repo) Before(ctx context.Context, commit string) (string, error) {
	if parent, err := r.Resolve(ctx, commit+"^"); err == nil {
		return parent, nil
	}
	if _, err := r.Resolve(ctx, commit); err != nil {
		return "", err
	}
	tree, err := local(ctx, r.Dir, "mktree") // with nothing in, it is the empty tree
	if err != nil {
		return "", err
	}
	when := "1970-01-01T00:00:00Z"
	b, err := proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: r.Dir, Path: "git",
		Env: []string{"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when},
		Args: append(append([]string{}, safe...), "-c", "user.name=granska", "-c", "user.email=granska", "commit-tree", "--no-gpg-sign",
			"-m", "Nothing yet", strings.TrimSpace(string(tree)))})
	return strings.TrimSpace(string(b)), err
}

// Has reports whether a commit is here already.
func (r Repo) Has(ctx context.Context, commit string) bool {
	_, err := local(ctx, r.Dir, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// hostile are files that make a language server run programs. They are left out of every checkout.
var hostile = map[string]bool{".phpantom.toml": true}

// At is the commit that a checkout is at, or nothing if dir has none.
func (r Repo) At(ctx context.Context, dir string) string {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil { // git would look for one further up
		return ""
	}
	b, _ := local(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
	return strings.TrimSpace(string(b))
}

// Checkout puts a commit's files in dir, or moves dir to that commit.
func (r Repo) Checkout(ctx context.Context, dir, commit string) error {
	if !sha.MatchString(commit) {
		return fmt.Errorf("%q isn't a full commit hash", commit)
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	if err == nil {
		_, err = local(ctx, dir, "checkout", "--quiet", "--force", "--detach", commit)
	}
	if err != nil { // there is none, or it can't be mended, as when the clone was made anew
		if err := r.Remove(ctx, dir); err != nil {
			return err
		}
		if _, err := local(ctx, r.Dir, "worktree", "add", "--quiet", "--force", "--detach", dir, commit); err != nil {
			return err
		}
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
		return nil, fmt.Errorf("%q and %q aren't full commit hashes", base, head)
	}
	return local(ctx, r.Dir, "diff", "-U0", "--raw", "--no-abbrev", "-z", "--patch", "--find-renames=30%", "--no-ext-diff", "--no-textconv", "--no-color", base, head)
}

// Patch is the difference between two commits as people read it.
func (r Repo) Patch(ctx context.Context, base, head string) ([]byte, error) {
	if !sha.MatchString(base) || !sha.MatchString(head) {
		return nil, fmt.Errorf("%q and %q aren't full commit hashes", base, head)
	}
	return local(ctx, r.Dir, "diff", "--find-renames=30%", "--no-ext-diff", "--no-textconv", "--no-color", base, head)
}

// Changed are the paths of the files that differ between two commits and exist in head.
func (r Repo) Changed(ctx context.Context, base, head string) ([]string, error) {
	if !sha.MatchString(base) || !sha.MatchString(head) {
		return nil, fmt.Errorf("%q and %q aren't full commit hashes", base, head)
	}
	b, err := local(ctx, r.Dir, "diff", "--name-only", "-z", "--diff-filter=d", "--no-ext-diff", base, head)
	return split(b), err
}

// Commits are those that head has and base doesn't, the newest first, up to 500.
func (r Repo) Commits(ctx context.Context, base, head string) ([]model.Commit, error) {
	if !sha.MatchString(base) || !sha.MatchString(head) {
		return nil, fmt.Errorf("%q and %q aren't full commit hashes", base, head)
	}
	b, err := local(ctx, r.Dir, "log", "-z", "-n", "500", "--no-color", "--format="+logFormat, base+".."+head)
	return commits(b), err
}

const logFormat = "%H%n%aI%n%an%n%s"

func commits(b []byte) []model.Commit {
	var out []model.Commit
	for _, c := range split(b) {
		if p := strings.SplitN(c, "\n", 4); len(p) == 4 {
			at, _ := time.Parse(time.RFC3339, p[1])
			out = append(out, model.Commit{SHA: p[0], At: at, Author: p[2], Title: p[3]})
		}
	}
	return out
}

// History is the commits up to commit that changed a file, the newest first, following it where it was renamed.
func (r Repo) History(ctx context.Context, commit, file string) ([]model.Commit, error) {
	if !sha.MatchString(commit) || strings.ContainsAny(file, "\n\r") {
		return nil, fmt.Errorf("invalid file %q or commit %q", file, commit)
	}
	b, err := local(ctx, r.Dir, "log", "-z", "-n", "300", "--follow", "--no-color", "--format="+logFormat, commit, "--", file)
	return commits(b), err
}

// Blame says which commit last changed each line of a file at commit. No filter of the repository's own runs.
func (r Repo) Blame(ctx context.Context, commit, file string) (model.Blame, error) {
	var bl model.Blame
	if !sha.MatchString(commit) || strings.ContainsAny(file, "\n\r") {
		return bl, fmt.Errorf("invalid file %q or commit %q", file, commit)
	}
	b, err := local(ctx, r.Dir, "blame", "--porcelain", "--no-textconv", commit, "--", file)
	if err != nil {
		return bl, err
	}
	index, at := map[string]int{}, -1
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "\t") { // a line of the file itself
			continue
		}
		head := strings.Fields(line)
		if len(head) >= 3 && sha.MatchString(head[0]) {
			n, err := strconv.Atoi(head[2])
			if err != nil || n < 1 || n > 1<<24 {
				return bl, fmt.Errorf("unexpected git blame output: %q", line)
			}
			i, seen := index[head[0]]
			if !seen {
				i = len(bl.Commits)
				index[head[0]] = i
				bl.Commits = append(bl.Commits, model.Commit{SHA: head[0]})
			}
			for len(bl.Of) < n {
				bl.Of = append(bl.Of, -1)
			}
			bl.Of[n-1], at = i, i
			continue
		}
		if at < 0 {
			continue
		}
		c := &bl.Commits[at]
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "author":
			c.Author = value
		case "author-time":
			if s, err := strconv.ParseInt(value, 10, 64); err == nil {
				c.At = time.Unix(s, 0)
			}
		case "summary":
			c.Title = value
		}
	}
	return bl, nil
}

// tooLarge is the size from which a file is left out of Texts.
const tooLarge = 4 << 20

// Texts reads files as they are in a commit, in the order asked for, without a checkout. One that isn't there, isn't a
// file, is larger than 4 MB or has a line break in its name, which git can't be asked for, is nil.
func (r Repo) Texts(ctx context.Context, commit string, files []string) ([][]byte, error) {
	if !sha.MatchString(commit) {
		return nil, fmt.Errorf("%q isn't a full commit hash", commit)
	}
	var ask bytes.Buffer
	for _, f := range files {
		if !strings.ContainsAny(f, "\r\n") {
			ask.WriteString(commit + ":" + f + "\n")
		}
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
		if strings.ContainsAny(f, "\r\n") {
			out = append(out, nil)
			continue
		}
		head, err := in.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %s", f, err, p.Complaint())
		}
		if strings.HasSuffix(head, " missing\n") || strings.HasSuffix(head, " submodule\n") {
			out = append(out, nil)
			continue
		}
		var name, kind string
		var size int64
		if _, err := fmt.Sscanf(head, "%s %s %d\n", &name, &kind, &size); err != nil {
			return nil, fmt.Errorf("%s: unexpected git output %q", f, head)
		}
		if size > tooLarge || kind != "blob" {
			if _, err := in.Discard(int(size + 1)); err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			out = append(out, nil)
			continue
		}
		b := make([]byte, size+1) // and the line break after it
		if _, err := io.ReadFull(in, b); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, b[:size])
	}
	return out, nil
}

// Grep finds a text in a commit's files: up to most places, and whether there are more. Capitals count only if the text has
// some. Files that aren't text are left out.
func (r Repo) Grep(ctx context.Context, commit, text string, most int) (found []model.Match, more bool, err error) {
	if !sha.MatchString(commit) {
		return nil, false, fmt.Errorf("%q isn't a full commit hash", commit)
	}
	args := append(append([]string{}, safe...), "grep", "-n", "--column", "-I", "-F", "-z", "--no-color", "--full-name")
	if strings.ToLower(text) == text {
		args = append(args, "-i")
	}
	p, err := proc.Start(ctx, proc.Spec{Kind: proc.GitLocal, Dir: r.Dir, Path: "git", Args: append(args, "-e", text, commit, "--")})
	if err != nil {
		return nil, false, err
	}
	defer p.Stop()
	stop := context.AfterFunc(ctx, p.Stop)
	defer stop()
	in := bufio.NewReaderSize(p.Out, 1<<16)
	for {
		// Each is the commit, a colon and the path, the line, the column and the text, with a zero byte between.
		var parts [3]string
		for i := range parts {
			s, err := in.ReadString(0)
			if err == io.EOF && i == 0 && s == "" {
				if why := p.Complaint(); why != "" && ctx.Err() == nil {
					return nil, false, errors.New(why)
				}
				return found, false, ctx.Err()
			}
			if err != nil {
				return nil, false, errors.Join(ctx.Err(), err)
			}
			parts[i] = strings.TrimSuffix(s, "\x00")
		}
		line, err := in.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, false, errors.Join(ctx.Err(), err)
		}
		if len(found) == most {
			return found, true, nil
		}
		at := model.Spot{Path: strings.TrimPrefix(parts[0], commit+":"), Len: len(text)}
		at.Line, _ = strconv.Atoi(parts[1])
		at.Col, _ = strconv.Atoi(parts[2])
		at.Line, at.Col = at.Line-1, at.Col-1
		line = strings.TrimRight(line, "\r\n")
		if at.Col < 0 || at.Col > len(line) {
			at.Col, at.Len = 0, 0
		}
		at.Len = min(at.Len, len(line)-at.Col)
		found = append(found, model.Match{At: at, Text: line})
	}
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
