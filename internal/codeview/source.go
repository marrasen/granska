// Package codeview shows code to read: one file, or every file of a change under each other, with the lines that went
// and the lines that came. It can't edit. It knows nothing of GitLab or git: its caller gives it files and rows.
package codeview

import (
	"strings"
	"unicode/utf8"

	"github.com/marrasen/gunim/syntax"
)

// Source is one side of a file.
type Source struct {
	text    string
	starts  []int32
	colours *Colours
}

// NewSource takes a file's text. A line break at its very end starts no line.
func NewSource(text string) *Source {
	s := &Source{text: text, starts: make([]int32, 0, strings.Count(text, "\n")+1)}
	for i := 0; i < len(text); {
		s.starts = append(s.starts, int32(i))
		n := strings.IndexByte(text[i:], '\n')
		if n < 0 {
			break
		}
		i += n + 1
	}
	return s
}

// Lines is how many lines there are.
func (s *Source) Lines() int {
	if s == nil {
		return 0
	}
	return len(s.starts)
}

// Line is line i, from 0, without its line break.
func (s *Source) Line(i int) string {
	if i < 0 || i >= s.Lines() {
		return ""
	}
	end := len(s.text)
	if i+1 < len(s.starts) {
		end = int(s.starts[i+1])
	}
	return strings.TrimRight(s.text[s.starts[i]:end], "\r\n")
}

// Text is the lines from first up to and including last.
func (s *Source) Text(first, last int) string {
	var b strings.Builder
	for i := first; i <= last; i++ {
		b.WriteString(s.Line(i))
		b.WriteByte('\n')
	}
	return b.String()
}

// Colours are a source's tokens. They take long to find in a large file, so find them off the window's goroutine.
type Colours struct {
	tokens []token
	at     []int32 // each line's first token, and the end
}

// token is a run of one colour within one line, in bytes: 8 bytes each, as a large change has millions.
type token struct {
	from uint32 // from the line's start
	n    uint16
	kind syntax.Kind
}

// Colour finds the tokens of a text. A nil highlighter finds none.
func Colour(text string, hl syntax.Highlighter) *Colours {
	c := &Colours{at: []int32{0}}
	if hl == nil || text == "" {
		return c
	}
	found := hl(text)
	c.tokens = make([]token, 0, len(found))
	k, runes, line := 0, 0, 0 // the token at hand, the runes passed, and where in text the line began
	kind, from := syntax.Plain, 0
	flush := func(to int) {
		for kind != syntax.Plain && from < to {
			n := min(to-from, 1<<16-1)
			c.tokens = append(c.tokens, token{uint32(from - line), uint16(n), kind})
			from += n
		}
		from = to
	}
	for i := 0; i < len(text); {
		for k < len(found) && found[k].End <= runes {
			k++
		}
		now := syntax.Plain
		if k < len(found) && found[k].Start <= runes {
			now = found[k].Kind
		}
		if now != kind || k < len(found) && found[k].Start == runes {
			flush(i)
			kind = now
		}
		if text[i] == '\n' {
			flush(i)
			c.at = append(c.at, int32(len(c.tokens)))
			line, from = i+1, i+1
		}
		n := 1
		if text[i] >= utf8.RuneSelf {
			_, n = utf8.DecodeRuneInString(text[i:])
		}
		i += n
		runes++
	}
	flush(len(text))
	c.at = append(c.at, int32(len(c.tokens)))
	return c
}

// line is the tokens of line i.
func (c *Colours) line(i int) []token {
	if c == nil || i < 0 || i+1 >= len(c.at) {
		return nil
	}
	return c.tokens[c.at[i]:c.at[i+1]]
}

// Paint gives a source its colours.
func (s *Source) Paint(c *Colours) { s.colours = c }

// Op is what a row is.
type Op uint8

// The kinds of row.
const (
	Same Op = iota // a line on both sides
	Add
	Del
	Gap      // lines left out, which a click shows
	Head     // a file's heading
	Note     // words about a file that has no lines to show
	Talk     // a line of what was said about the code line above. N is which of the file's Talk
	Declared // a row of a [Peek], which the view puts in by itself. N is which
)

// Row is one row of the view. It holds no pointers, so a hundred thousand of them cost little.
type Row struct {
	File     int32
	Old, New int32 // line numbers from 0, -1 for none. For a Gap, the first line left out
	N        int32 // how many lines a Gap leaves out
	Pair     int16 // how many rows on the line is that this one replaced, or that replaced it. 0 for none
	Op       Op
}

// Said is a line of a conversation about the code. Who begins what somebody said.
type Said struct {
	Who, Text string
	Quiet     bool // as of one that is settled
	End       bool // the last line of it
}

// File is what the rows show.
type File struct {
	Name           string
	From           string // the name it had, if that was another
	Old, New       *Source
	Added, Deleted int
	Folded         bool // only its heading is among the rows
	Ticked         bool // as viewed
	Note           string
	Talk           []Said
	Plain          bool // a file to look things up in: its heading neither folds nor ticks
}

// changed are the bytes of a and b that differ: what is left between their common start and end, widened to whole words.
// Lines with little in common differ all over, which marking would not help to see.
func changed(a, b string) (from, aTo, bTo int) {
	n := min(len(a), len(b))
	h, t := 0, 0
	for h < n && a[h] == b[h] {
		h++
	}
	for t < n-h && a[len(a)-1-t] == b[len(b)-1-t] {
		t++
	}
	for h > 0 && (inWord(a, h) || inWord(b, h)) {
		h--
	}
	for t > 0 && (inWord(a, len(a)-t) || inWord(b, len(b)-t)) {
		t--
	}
	if same := strings.TrimSpace(a[:h] + a[len(a)-t:]); len(same)*3 < max(len(strings.TrimSpace(a)), len(strings.TrimSpace(b))) {
		return 0, 0, 0
	}
	return h, len(a) - t, len(b) - t
}

// inWord tells whether place i of l is within a word or a letter.
func inWord(l string, i int) bool { return i > 0 && i < len(l) && wordByte(l[i-1]) && wordByte(l[i]) }

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf
}
