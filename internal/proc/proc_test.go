package proc

import (
	"slices"
	"strings"
	"testing"
)

// A program must never see the GitLab token, and one that reads a merge request's code never the settings that make it
// run something.
func TestEnvironment(t *testing.T) {
	user := map[string]string{
		"HOME": "/home/me", "PATH": "/bin", "SSH_AUTH_SOCK": "/ssh", "GRANSKA_GITLAB_TOKEN": "secret", "ANTHROPIC_API_KEY": "secret",
		"GOFLAGS": "-toolexec=evil", "GIT_EXTERNAL_DIFF": "evil", "GIT_CONFIG_GLOBAL": "/mine", "GOPRIVATE": "example.com", "NODE_OPTIONS": "--require=evil",
	}
	lookup := func(k string) (string, bool) { v, ok := user[k]; return v, ok }
	for kind := range table {
		env := environment(Spec{Kind: kind}, lookup)
		for _, bad := range []string{"secret", "evil", "/mine"} {
			if slices.ContainsFunc(env, func(e string) bool { return strings.Contains(e, bad) }) {
				t.Errorf("kind %d sees %q: %q", kind, bad, env)
			}
		}
		if path := slices.Contains(env, "PATH=/bin"); path == (kind == Server) {
			t.Errorf("kind %d: PATH let through: %v", kind, path)
		}
		if key := slices.Contains(env, "SSH_AUTH_SOCK=/ssh"); key != (kind == GitFetch || kind == GoDownload || kind == Remote) {
			t.Errorf("kind %d: SSH agent let through: %v", kind, key)
		}
	}
}
