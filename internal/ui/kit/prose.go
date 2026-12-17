package kit

import (
	"image/color"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/granska/internal/model"
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/syntax"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Link asks for an address to be opened in the browser. It comes from text that somebody else wrote, so that the user is
// asked first, unless they are Sure.
type Link struct {
	URL  string
	Sure bool
}

// Prose says how Markdown is shown.
type Prose struct {
	// File finds the place in the project that some words name, such as "app/main.go:12", and Open goes there. Without
	// them such words stay words.
	File func(words string) (model.Spot, bool)
	Open func(at model.Spot, u *gunim.UI)
	// Colour finds the highlighter for a block of code by a file's name.
	Colour func(name string) syntax.Highlighter
	Quiet  bool
}

// place matches what could name a line of a file.
const place = `[\w@./\\()\[\]-]*[\w\])]\.\w+(?::|#L)\d+(?:[-:,]L?\d+)*`

var (
	comment = regexp.MustCompile(`(?s)<!--.*?(?:-->|$)`)
	tags    = regexp.MustCompile(`</?(?:details|summary|br|p|div|span|kbd|sub|sup|b|i|em|strong|img|a|table|tr|td|th|tbody|thead|ul|ol|li|h[1-6]|hr|code|pre)(?:\s[^>]*)?/?>`)
	bullet  = regexp.MustCompile(`^(\s*)(?:[-*+]|(\d+)[.)])\s+(?:\[([ xX])\]\s+)?(.*)$`)
	header  = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*#*$`)
	rule    = regexp.MustCompile(`^\s*(?:-{3,}|\*{3,}|_{3,})\s*$`)
	// inline finds, in this order, code, an image, a link, strong words, stressed words, a bare address and a place in a file.
	inline = regexp.MustCompile("(`+)(.+?)(`+)" + `|!\[([^\]]*)\]\([^)]*\)|\[([^\]]+)\]\(([^)\s]+)[^)]*\)|\*\*(.+?)\*\*|__(.+?)__|\*([^*\s][^*]*)\*|(https?://[^\s<>()"'` + "`" + `]+)|(` + place + `)`)
)

// Markdown shows a text with the marks that people and assistants use in comments: headings, lists, quotes, code, links and
// strong words. What it doesn't know stays as it was written. Nothing is fetched.
func Markdown(words string, how Prose) *Text {
	t := &Text{how: how}
	t.Set(words, nil)
	return t
}

// Text is what [Markdown] shows. It may grow.
type Text struct {
	how   Prose
	parts []string // the source of each child
	kids  []gunim.Node
}

// space is the room between paragraphs.
const space = 8

// Set shows another text. The paragraphs that are the same stay as they are.
func (t *Text) Set(words string, u *gunim.UI) {
	now := chunks(words)
	u = In(t, u)
	same := 0
	for same < min(len(now), len(t.parts)) && now[same] == t.parts[same] {
		same++
	}
	if u != nil {
		for _, k := range t.kids[same:] {
			u.Remove(k)
		}
	}
	t.kids = t.kids[:same:same]
	for _, c := range now[same:] {
		col := widget.Column(t.how.blocks(c)...)
		col.Gap, col.Cross = theme.Fixed[float32](space), widget.CrossStretch
		t.kids = append(t.kids, col)
		if u != nil {
			u.Insert(t, col)
		}
	}
	t.parts = now
}

// Children implements [gunim.Composite].
func (t *Text) Children() []gunim.Node { return t.kids }

// Layout implements [gunim.Node].
func (t *Text) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	var y float32
	for i := range kids.Len() {
		if i > 0 {
			y += space
		}
		kids.At(i).Place(geom.Pt(0, y))
		y += kids.At(i).Layout(gunim.Constraints{Min: geom.Sz(c.Max.W, 0), Max: geom.Sz(c.Max.W, c.Max.H)}).H
	}
	return geom.Sz(c.Max.W, y)
}

// Paint implements [gunim.Node].
func (t *Text) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for i := range kids.Len() {
		kids.At(i).Paint(p)
	}
}

// chunks takes a text apart at its empty lines, save those within code.
func chunks(words string) (out []string) {
	var at []string
	fence := ""
	flush := func() {
		if len(at) > 0 {
			out, at = append(out, strings.Join(at, "\n")), nil
		}
	}
	for l := range strings.SplitSeq(strings.ReplaceAll(comment.ReplaceAllString(words, ""), "\r", ""), "\n") {
		t := strings.TrimSpace(l)
		switch {
		case fence != "":
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
		case t == "":
			flush()
			continue
		default:
			fence = fenceOf(t)
		}
		at = append(at, l)
	}
	flush()
	return out
}

func (how Prose) blocks(all string) (out []gunim.Node) {
	lines := strings.Split(all, "\n")
	var para []string
	flush := func() {
		if words := strings.TrimSpace(strings.Join(para, " ")); words != "" {
			out = append(out, how.line(words))
		}
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		trimmed := strings.TrimSpace(l)
		if fence := fenceOf(trimmed); fence != "" {
			flush()
			language := strings.TrimSpace(trimmed[len(fence):])
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				code = append(code, lines[i])
			}
			out = append(out, how.code(strings.Join(code, "\n"), language))
			continue
		}
		l = tags.ReplaceAllString(l, "")
		trimmed = strings.TrimSpace(l)
		switch m := bullet.FindStringSubmatch(l); {
		case trimmed == "":
			flush()
		case header.MatchString(trimmed):
			flush()
			out = append(out, how.set(how.spans(header.FindStringSubmatch(trimmed)[1], widget.MediumFont)))
		case rule.MatchString(l):
			flush()
			out = append(out, widget.NewDivider())
		case strings.HasPrefix(trimmed, "|"): // a table, whose columns line up in one face
			flush()
			out = append(out, how.set([]widget.RichSpan{{Text: trimmed, Face: widget.MonoFont}}))
		case strings.HasPrefix(strings.TrimSpace(lines[i]), ">"): // as it was written, which the loop goes by
			flush()
			var said []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">"); i++ {
				said = append(said, strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">"), " "))
			}
			i--
			in := how
			in.Quiet = true
			out = append(out, setIn(Markdown(strings.Join(said, "\n"), in), 14))
		case m != nil:
			flush()
			item := []string{m[4]}
			for i+1 < len(lines) { // a line that goes on
				next := lines[i+1]
				if strings.TrimSpace(next) == "" || !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") || bullet.MatchString(next) || fenceOf(strings.TrimSpace(next)) != "" {
					break
				}
				item = append(item, strings.TrimSpace(next))
				i++
			}
			mark := "•"
			if m[2] != "" {
				mark = m[2] + "."
			}
			if m[3] != "" {
				if mark = "☐"; m[3] != " " {
					mark = "☑"
				}
			}
			dot := widget.NewLabel(mark)
			dot.Color = widget.Placeholder
			words := how.line(strings.Join(item, " "))
			row := widget.Row(dot, words)
			row.Grow(words, 1)
			row.Gap, row.Cross = theme.Fixed[float32](8), widget.CrossStart
			out = append(out, setIn(row, 6+8*float32(len(strings.ReplaceAll(m[1], "\t", "    ")))))
		default:
			para = append(para, trimmed)
		}
	}
	flush()
	return out
}

func fenceOf(l string) string {
	for _, c := range []string{"```", "~~~"} {
		if strings.HasPrefix(l, c) {
			return l[:len(l)-len(strings.TrimLeft(l, c[:1]))]
		}
	}
	return ""
}

func setIn(n gunim.Node, by float32) gunim.Node {
	b := widget.NewBox(n)
	b.Padding = theme.Fixed(geom.Insets{Left: by})
	return b
}

func (how Prose) set(spans []widget.RichSpan) gunim.Node {
	r := widget.NewRichText(spans...)
	r.LineScale = 1.15
	return r
}

func (how Prose) line(words string) gunim.Node { return how.set(how.spans(words, widget.Font)) }

// spans takes the marks within a line apart.
func (how Prose) spans(words string, face theme.Token[*text.Face]) (out []widget.RichSpan) {
	put := func(s widget.RichSpan) {
		if s.Text == "" {
			return
		}
		if how.Quiet && s.OnClick == nil {
			s.Ink = widget.Placeholder
		}
		out = append(out, s)
	}
	at := 0
	for _, m := range inline.FindAllStringSubmatchIndex(words, -1) {
		put(widget.RichSpan{Text: words[at:m[0]], Face: face})
		at = m[1]
		part := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return words[m[2*i]:m[2*i+1]]
		}
		switch {
		case part(1) != "":
			s := widget.RichSpan{Text: strings.TrimSpace(part(2)), Code: true}
			if how.File != nil {
				if to, ok := how.File(s.Text); ok {
					s.OnClick = func(u *gunim.UI) gunim.Intent { how.Open(to, u); return nil }
				}
			}
			put(s)
		case part(6) != "":
			put(how.link(part(5), part(6), face))
		case part(10) != "":
			url := strings.TrimRight(part(10), ".,;:!?")
			put(how.link(url, url, face))
			at = m[20] + len(url)
		case part(11) != "":
			put(how.link(part(11), part(11), face))
		case part(4) != "":
			put(widget.RichSpan{Text: "[" + part(4) + "]", Face: face})
		case part(7)+part(8) != "":
			put(widget.RichSpan{Text: part(7) + part(8), Face: widget.MediumFont})
		default:
			put(widget.RichSpan{Text: part(9), Face: face})
		}
	}
	put(widget.RichSpan{Text: words[at:], Face: face})
	return out
}

func (how Prose) link(words, to string, face theme.Token[*text.Face]) widget.RichSpan {
	s := widget.RichSpan{Text: words, Face: face}
	if how.File != nil {
		if at, ok := how.File(to); ok {
			s.OnClick = func(u *gunim.UI) gunim.Intent { how.Open(at, u); return nil }
			return s
		}
	}
	if strings.HasPrefix(to, "https://") || strings.HasPrefix(to, "http://") {
		s.OnClick = func(*gunim.UI) gunim.Intent { return Link{URL: to} }
	}
	return s
}

var inks = map[syntax.Kind]theme.Token[color.NRGBA]{syntax.Keyword: widget.SyntaxKeyword, syntax.Builtin: widget.SyntaxBuiltin, syntax.Type: widget.SyntaxType,
	syntax.Function: widget.SyntaxFunction, syntax.String: widget.SyntaxString, syntax.Number: widget.SyntaxNumber, syntax.Comment: widget.SyntaxComment}

// code is a block of code in colour, with a button that copies it.
func (how Prose) code(words, language string) gunim.Node {
	words = strings.ReplaceAll(words, "\t", "    ")
	var spans []widget.RichSpan
	runes := []rune(words)
	at := 0
	put := func(to int, ink theme.Token[color.NRGBA]) {
		if to = min(to, len(runes)); to > at {
			spans = append(spans, widget.RichSpan{Text: string(runes[at:to]), Face: widget.MonoFont, Size: widget.CodeSize, Ink: ink})
			at = to
		}
	}
	if language, _, _ = strings.Cut(language, " "); how.Colour != nil && utf8.ValidString(words) {
		if name, ok := map[string]string{"typescript": "ts", "javascript": "js", "golang": "go", "bash": "sh", "shell": "sh"}[language]; ok {
			language = name
		}
		if hl := how.Colour("x." + language); hl != nil {
			for _, t := range hl(words) {
				put(t.Start, widget.Ink)
				put(t.End, inks[t.Kind])
			}
		}
	}
	put(len(runes), widget.Ink)
	copied := widget.NewIconButton(icon.Copy, "Copy")
	copied.OnClick = func(u *gunim.UI) gunim.Intent { u.SetClipboard(words); return nil }
	set := widget.NewRichText(spans...)
	row := widget.Row(set, copied)
	row.Grow(set, 1)
	row.Cross = widget.CrossStart
	box := widget.NewBox(row)
	box.Fill, box.Edge, box.Sides = widget.CodeEditorFill, widget.DividerInk, widget.EdgeTop|widget.EdgeRight|widget.EdgeBottom|widget.EdgeLeft
	box.Padding = theme.Fixed(geom.Insets{Left: 12, Right: 4, Top: 6, Bottom: 8})
	return box
}

// Plain is a text without what isn't meant to be seen, for where there is only room for lines.
func Plain(words string) string {
	return strings.TrimSpace(tags.ReplaceAllString(comment.ReplaceAllString(words, ""), ""))
}
