// Package tsx is a spike: a hand-written TypeScript/TSX tokenizer in the shape of gunim's syntax.Highlighter.
package tsx

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/gunim/syntax"
)

// TS highlights TypeScript and JavaScript without JSX; TSX with it.
func TS(src string) []syntax.Token  { return run(src, false) }
func TSX(src string) []syntax.Token { return run(src, true) }

type ctx uint8

const (
	ctxCode  ctx = iota // { ... } in code, or the file
	ctxTmpl             // ${ ... } in a template
	ctxParen            // ( or [
	ctxTag              // <a ...
	ctxClose            // </a
	ctxKids             // between <a> and </a>
)

type frame struct {
	ctx ctx
	// head says the paren follows if, while, for or with, so a regex may follow it.
	head bool
}

type lexer struct {
	src    string
	i      int
	jsx    bool
	out    []syntax.Token
	stack  []frame
	ends   bool // the last token can end an expression
	dot    bool // the last token was . or ?.
	head   bool // the last token was if, while, for or with
	nl     bool // a line break came since the last token
	closer map[string]int
	lastB  int
	lastR  int
}

func (l *lexer) rune(b int) int {
	s := l.src[l.lastB:b]
	l.lastR += utf8.RuneCountInString(s)
	l.lastB = b
	return l.lastR
}

func (l *lexer) add(s, e int, k syntax.Kind) {
	if e > s {
		a := l.rune(s)
		l.out = append(l.out, syntax.Token{Start: a, End: l.rune(e), Kind: k})
	}
}

func (l *lexer) push(c ctx, head bool) { l.stack = append(l.stack, frame{c, head}) }
func (l *lexer) top() ctx              { return l.stack[len(l.stack)-1].ctx }
func (l *lexer) pop() (f frame) {
	f = l.stack[len(l.stack)-1]
	if len(l.stack) > 1 {
		l.stack = l.stack[:len(l.stack)-1]
	}
	return f
}

func idStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}
func idPart(c byte) bool { return idStart(c) || c >= '0' && c <= '9' }

func (l *lexer) at(i int) byte {
	if i < len(l.src) {
		return l.src[i]
	}
	return 0
}

func (l *lexer) comment() bool {
	if l.at(l.i) != '/' {
		return false
	}
	s := l.i
	switch l.at(l.i + 1) {
	case '/':
		if n := strings.IndexByte(l.src[s:], '\n'); n >= 0 {
			l.i = s + n
		} else {
			l.i = len(l.src)
		}
	case '*':
		if n := strings.Index(l.src[s+2:], "*/"); n >= 0 {
			l.i = s + 2 + n + 2
		} else {
			l.i = len(l.src)
		}
	default:
		return false
	}
	l.add(s, l.i, syntax.Comment)
	return true
}

func (l *lexer) str(q byte, escapes bool) {
	s := l.i
	l.i++
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == q:
			l.i++
			l.add(s, l.i, syntax.String)
			return
		case c == '\\' && escapes:
			l.i++
		case c == '\n' && escapes:
			l.add(s, l.i, syntax.String)
			return
		}
		l.i++
	}
	l.i = min(l.i, len(l.src))
	l.add(s, l.i, syntax.String)
}

// tmpl reads a template from l.i, its opening quote or the } that ends a hole.
func (l *lexer) tmpl(s int) {
	for l.i < len(l.src) {
		switch c := l.src[l.i]; {
		case c == '`':
			l.i++
			l.add(s, l.i, syntax.String)
			l.ends = true
			return
		case c == '\\':
			l.i += 2
			continue
		case c == '$' && l.at(l.i+1) == '{':
			l.add(s, l.i, syntax.String)
			l.add(l.i, l.i+2, syntax.Operator)
			l.i += 2
			l.push(ctxTmpl, false)
			l.ends = false
			return
		}
		l.i++
	}
	l.i = len(l.src)
	l.add(s, l.i, syntax.String)
}

func (l *lexer) regex() bool {
	in := false
	for j := l.i + 1; j < len(l.src); j++ {
		switch c := l.src[j]; {
		case c == '\n':
			return false
		case c == '\\':
			j++
		case c == '[':
			in = true
		case c == ']':
			in = false
		case c == '/' && !in:
			j++
			for j < len(l.src) && idPart(l.src[j]) {
				j++
			}
			l.add(l.i, j, syntax.String)
			l.i = j
			return true
		}
	}
	return false
}

// tagAt reports whether the < at l.i, where an expression may start, opens an element rather than type parameters.
func (l *lexer) tagAt() bool {
	j := l.i + 1
	if l.at(j) == '>' {
		return true
	}
	if !idStart(l.at(j)) {
		return false
	}
	s := j
	for idPart(l.at(j)) || l.at(j) == '.' || l.at(j) == '-' || l.at(j) == ':' {
		j++
	}
	name := l.src[s:j]
	k := j
	for k < len(l.src) && (l.src[k] == ' ' || l.src[k] == '\n' || l.src[k] == '\t' || l.src[k] == '\r') {
		k++
	}
	switch c := l.at(k); {
	case c == ',' || c == '=' || c == '[' || c == '|' || c == '&':
		return false
	case c == '/':
		return true
	case strings.HasPrefix(l.src[k:], "extends") && !idPart(l.at(k+7)) && l.at(k+7) != '=':
		return false
	case c == '>':
		// <T>(x) in a type, or an element: an element has an end tag after it.
		last, ok := l.closer[name]
		if !ok {
			last = strings.LastIndex(l.src, "</"+name)
			l.closer[name] = last
		}
		return last > l.i
	}
	return true
}

const (
	kwPlain = iota
	kwWord  // reserved, an expression may follow
	kwHead  // if, while, for, with
	kwEnds  // this, super: ends an expression
	kwValue // true, null: builtin
	kwSoft  // a keyword only where used as one
	kwType  // string, number
)

var words = func() map[string]uint8 {
	m := map[string]uint8{}
	set := func(k uint8, s string) {
		for _, w := range strings.Fields(s) {
			m[w] = k
		}
	}
	set(kwWord, `break case catch class const continue debugger default delete do else enum export extends finally function import in instanceof let new return switch throw try typeof var void yield await implements interface`)
	set(kwHead, `if while for with`)
	set(kwEnds, `this super`)
	set(kwValue, `true false null undefined NaN Infinity`)
	set(kwSoft, `as async from of get set type declare namespace module abstract readonly private protected public static override satisfies keyof infer is asserts unique accessor using global out require package`)
	set(kwType, `string number boolean any unknown never object symbol bigint`)
	return m
}()

func (l *lexer) word() {
	s := l.i
	for l.i < len(l.src) && idPart(l.src[l.i]) {
		l.i++
	}
	w := l.src[s:l.i]
	dot := l.dot
	k := l.i
	nl := false
	for k < len(l.src) && (l.src[k] == ' ' || l.src[k] == '\t' || l.src[k] == '\n' || l.src[k] == '\r') {
		nl = nl || l.src[k] == '\n'
		k++
	}
	next := l.at(k)
	kind := syntax.Plain
	l.ends = true
	key := next == ':' || next == '?' && (l.at(k+1) == ':')
	switch cls := words[w]; {
	case dot:
	case cls == kwWord && (!key || w == "default"):
		kind = syntax.Keyword
		l.ends = false
	case cls == kwHead && next == '(' || w == "for" && next == 'a':
		kind = syntax.Keyword
		l.ends, l.head = false, true
	case cls == kwEnds:
		kind = syntax.Keyword
	case cls == kwValue:
		kind = syntax.Builtin
	case cls == kwSoft && !nl && (idStart(next) || next == '{' || next == '[' || next == '*' || next == '"' || next == '\'' || next == '#' || w == "async" && (next == '(' || next == '<') || w == "as" && next == '(' || w == "keyof" && next == '('):
		// Where a name follows it on its line, or what it takes.
		kind = syntax.Keyword
		l.ends = false
	case cls == kwType && !key && next != '(' && next != '.':
		kind = syntax.Type
	case next == '(':
		kind = syntax.Function
	case w[0] >= 'A' && w[0] <= 'Z':
		kind = syntax.Type
	}
	if kind != syntax.Plain {
		l.add(s, l.i, kind)
	}
}

func run(src string, jsx bool) []syntax.Token {
	l := &lexer{src: src, jsx: jsx, out: make([]syntax.Token, 0, len(src)/8), closer: map[string]int{}}
	l.push(ctxCode, false)
	if strings.HasPrefix(src, "#!") {
		l.i = max(strings.IndexByte(src, '\n'), 0)
		l.add(0, l.i, syntax.Comment)
	}
	for l.i < len(src) {
		switch l.top() {
		case ctxKids:
			l.kids()
		case ctxTag, ctxClose:
			l.tag()
		default:
			l.code()
		}
	}
	return l.out
}

func (l *lexer) kids() {
	n := strings.IndexAny(l.src[l.i:], "{<")
	if n < 0 {
		l.i = len(l.src)
		return
	}
	l.i += n
	if l.src[l.i] == '{' {
		l.add(l.i, l.i+1, syntax.Operator)
		l.i++
		l.push(ctxTmpl+0, false)
		l.stack[len(l.stack)-1] = frame{ctx: ctxCode}
		l.ends = false
		return
	}
	l.open()
}

// open reads < or </ and the name after it.
func (l *lexer) open() {
	s := l.i
	l.i++
	if l.at(l.i) == '/' {
		l.i++
		l.pop() // the element's kids
		l.push(ctxClose, false)
	} else {
		l.push(ctxTag, false)
	}
	for l.at(l.i) == ' ' || l.at(l.i) == '\n' || l.at(l.i) == '\t' {
		l.i++
	}
	l.add(s, l.i, syntax.Operator)
	s = l.i
	for l.i < len(l.src) && (idPart(l.src[l.i]) || l.src[l.i] == '.' || l.src[l.i] == '-' || l.src[l.i] == ':') {
		l.i++
	}
	if l.i > s {
		k := syntax.Keyword
		if c := l.src[s]; c >= 'A' && c <= 'Z' || strings.IndexByte(l.src[s:l.i], '.') >= 0 {
			k = syntax.Type
		}
		l.add(s, l.i, k)
	}
	if l.at(l.i) == '<' { // type arguments: <Select<Option> ...
		depth := 0
		for l.i < len(l.src) {
			c := l.src[l.i]
			l.i++
			if c == '<' {
				depth++
			} else if c == '>' && l.src[l.i-2] != '=' {
				if depth--; depth == 0 {
					break
				}
			}
		}
	}
}

func (l *lexer) tag() {
	if l.comment() {
		return
	}
	switch c := l.src[l.i]; {
	case c == '"' || c == '\'':
		l.str(c, false)
	case c == '{':
		l.add(l.i, l.i+1, syntax.Operator)
		l.i++
		l.push(ctxCode, false)
		l.ends = false
	case c == '/' && l.at(l.i+1) == '>':
		l.add(l.i, l.i+2, syntax.Operator)
		l.i += 2
		l.pop()
		l.ends = true
	case c == '>':
		l.add(l.i, l.i+1, syntax.Operator)
		l.i++
		if l.pop().ctx == ctxTag {
			l.push(ctxKids, false)
		}
		l.ends = true
	case idStart(c):
		s := l.i
		for l.i < len(l.src) && (idPart(l.src[l.i]) || l.src[l.i] == '-' || l.src[l.i] == ':') {
			l.i++
		}
		l.add(s, l.i, syntax.Variable)
	case c == '<': // half-typed: an attribute value that is an element
		l.open()
	default:
		l.i++
	}
}

func (l *lexer) code() {
	c := l.src[l.i]
	if c == ' ' || c == '\t' || c == '\r' {
		l.i++
		return
	}
	if c == '\n' {
		l.i++
		l.nl = true
		return
	}
	if l.comment() {
		return
	}
	dot, head, nl := l.dot, l.head, l.nl
	if idStart(c) || c == '#' && idStart(l.at(l.i+1)) {
		if c == '#' {
			l.i++
		}
		l.head = false
		l.word()
		l.dot, l.nl = false, false
		return
	}
	l.dot, l.head, l.nl = false, false, false
	switch {
	case c == '"' || c == '\'':
		l.str(c, true)
		l.ends = true
	case c == '`':
		s := l.i
		l.i++
		l.tmpl(s)
	case c >= '0' && c <= '9' || c == '.' && l.at(l.i+1) >= '0' && l.at(l.i+1) <= '9':
		s := l.i
		for l.i < len(l.src) && (idPart(l.src[l.i]) || l.src[l.i] == '.' || (l.src[l.i] == '-' || l.src[l.i] == '+') && (l.src[l.i-1] == 'e' || l.src[l.i-1] == 'E') && !strings.HasPrefix(l.src[s:], "0x")) {
			l.i++
		}
		l.add(s, l.i, syntax.Number)
		l.ends = true
	case c == '{':
		l.i++
		l.push(ctxCode, false)
		l.ends = false
	case c == '}':
		f := l.pop()
		if f.ctx == ctxTmpl {
			l.add(l.i, l.i+1, syntax.Operator)
			l.i++
			l.tmpl(l.i)
			return
		}
		if t := l.top(); t == ctxKids || t == ctxTag {
			l.add(l.i, l.i+1, syntax.Operator)
		}
		l.i++
		// A block's end starts a statement where a line break follows; an object's end is a value.
		l.ends = true
	case c == '(' || c == '[':
		l.i++
		l.push(ctxParen, head)
		l.ends = false
	case c == ')' || c == ']':
		l.i++
		l.ends = true
		if l.top() == ctxParen {
			l.ends = !l.pop().head
		}
	case c == '/' && (!l.ends || nl && l.prevByte() == '}') && l.regex():
		l.ends = true
	case c == '<' && l.jsx && (!l.ends || nl && l.prevByte() == '}') && l.tagAt():
		l.open()
	case c == '.' || c == '?' && l.at(l.i+1) == '.' && (l.at(l.i+2) < '0' || l.at(l.i+2) > '9'):
		if c == '?' {
			l.i++
		}
		if strings.HasPrefix(l.src[l.i:], "...") {
			l.add(l.i, l.i+3, syntax.Operator)
			l.i += 3
			l.ends = false
			break
		}
		l.i++
		l.dot = true
		l.ends = false
	case c == ';' || c == ',' || c == ':':
		l.i++
		l.ends = false
	case (c == '+' || c == '-') && l.at(l.i+1) == c:
		l.add(l.i, l.i+2, syntax.Operator)
		l.i += 2 // ends stays: x++ / 2, and ++ before a name
	case c == '!' && l.ends && !nl && l.at(l.i+1) != '=':
		l.add(l.i, l.i+1, syntax.Operator) // x! asserts
		l.i++
	case strings.IndexByte("+-*/%=<>!&|^~?@", c) >= 0:
		s := l.i
		for l.i < len(l.src) && strings.IndexByte("+-*%=<>!&|^~?", l.src[l.i]) >= 0 && l.i-s < 4 {
			// > closes type arguments one at a time, and < may open a tag after an operator.
			if l.i > s && l.src[l.i] == '<' && l.src[l.i-1] != '<' || l.i > s && (l.src[l.i] == '!' || l.src[l.i] == '-' || l.src[l.i] == '+' || l.src[l.i] == '~') {
				break
			}
			l.i++
		}
		if l.i == s {
			l.i++
		}
		l.add(s, l.i, syntax.Operator)
		l.ends = false
	default:
		l.i++
	}
	_ = dot
}

// prevByte is the last byte before l.i that is not blank.
func (l *lexer) prevByte() byte {
	for j := l.i - 1; j >= 0; j-- {
		if c := l.src[j]; c != ' ' && c != '\n' && c != '\t' && c != '\r' {
			return c
		}
	}
	return 0
}

// y
// y
// y

// ForName is the highlighter for a file by its name: those here for TypeScript and JavaScript, and gunim's for the rest.
func ForName(name string) syntax.Highlighter {
	switch strings.ToLower(path.Ext(name)) {
	case ".tsx", ".jsx", ".js", ".mjs", ".cjs":
		return TSX
	case ".ts", ".mts", ".cts":
		return TS
	}
	return syntax.ForName(name)
}

// ForLang is the highlighter for a block of code in Markdown, by the language its fence names.
func ForLang(lang string) syntax.Highlighter {
	switch lang, _, _ = strings.Cut(strings.ToLower(lang), " "); lang {
	case "typescript", "javascript":
		return TSX
	case "ts", "tsx", "js", "jsx", "mjs", "cjs":
		return ForName("." + lang)
	}
	return syntax.ForLang(lang)
}
