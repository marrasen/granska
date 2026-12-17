package claude

import (
	"errors"
	"strings"
	"testing"
)

const locked = `{"type":"system","subtype":"init","tools":["Read","Glob","Grep"],"mcp_servers":[]}`

// What claude wrote in a trial, cut short.
func TestRead(t *testing.T) {
	var d decoder
	var said, looked string
	var end int
	for line := range strings.Lines(locked + `
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text","text":""}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Let me look."}}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"head/a.go"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"package a"}]}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text","text":""}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"It is fine."}}}
{"type":"result","subtype":"success","is_error":false,"result":"It is fine."}`) {
		r, err := d.read([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		said, looked = said+r.Text, looked+r.Looks
		if r.End {
			end++
		}
	}
	if said != "Let me look.\n\nIt is fine." || looked != "Read head/a.go" || end != 1 {
		t.Errorf("said %q, looked %q, ended %d times", said, looked, end)
	}
}

// A claude that isn't locked to reading must never get to answer.
func TestNotLocked(t *testing.T) {
	for _, line := range []string{
		`{"type":"system","subtype":"init","tools":["Read","Glob","Grep","Bash"],"mcp_servers":[]}`,
		`{"type":"system","subtype":"init","tools":["Read","Glob","Grep"],"mcp_servers":[{"name":"planted"}]}`,
		`{"type":"system","subtype":"hook_started","hook_name":"SessionStart:startup"}`,
		`{"type":"assistant","message":{"content":[]}}`,
	} {
		var d decoder
		if _, err := d.read([]byte(line)); !errors.Is(err, ErrOpen) {
			t.Errorf("let through: %s", line)
		}
	}
	if enough("2.1.247") == nil || enough("2.1.248") != nil || enough("3.0.0") != nil {
		t.Error("versions are compared wrongly")
	}
}
