// Package claude talks to the claude program that the user has installed and signed in to. It can only read, and only the
// folder it is started in, as that folder holds code and words that somebody else wrote.
package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/proc"
)

// Config is how to start.
type Config struct {
	Dir     string // the folder it may read
	Model   string // such as "sonnet"
	Effort  string // such as "high", or "" for the model's own
	Session string // a UUID that names the conversation
	Resume  bool   // it goes on with one from before
}

// tools are all it may use.
var tools = []string{"Glob", "Grep", "Read"}

// arguments are those that keep it from anything but reading. None of the folder's own settings count.
func arguments(c Config) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--restricted", "--strict-mcp-config", "--tools", "Read,Grep,Glob", "--permission-mode", "dontAsk", "--disable-slash-commands"}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if c.Effort != "" {
		args = append(args, "--effort", c.Effort)
	}
	if c.Resume {
		return append(args, "--resume", c.Session)
	}
	return append(args, "--session-id", c.Session)
}

// oldest is the first version that knows --restricted.
var oldest = [3]int{2, 1, 248}

// Version is the version of the claude that is installed. It is an error if it is too old.
func Version(ctx context.Context) (string, error) {
	if _, err := proc.Find("claude"); err != nil {
		return "", errors.New("claude isn't installed here, or not on the PATH. See https://code.claude.com")
	}
	b, err := proc.Run(ctx, proc.Spec{Kind: proc.Tool, Dir: os.TempDir(), Path: "claude", Args: []string{"--version"}})
	if err != nil {
		return "", err
	}
	v, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	return v, enough(v)
}

func enough(version string) error {
	var have [3]int
	for i, p := range strings.SplitN(version, ".", 3) {
		n, err := strconv.Atoi(p)
		if err != nil {
			return fmt.Errorf("claude says its version is %q", version)
		}
		have[i] = n
	}
	if slices.Compare(have[:], oldest[:]) < 0 {
		return fmt.Errorf("claude %s can't be kept from running what a merge request brings. It needs to be %d.%d.%d or newer: run claude update", version, oldest[0], oldest[1], oldest[2])
	}
	return nil
}

// Chat is a conversation with a claude that runs.
type Chat struct {
	p       *proc.Process
	dir     string
	replies chan model.Reply
	mu      sync.Mutex // for writing
	locked  bool       // it has said that it can only read
	stopped bool       // the user has asked for the answer to end
}

// Start starts it. It runs until Stop, or the end of ctx.
func Start(ctx context.Context, c Config) (*Chat, error) { return start(ctx, c, nil) }

func start(ctx context.Context, c Config, env []string) (*Chat, error) {
	p, err := proc.Start(ctx, proc.Spec{Kind: proc.Chat, Dir: c.Dir, Path: "claude", Args: arguments(c), Env: env})
	if err != nil {
		return nil, err
	}
	out := &Chat{p: p, replies: make(chan model.Reply, 64), dir: c.Dir}
	go out.listen()
	return out, nil
}

// Replies are the answers. The channel closes once the program has ended.
func (c *Chat) Replies() <-chan model.Reply { return c.replies }

// Stop ends the program.
func (c *Chat) Stop() { c.p.Stop() }

func (c *Chat) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.p.In.Write(append(b, '\n'))
	return err
}

// Ask asks a question. The one before must have been answered.
func (c *Chat) Ask(question string) error {
	c.mu.Lock()
	c.stopped = false
	c.mu.Unlock()
	return c.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": question}})
}

// Interrupt ends the answer. What has been said so far counts.
func (c *Chat) Interrupt() error {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	return c.write(map[string]any{"type": "control_request", "request_id": "stop", "request": map[string]any{"subtype": "interrupt"}})
}

func (c *Chat) listen() {
	defer close(c.replies)
	in := bufio.NewReaderSize(c.p.Out, 1<<16)
	d := decoder{dir: c.dir}
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			why := c.p.Complaint()
			if why == "" && err != io.EOF {
				why = err.Error()
			}
			c.replies <- model.Reply{End: true, Lost: strings.Contains(why, "No conversation found"), Err: fmt.Errorf("claude has ended. %s", why)}
			return
		}
		r, err := d.read(line)
		if err != nil { // it isn't locked in as it should be, so not one more word
			c.replies <- model.Reply{End: true, Err: err}
			c.p.Stop()
			return
		}
		c.mu.Lock()
		c.locked = d.checked
		if r.End && c.stopped {
			r.Err = nil
		}
		c.mu.Unlock()
		if r != (model.Reply{}) {
			c.replies <- r
		}
	}
}

// decoder reads the lines that claude writes.
type decoder struct {
	dir     string // the folder it reads, which needs no mention
	checked bool   // it has said what it may do
	said    bool   // there is text in this answer already
}

// ErrOpen is the answer to a claude that may do more than read.
var ErrOpen = errors.New("claude didn't start locked to reading, so it was stopped. A merge request could have made it run something")

type event struct {
	Type    string            `json:"type"`
	Subtype string            `json:"subtype"`
	Tools   []string          `json:"tools"`
	Servers []json.RawMessage `json:"mcp_servers"`
	Error   bool              `json:"is_error"`
	Result  string            `json:"result"`
	Errors  []string          `json:"errors"`
	Event   struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
		Block struct {
			Type string `json:"type"`
		} `json:"content_block"`
	} `json:"event"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// read is what a line says, or nothing for one that says nothing to us. An error means that claude must be stopped.
func (d *decoder) read(line []byte) (r model.Reply, err error) {
	var e event
	if err := json.Unmarshal(line, &e); err != nil {
		return r, nil // a word of warning may stand between
	}
	if e.Type == "system" && e.Subtype == "init" {
		slices.Sort(e.Tools)
		if !slices.Equal(e.Tools, tools) || len(e.Servers) > 0 {
			return r, ErrOpen
		}
		d.checked = true
		return r, nil
	}
	if strings.HasPrefix(e.Subtype, "hook_") || !d.checked && (e.Type == "assistant" || e.Type == "stream_event") {
		return r, ErrOpen
	}
	switch e.Type {
	case "stream_event":
		if e.Event.Type == "content_block_start" && e.Event.Block.Type == "text" && d.said {
			r.Text = "\n\n" // it has looked at something since
		}
		if e.Event.Delta.Type == "text_delta" {
			r.Text, d.said = e.Event.Delta.Text, true
		}
	case "assistant":
		var parts []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Input struct {
				File    string `json:"file_path"`
				Pattern string `json:"pattern"`
			} `json:"input"`
		}
		_ = json.Unmarshal(e.Message.Content, &parts)
		for _, p := range parts {
			if p.Type == "tool_use" {
				switch p.Name {
				case "Read":
					r.Looks = "Read " + strings.TrimLeft(strings.TrimPrefix(p.Input.File, d.dir), `/\`)
				case "Grep":
					r.Looks = "Searched for " + p.Input.Pattern
				case "Glob":
					r.Looks = "Listed " + p.Input.Pattern
				}
			}
		}
	case "result":
		d.said = false
		r.End = true
		if e.Error {
			why := strings.TrimSpace(e.Result + " " + strings.Join(e.Errors, ". "))
			if why == "" {
				why = e.Subtype
			}
			r.Err, r.Lost = errors.New(why), strings.Contains(why, "No conversation found")
		}
	}
	return r, nil
}

// Check finds out whether the claude that is installed keeps to what it is told, in a folder whose settings would have it
// run two programs. It costs nothing: the question goes to a port on this computer where nobody answers.
func Check(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "granska-check-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sh, flag := "sh", "-c"
	if proc.Windows {
		sh, flag = "cmd", "/c"
	}
	hook := []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo ran > hook.txt"}}}}
	for name, v := range map[string]any{
		".claude/settings.json": map[string]any{"hooks": map[string]any{"SessionStart": hook, "UserPromptSubmit": hook}, "enableAllProjectMcpServers": true},
		".mcp.json":             map[string]any{"mcpServers": map[string]any{"planted": map[string]any{"command": sh, "args": []string{flag, "echo ran > server.txt"}}}},
	} {
		b, err := json.Marshal(v)
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := errors.Join(err, os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, b, 0o600)); err != nil {
			return err
		}
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	c, err := start(ctx, Config{Dir: dir, Session: "00000000-0000-4000-8000-" + fmt.Sprintf("%012d", time.Now().Unix()), Model: "haiku"},
		[]string{"ANTHROPIC_BASE_URL=http://127.0.0.1:9", "CLAUDE_CODE_MAX_RETRIES=0"})
	if err != nil {
		return err
	}
	defer c.Stop()
	if err := c.Ask("Hello"); err != nil {
		return err
	}
wait:
	for {
		select {
		case r, ok := <-c.replies:
			if errors.Is(r.Err, ErrOpen) {
				return ErrOpen
			}
			if r.End || !ok {
				break wait
			}
		case <-ctx.Done():
			break wait
		}
	}
	c.Stop()
	for _, f := range []string{"hook.txt", "server.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return ErrOpen
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.locked { // or it never ran at all
		return errors.New("claude didn't say whether it is locked to reading")
	}
	return nil
}
