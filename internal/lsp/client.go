// Package lsp is a thin Language Server Protocol client over stdio.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("lsp %d: %s", e.Code, e.Message) }

type message struct {
	V      string          `json:"jsonrpc"`
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Handler answers what the server asks or tells; the result is ignored for notifications.
type Handler func(method string, params json.RawMessage) (any, error)

type Client struct {
	w       io.Writer
	wmu     sync.Mutex
	mu      sync.Mutex
	next    int
	waiting map[string]chan message
	err     error
	done    chan struct{}
	handle  Handler
}

func New(r io.Reader, w io.Writer, h Handler) *Client {
	c := &Client{w: w, waiting: map[string]chan message{}, done: make(chan struct{}), handle: h}
	go c.read(bufio.NewReaderSize(r, 1<<16))
	return c
}

func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) send(m message) error {
	m.V = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append([]byte("Content-Length: "+strconv.Itoa(len(b))+"\r\n\r\n"), b...))
	return err
}

func (c *Client) Notify(method string, params any) error {
	b, err := marshal(params)
	if err != nil {
		return err
	}
	return c.send(message{Method: method, Params: b})
}

func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	b, err := marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	c.next++
	id := strconv.Itoa(c.next)
	c.waiting[id] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.waiting, id); c.mu.Unlock() }()
	if err := c.send(message{ID: json.RawMessage(id), Method: method, Params: b}); err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if result == nil || len(m.Result) == 0 {
			return nil
		}
		return json.Unmarshal(m.Result, result)
	case <-c.done:
		return fmt.Errorf("server gone: %w", c.err)
	case <-ctx.Done():
		_ = c.Notify("$/cancelRequest", map[string]any{"id": json.RawMessage(id)})
		return ctx.Err()
	}
}

// marshal leaves params out where there are none: TypeScript 7 refuses a null.
func marshal(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	return json.Marshal(params)
}

const maxMessage = 64 << 20

func (c *Client) read(r *bufio.Reader) {
	defer close(c.done)
	for {
		n := -1
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				c.err = err
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, "Content-Length") {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if n < 0 || n > maxMessage {
			c.err = errors.New("bad header")
			return
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			c.err = err
			return
		}
		var m message
		if err := json.Unmarshal(b, &m); err != nil {
			c.err = err
			return
		}
		if m.Method == "" {
			c.mu.Lock()
			ch := c.waiting[string(m.ID)]
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		if m.ID == nil {
			_, _ = c.handle(m.Method, m.Params)
			continue
		}
		go func() {
			res, err := c.handle(m.Method, m.Params)
			out := message{ID: m.ID}
			if err != nil {
				out.Error = &Error{Code: -32601, Message: err.Error()}
			} else if out.Result, err = json.Marshal(res); err != nil {
				out.Error = &Error{Code: -32603, Message: err.Error()}
			}
			_ = c.send(out)
		}()
	}
}

func URI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func Path(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", fmt.Errorf("not a file: %q", uri)
	}
	p := u.Path
	if len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p), nil
}

// UTF16 is the UTF-16 column of byte col in line, and Byte the way back.
func UTF16(line string, col int) int {
	n := 0
	for _, r := range line[:col] {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

func Byte(line string, col int) int {
	i := 0
	for i < len(line) && col > 0 {
		r, size := utf8.DecodeRuneInString(line[i:])
		col--
		if r >= 0x10000 {
			col--
		}
		i += size
	}
	return i
}
