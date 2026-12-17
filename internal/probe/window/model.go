// Package window opens a real window with a large diff and measures it. The view in it is the plan's spike: step 1
// replaces it with a package of its own, and this one then goes away.
package window

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/gunim/syntax"
)

type Op uint8

const (
	Same Op = iota
	Add
	Del
	Hunk
	Head // a file's heading
)

// Row is one line of the view: 16 bytes, no pointers, so 100 000 rows cost 1.6 MB and the GC nothing.
type Row struct {
	File     int32
	Old, New int32 // line numbers from 0, -1 for none
	Pair     int16 // rows to the line this one replaces or is replaced by, 0 for none
	Op       Op
}

// Text is one side of a file: the source, its line starts, and its tokens, found when a line of it is first shown.
type Text struct {
	Src    string
	starts []int32
	toks   []syntax.Token
	at     []int32 // the first token that ends after each line's start
	runes  []int32 // each line's first rune
	hl     syntax.Highlighter
	done   bool
}

func NewText(src string, hl syntax.Highlighter) *Text {
	t := &Text{Src: src, hl: hl, starts: make([]int32, 0, strings.Count(src, "\n")+1)}
	for i := 0; ; {
		t.starts = append(t.starts, int32(i))
		n := strings.IndexByte(src[i:], '\n')
		if n < 0 {
			return t
		}
		i += n + 1
	}
}

func (t *Text) Lines() int { return len(t.starts) }

func (t *Text) Line(i int) string {
	e := len(t.Src)
	if i+1 < len(t.starts) {
		e = int(t.starts[i+1]) - 1
	}
	return t.Src[t.starts[i]:e]
}

// Colour tokenises the side once. An app does it off the UI goroutine.
func (t *Text) Colour() {
	if t.done {
		return
	}
	t.done = true
	if t.hl == nil {
		return
	}
	t.toks = t.hl(t.Src)
	t.runes, t.at = make([]int32, len(t.starts)), make([]int32, len(t.starts))
	r, k := 0, 0
	for i := range t.starts {
		t.runes[i] = int32(r)
		for k < len(t.toks) && t.toks[k].End <= r {
			k++
		}
		t.at[i] = int32(k)
		r += utf8.RuneCountInString(t.Line(i)) + 1
	}
}

type span struct {
	s, e int // bytes in the line
	k    syntax.Kind
}

// spans appends line i's runs, plain ones too, in byte offsets.
func (t *Text) spans(out []span, i int) []span {
	line := t.Line(i)
	t.Colour()
	if t.toks == nil {
		return append(out, span{0, len(line), syntax.Plain})
	}
	base := int(t.runes[i])
	b, r := 0, 0 // byte and rune reached
	to := func(rn int) int {
		for r < rn && b < len(line) {
			_, n := utf8.DecodeRuneInString(line[b:])
			b, r = b+n, r+1
		}
		return b
	}
	at := 0
	for k := int(t.at[i]); k < len(t.toks); k++ {
		tk := t.toks[k]
		s := to(max(tk.Start-base, 0))
		if tk.Start-base > r || s >= len(line) {
			break
		}
		e := to(tk.End - base)
		if s > at {
			out = append(out, span{at, s, syntax.Plain})
		}
		out = append(out, span{s, e, tk.Kind})
		at = e
	}
	if at < len(line) {
		out = append(out, span{at, len(line), syntax.Plain})
	}
	return out
}

type File struct {
	Path     string
	Old, New *Text
	Added    int
	Deleted  int
}

type Model struct {
	Files []File
	Rows  []Row
	heads []int32
}

func (m *Model) Index() {
	m.heads = m.heads[:0]
	for i, r := range m.Rows {
		if r.Op == Head {
			m.heads = append(m.heads, int32(i))
		}
	}
}

// HeadOf is the row of the heading over row i.
func (m *Model) HeadOf(i int) int {
	k := sort.Search(len(m.heads), func(k int) bool { return int(m.heads[k]) > i })
	if k == 0 {
		return 0
	}
	return int(m.heads[k-1])
}

// intraline returns the bytes of a and b that differ: what is left between their common head and tail, on word edges.
func intraline(a, b string) (as, ae, bs, be int) {
	n := min(len(a), len(b))
	h := 0
	for h < n && a[h] == b[h] {
		h++
	}
	t := 0
	for t < n-h && a[len(a)-1-t] == b[len(b)-1-t] {
		t++
	}
	word := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
	}
	for h > 0 && word(a[h-1]) {
		h--
	}
	for t > 0 && word(a[len(a)-t]) {
		t--
	}
	return h, len(a) - t, h, len(b) - t
}
