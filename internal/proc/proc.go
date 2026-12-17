// Package proc starts every program granska uses. Nothing else may import os/exec.
//
// The code in a merge request is hostile until somebody has read it, so no program gets the user's environment as it
// is. Each kind of program has a row in the table below: what it may see, and what is set for it.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Kind is a row of the table.
type Kind int

// The kinds of program.
const (
	// Tool is a program asked about itself, such as its version. It never runs in a merge request's folder.
	Tool Kind = iota
	// GitFetch talks to GitLab with the user's own git settings and SSH key.
	GitFetch
	// GitLocal reads and checks out code with none of the user's git settings, since a filter or hook they name would run.
	GitLocal
	// GoLookup is gopls and go list on a merge request's code: no downloads, no cgo, no other toolchain.
	GoLookup
	// GoDownload fetches modules or builds gopls, with the user's own proxy and private settings.
	GoDownload
	// Server is a language server that needs nothing but its own file: tsc and PHPantom. With no PATH it finds no npm,
	// php or composer to start.
	Server
	// Self is granska starting itself.
	Self
	// Chat is claude, with the login it keeps itself.
	Chat
	// Opener has the system open a link in the program it belongs to.
	Opener
)

// everywhere is let through for every program. Without the Windows ones, many programs there don't start at all.
var everywhere = []string{
	"HOME", "USER", "LANG", "LC_ALL", "TMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
	"SystemRoot", "SystemDrive", "windir", "USERPROFILE", "USERNAME", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "APPDATA",
	"ProgramData", "ProgramFiles", "ProgramFiles(x86)", "TEMP", "TMP", "PATHEXT", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS",
}

var ssh = []string{"SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO", "PATH", "SSH_AUTH_SOCK", "SSH_AGENT_PID", "GIT_SSH", "GIT_SSH_COMMAND"}

var table = map[Kind]struct{ through, set []string }{
	Tool:     {through: []string{"PATH"}},
	GitFetch: {through: ssh, set: []string{"GIT_TERMINAL_PROMPT=0"}},
	GitLocal: {through: []string{"PATH"}, set: []string{
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
	}},
	GoLookup: {through: []string{"PATH", "GOMODCACHE", "GOPATH", "GOCACHE"}, set: []string{
		"GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOPROXY=off", "GOENV=off", "GOFLAGS=", "GOPACKAGESDRIVER=off",
	}},
	GoDownload: {through: append([]string{"GOPROXY", "GOPRIVATE", "GONOPROXY", "GONOSUMDB", "GOSUMDB", "GOMODCACHE", "GOPATH", "GOCACHE", "GOAUTH"}, ssh...),
		set: []string{"GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOFLAGS=", "GIT_TERMINAL_PROMPT=0"}},
	Server: {},
	Chat: {through: []string{"PATH", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_GIT_BASH_PATH", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS"}, set: []string{"DISABLE_AUTOUPDATER=1"}},
	Opener: {through: []string{"PATH", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_DATA_DIRS", "DBUS_SESSION_BUS_ADDRESS"}},
	Self:   {through: []string{"PATH", "DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}},
}

// Spec is a program to start.
type Spec struct {
	Kind Kind
	Dir  string
	Path string // a program's name, looked up on the user's PATH, or an absolute path
	Args []string
	Env  []string // more settings, last, as NAME=value

	// For Run. Progress gets the last line of what the program says about itself, as it says it. With Quiet set, a
	// program that says nothing for that long is ended: it may be waiting for an answer nobody can give.
	Progress func(string)
	Quiet    time.Duration
}

// environment is what s's program sees.
func environment(s Spec, lookup func(string) (string, bool)) []string {
	row := table[s.Kind]
	var env []string
	for _, list := range [][]string{everywhere, row.through} {
		for _, name := range list {
			if v, ok := lookup(name); ok {
				env = append(env, name+"="+v)
			}
		}
	}
	// Windows looks for a program in the current folder first, which may be a merge request's.
	env = append(env, "NoDefaultCurrentDirectoryInExePath=1")
	return append(append(env, row.set...), s.Env...)
}

// Find is the full path of a program on the user's PATH.
func Find(name string) (string, error) { return exec.LookPath(name) }

func command(ctx context.Context, s Spec) (*exec.Cmd, error) {
	path, err := exec.LookPath(s.Path)
	if err != nil {
		return nil, err
	}
	c := exec.CommandContext(ctx, path, s.Args...)
	c.Dir, c.Env = s.Dir, environment(s, os.LookupEnv)
	c.WaitDelay = 2 * time.Second
	prepare(c, s.Kind)
	return c, nil
}

// Run runs a program to its end and returns what it printed. The error holds the end of what it complained about. When
// ctx ends, so do the program and everything it started, such as git's ssh.
func Run(ctx context.Context, s Spec) ([]byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	c, err := command(ctx, s)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	complaint := &tail{said: s.Progress}
	if s.Quiet > 0 {
		t := time.AfterFunc(s.Quiet, func() { cancel(fmt.Errorf("stopped, as it said nothing for %v", s.Quiet)) })
		defer t.Stop()
		complaint.said = func(line string) {
			t.Reset(s.Quiet)
			if s.Progress != nil {
				s.Progress(line)
			}
		}
	}
	c.Stdout, c.Stderr = &out, complaint
	if err = c.Start(); err == nil {
		g := newGroup(c.Process)
		stop := context.AfterFunc(ctx, g.kill)
		err = c.Wait()
		stop()
		g.close()
	}
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return out.Bytes(), fmt.Errorf("%s %s: %w: %s", s.Path, first(s.Args), err, strings.TrimSpace(complaint.String()))
	}
	return out.Bytes(), nil
}

func first(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") {
			return a
		}
	}
	return ""
}

// Process is a program that goes on running, talked to over its input and output.
type Process struct {
	In  io.WriteCloser
	Out io.ReadCloser

	cmd       *exec.Cmd
	group     group
	complaint *tail
	done      chan struct{}
	err       error
	stop      sync.Once
}

// Start starts a program and leaves it running. It and everything it starts end with Stop, or with ctx.
func Start(ctx context.Context, s Spec) (*Process, error) {
	c, err := command(ctx, s)
	if err != nil {
		return nil, err
	}
	p := &Process{cmd: c, complaint: &tail{}, done: make(chan struct{})}
	// The pipes are our own: exec's StdoutPipe closes at Wait, which may come before the last of the output is read.
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, inR.Close(), inW.Close())
	}
	c.Stdin, c.Stdout, c.Stderr = inR, outW, p.complaint
	p.In, p.Out = inW, outR
	err = c.Start()
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		return nil, errors.Join(err, inW.Close(), outR.Close())
	}
	p.group = newGroup(c.Process)
	go func() {
		p.err = c.Wait()
		close(p.done)
	}()
	return p, nil
}

// Stop ends the program and everything it started, and waits until it is gone.
func (p *Process) Stop() {
	p.stop.Do(func() {
		p.group.kill()
		<-p.done
		p.group.close()
		_, _ = p.In.Close(), p.Out.Close()
	})
}

// Done is closed when the program has ended.
func (p *Process) Done() <-chan struct{} { return p.done }

// Complaint is the end of what the program wrote to its error output.
func (p *Process) Complaint() string { return strings.TrimSpace(p.complaint.String()) }

// Memory is what the program and everything it started hold in memory now, in bytes.
func (p *Process) Memory() int64 { return treeMemory(p.cmd.Process.Pid) }

// OwnMemory is what granska itself holds in memory, in bytes.
func OwnMemory() int64 { return treeMemory(os.Getpid()) }

// tail keeps the last few kilobytes written to it, and passes on the last line.
type tail struct {
	mu   sync.Mutex
	b    []byte
	said func(string)
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - 4096; n > 0 {
		t.b = append(t.b[:0], t.b[n:]...)
	}
	if t.said != nil {
		lines := strings.FieldsFunc(string(t.b), func(r rune) bool { return r == '\n' || r == '\r' })
		if len(lines) > 0 {
			t.said(strings.TrimSpace(lines[len(lines)-1]))
		}
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	// A line of progress is written over and over, with a carriage return between. Only its last state counts.
	var b strings.Builder
	for line := range strings.Lines(strings.ReplaceAll(string(t.b), "\r\n", "\n")) {
		line = strings.TrimRight(line, "\r\n")
		b.WriteString(line[strings.LastIndexByte(line, '\r')+1:] + "\n")
	}
	return b.String()
}

// process is one line of the system's process list.
type process struct {
	parent int
	memory int64
}

// sumTree adds up root and everything below it.
func sumTree(all map[int]process, root int) int64 {
	below := map[int][]int{}
	for pid, p := range all {
		below[p.parent] = append(below[p.parent], pid)
	}
	var sum int64
	seen := map[int]bool{}
	var walk func(int)
	walk = func(pid int) {
		if seen[pid] {
			return
		}
		seen[pid] = true
		sum += all[pid].memory
		for _, c := range below[pid] {
			walk(c)
		}
	}
	walk(root)
	return sum
}

// Windows reports whether this is Windows, where paths, links and locks behave in their own way.
const Windows = runtime.GOOS == "windows"
