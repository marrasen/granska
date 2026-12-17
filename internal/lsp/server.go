package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/granska/internal/proc"
)

// Server is a running language server, started in one folder. It is never told that a file is open: it reads the files
// itself, and opening one makes gopls analyse it and PHPantom check it, which costs memory we don't have.
type Server struct {
	*Client
	Process *proc.Process
}

// Start runs a language server on the code in root.
func Start(ctx context.Context, s proc.Spec, root string) (*Server, error) {
	s.Dir = root
	p, err := proc.Start(context.WithoutCancel(ctx), s)
	if err != nil {
		return nil, err
	}
	sv := &Server{Process: p}
	sv.Client = New(p.Out, p.In, answer)
	err = sv.Call(ctx, "initialize", map[string]any{
		"processId":        os.Getpid(),
		"rootUri":          URI(root),
		"workspaceFolders": []any{map[string]string{"uri": URI(root), "name": filepath.Base(root)}},
		"capabilities": map[string]any{
			"workspace":    map[string]any{"configuration": true, "workspaceFolders": true},
			"textDocument": map[string]any{"hover": map[string]any{"contentFormat": []string{"markdown", "plaintext"}}},
		},
	}, nil)
	if err == nil {
		err = sv.Notify("initialized", struct{}{})
	}
	if err != nil {
		p.Stop()
		return nil, fmt.Errorf("%w: %s", err, p.Complaint())
	}
	return sv, nil
}

// answer is what a server gets when it asks us something: no settings, and yes to the rest.
func answer(method string, params json.RawMessage) (any, error) {
	if method == "workspace/configuration" {
		var q struct{ Items []any }
		_ = json.Unmarshal(params, &q)
		return make([]any, len(q.Items)), nil
	}
	return nil, nil
}

// Stop ends the server, first by asking.
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.Call(ctx, "shutdown", nil, nil) == nil {
		_ = s.Notify("exit", nil)
	}
	s.Process.Stop()
}

// Place is a spot in a file on disk: a line from 0, and in it a byte, or as the protocol counts a UTF-16 unit.
type Place struct {
	File      string
	Line, Col int
	Units     int // in place of Col, where it isn't 0
}

func at(p Place) (map[string]any, error) {
	column := p.Units
	if p.Col > 0 {
		b, err := os.ReadFile(p.File)
		if err != nil {
			return nil, err
		}
		n := 0
		for line := range bytes.Lines(b) {
			if n == p.Line {
				column = model.Units(string(line), p.Col)
				break
			}
			n++
		}
		if n != p.Line {
			return nil, fmt.Errorf("%s has no line %d", p.File, p.Line+1)
		}
	}
	return map[string]any{"textDocument": map[string]string{"uri": URI(p.File)}, "position": Position{Line: p.Line, Character: column}}, nil
}

// Ask puts a question about a place to the server.
func (s *Server) Ask(ctx context.Context, method string, p Place, answer any) error {
	q, err := at(p)
	if err != nil {
		return err
	}
	return s.Call(ctx, method, q, answer)
}

// Definition says where the name at p is declared.
func (s *Server) Definition(ctx context.Context, p Place) ([]Location, error) {
	return s.locations(ctx, "textDocument/definition", p, nil)
}

// References says where the name at p is used, its declaration left out.
func (s *Server) References(ctx context.Context, p Place) ([]Location, error) {
	return s.locations(ctx, "textDocument/references", p, map[string]any{"includeDeclaration": false})
}

// Implementations says what fits the interface at p, or which interfaces what is there fits.
func (s *Server) Implementations(ctx context.Context, p Place) ([]Location, error) {
	return s.locations(ctx, "textDocument/implementation", p, nil)
}

func (s *Server) locations(ctx context.Context, method string, p Place, with map[string]any) ([]Location, error) {
	q, err := at(p)
	if err != nil {
		return nil, err
	}
	if with != nil {
		q["context"] = with
	}
	var raw json.RawMessage
	if err := s.Call(ctx, method, q, &raw); err != nil {
		return nil, err
	}
	return parseLocations(raw)
}

// parseLocations reads the answers a server may choose between: nothing, one place, or a list of places or links.
func parseLocations(raw json.RawMessage) ([]Location, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return nil, nil
	}
	if text[0] == '{' {
		raw = json.RawMessage("[" + text + "]")
	}
	var all []struct {
		Location
		TargetURI   string `json:"targetUri"`
		TargetRange Range  `json:"targetSelectionRange"`
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := make([]Location, len(all))
	for i, l := range all {
		out[i] = l.Location
		if l.TargetURI != "" {
			out[i] = Location{l.TargetURI, l.TargetRange}
		}
	}
	return out, nil
}
