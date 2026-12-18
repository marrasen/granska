package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/marrasen/granska/internal/gocheck"
	"github.com/marrasen/granska/internal/lsp"
	"github.com/marrasen/granska/internal/model"
)

// GoServer is granska as a language server for Go, on its input and output. It is a program of its own so that its
// memory goes back when it stops, and so that strange code can end only it. It speaks the few messages granska needs,
// the same way gopls does.
func GoServer(ctx context.Context) error {
	debug.SetGCPercent(50)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ready := make(chan *gocheck.Engine, 1)
	c := lsp.New(os.Stdin, os.Stdout, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "initialize":
			var q struct {
				Root string `json:"rootUri"`
			}
			if err := json.Unmarshal(params, &q); err != nil {
				return nil, err
			}
			root, err := lsp.Path(q.Root)
			if err != nil {
				return nil, err
			}
			select {
			case ready <- gocheck.New(root):
			default:
				return nil, errors.New("initialized twice")
			}
			return map[string]any{"capabilities": map[string]any{"positionEncoding": "utf-16", "definitionProvider": true, "referencesProvider": true, "hoverProvider": true}}, nil
		case "exit":
			stop()
			return nil, nil
		case "textDocument/definition", "textDocument/references", "textDocument/hover", usagesMethod, fittingMethod:
			var e *gocheck.Engine
			select {
			case e = <-ready:
				ready <- e
			default:
				return nil, errors.New("not initialized")
			}
			return answerGo(ctx, e, method, params)
		}
		return nil, nil
	})
	select {
	case <-c.Done(): // granska is gone
	case <-ctx.Done():
	}
	return nil
}

// Besides what every language server answers, ours says which packages its answers lack.
const (
	usagesMethod  = "granska/usages"          // textDocument/references, answered with usages
	fittingMethod = "granska/implementations" // textDocument/implementation, answered with usages
	missingCode   = -32001                    // the error of an answer that needs packages, which its data names
)

type usages struct {
	Places  []lsp.Location  `json:"places"`
	Missing gocheck.Missing `json:"missing"`
}

func told(err error) error {
	var m *gocheck.Missing
	if !errors.As(err, &m) {
		return err
	}
	names, _ := json.Marshal(m)
	return &lsp.Error{Code: missingCode, Message: m.Error(), Data: names}
}

func answerGo(ctx context.Context, e *gocheck.Engine, method string, params json.RawMessage) (any, error) {
	var q struct {
		TextDocument struct{ URI string }
		Position     lsp.Position
	}
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, err
	}
	file, err := lsp.Path(q.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	lines := lines{}
	at := gocheck.Place{File: file, Line: q.Position.Line}
	at.Col = model.Bytes(lines.of(file, at.Line), q.Position.Character)
	location := func(p gocheck.Place) lsp.Location {
		from := model.Units(lines.of(p.File, p.Line), p.Col)
		return lsp.Location{URI: lsp.URI(p.File), Range: lsp.Range{Start: lsp.Position{Line: p.Line, Character: from}, End: lsp.Position{Line: p.Line, Character: from + p.Len}}}
	}
	switch method {
	case "textDocument/definition":
		p, err := e.Definition(ctx, at)
		if errors.Is(err, gocheck.ErrNothing) {
			return nil, nil
		} else if err != nil {
			return nil, told(err)
		}
		return []lsp.Location{location(p)}, nil
	case "textDocument/references", usagesMethod, fittingMethod:
		find := e.References
		if method == fittingMethod {
			find = e.Implementations
		}
		uses, missing, err := find(ctx, at)
		if err != nil {
			return nil, told(err)
		}
		out := make([]lsp.Location, len(uses))
		for i, p := range uses {
			out[i] = location(p)
		}
		if method != "textDocument/references" {
			return usages{out, missing}, nil
		}
		return out, nil
	}
	code, doc, err := e.Hover(ctx, at)
	if errors.Is(err, gocheck.ErrNothing) {
		return nil, nil
	} else if err != nil {
		return nil, told(err)
	}
	return map[string]any{"contents": map[string]string{"kind": "markdown", "value": strings.TrimSpace(fmt.Sprintf("```go\n%s\n```\n\n%s", code, doc))}}, nil
}

// lines holds the lines of the files it has been asked about.
type lines map[string][]string

func (l lines) of(file string, n int) string {
	if _, ok := l[file]; !ok {
		b, _ := os.ReadFile(file)
		l[file] = strings.Split(string(b), "\n")
	}
	if n < 0 || n >= len(l[file]) {
		return ""
	}
	return l[file][n]
}
