package repo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/granska/internal/proc"
)

// A merge request whose branch is gone is fetched by its commit, and checking it out runs nothing and leaves out what
// would make a language server run something.
func TestHostileMergeRequest(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	home, src, ran := filepath.Join(dir, "home"), filepath.Join(dir, "src"), filepath.Join(dir, "ran")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		b, err := proc.Run(ctx, proc.Spec{Kind: proc.GitLocal, Dir: src, Path: "git", Args: append([]string{"-c", "user.name=a", "-c", "user.email=a@b"}, args...)})
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	write(filepath.Join(src, "a.go"), "package a\n")
	git("init", "--quiet", "--initial-branch=main")
	git("add", ".")
	git("commit", "--quiet", "-m", "base")
	base := git("rev-parse", "HEAD")
	git("checkout", "--quiet", "-b", "mr")
	write(filepath.Join(src, "a.go"), "package a\n\nvar A = 1\n")
	write(filepath.Join(src, "sub", ".phpantom.toml"), "[phpstan]\ncommand = \"evil\"\n")
	write(filepath.Join(src, ".gitattributes"), "*.go filter=evil\n")
	git("add", ".")
	git("commit", "--quiet", "-m", "change")
	head := git("rev-parse", "HEAD")
	git("checkout", "--quiet", "main")
	git("branch", "--quiet", "-D", "mr")
	git("config", "uploadpack.allowAnySHA1InWant", "true") // as GitLab has it
	// The user's own settings name a filter and a hook, which the code's .gitattributes sets off.
	hook := "#!/bin/sh\necho ran >> '" + filepath.ToSlash(ran) + "'\n"
	write(filepath.Join(home, "hooks", "post-checkout"), hook)
	write(filepath.Join(home, "evil"), hook+"cat\n")
	write(filepath.Join(home, ".gitconfig"), "[core]\n\thooksPath = "+filepath.ToSlash(home)+"/hooks\n[filter \"evil\"]\n\tsmudge = "+filepath.ToSlash(home)+"/evil\n")

	r, err := Clone(ctx, Remote{Address: "file://" + filepath.ToSlash(src)}, filepath.Join(dir, "bare.git"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Has(ctx, head) {
		t.Fatal("the clone has the deleted branch, so this tests nothing")
	}
	if err := r.Fetch(ctx, head, base); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	for _, commit := range []string{base, head} { // made at one commit, then moved to the other
		if err := r.Checkout(ctx, tree, commit); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(tree, "a.go")); !strings.Contains(string(b), "var A") {
		t.Errorf("the checkout holds %q", b)
	}
	if _, err := os.Stat(filepath.Join(tree, "sub", ".phpantom.toml")); err == nil {
		t.Error("PHPantom's settings were left in the checkout")
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("checking out ran a program")
	}
	changed, err := r.Changed(ctx, base, head)
	if err != nil || len(changed) != 3 {
		t.Errorf("changed files: %q, %v", changed, err)
	}
	texts, err := r.Texts(ctx, head, []string{"a.go", "gone here.go", ".gitattributes"})
	if err != nil || len(texts) != 3 || string(texts[0]) != "package a\n\nvar A = 1\n" || texts[1] != nil || string(texts[2]) != "*.go filter=evil\n" {
		t.Errorf("texts: %q, %v", texts, err)
	}
	bl, err := r.Blame(ctx, head, "a.go")
	if err != nil || len(bl.Of) != 3 || bl.Commits[bl.Of[0]].Title != "base" || bl.Commits[bl.Of[2]].Title != "change" || bl.Commits[bl.Of[2]].Author != "a" {
		t.Errorf("blame: %+v, %v", bl, err)
	}
	if h, err := r.History(ctx, head, "a.go"); err != nil || len(h) != 2 || h[0].SHA != head {
		t.Errorf("history: %+v, %v", h, err)
	}
	if err := (Repo{Dir: src}).Fetch(ctx, base); err != nil || git("for-each-ref", "refs/granska") != "" {
		t.Errorf("wrote to the user's own repository, %v", err)
	}
	if b, err := r.Before(ctx, head); err != nil || b != base {
		t.Errorf("before the change: %q, %v", b, err)
	}
	first, err := r.Before(ctx, base) // the empty commit
	if c, _ := r.Changed(ctx, first, base); err != nil || len(c) != 1 || c[0] != "a.go" {
		t.Errorf("before the first commit: %q, %v", c, err)
	}
	if again, _ := r.Before(ctx, base); again != first {
		t.Errorf("the empty commit changed from %q to %q", first, again)
	}
	if err := r.Fetch(ctx, "--upload-pack=evil"); err == nil {
		t.Error("took an option for a commit")
	}
}

// The token gets git in over https, also where a rule of the user's turns https into ssh, and goes to no other server.
func TestTokenGoesToItsServerOnly(t *testing.T) {
	var asked, strays []string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { strays = append(strays, r.Header.Get("Authorization")) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, _ := r.BasicAuth()
		asked = append(asked, password)
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer server.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[url \"git@nowhere.invalid:\"]\n\tinsteadOf = "+server.URL+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Reach(context.Background(), Remote{Address: server.URL + "/a/b.git", Token: "secret"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error: %v", err)
	}
	if len(asked) != 1 || asked[0] != "secret" || len(strays) > 0 {
		t.Errorf("the server was asked with %q, another with %q", asked, strays)
	}
}

// Other programs' git gets the token for GitLab only, and past a rule of the user's that turns https into ssh.
func TestLetInToItsServerOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[url \"git@git.invalid:\"]\n\tinsteadOf = https://git.invalid/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := Remote{Address: "https://git.invalid/team/app.git", Token: "secret"}.LetIn([]string{"team"})
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		out, _ := proc.Run(context.Background(), proc.Spec{Kind: proc.GitFetch, Dir: home, Path: "git", Env: env, Args: args})
		return strings.TrimSpace(string(out))
	}
	if got := git("ls-remote", "--get-url", "https://git.invalid/team/log"); got != "https://git.invalid/team/log" {
		t.Errorf("git goes to %s", got)
	}
	for at, want := range map[string]bool{"https://git.invalid/team/log": true, "https://git.invalid.evil.invalid/team/log": false, "http://git.invalid/team/log": false} {
		if got := git("config", "--get-urlmatch", "http.extraHeader", at); (got != "") != want {
			t.Errorf("%s is sent %q", at, got)
		}
	}
}

func TestPhase(t *testing.T) {
	for line, want := range map[string]string{
		"Receiving objects:  45% (1234/2742), 12.30 MiB | 2.10 MiB/s": "Receiving objects|45%, 12.30 MiB at 2.10 MiB/s|0.45",
		"remote: Counting objects:   7% (3/42)":                       "Counting objects|7%|0.07",
		"Resolving deltas: 100% (9/9), done.":                         "Resolving deltas|100%|1",
		"Receiving objects:  4":                                       "",
		"Cloning into bare repository 'x'...":                         "",
	} {
		got := ""
		if what, count, share, ok := Phase(line); ok {
			got = fmt.Sprintf("%s|%s|%v", what, count, share)
		}
		if got != want {
			t.Errorf("%q is %q, want %q", line, got, want)
		}
	}
}
