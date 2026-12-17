// Package symbols finds what a file declares by how its lines look. It is quick and needs nothing but the text, and is wrong
// now and then, so what it finds is told as a match by name.
package symbols

import (
	"path"
	"regexp"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// form is how a declaration of a kind looks. The name is its last group.
type form struct {
	is   *regexp.Regexp
	kind bool // it declares a type
}

func forms(types, others string) []form {
	return []form{{regexp.MustCompile(types), true}, {regexp.MustCompile(others), false}}
}

var (
	goForms = forms(`^type\s+(\w+)`, `^func\s+(?:\([^)]*\)\s*)?(\w+)|^(?:var|const)\s+(\w+)`)
	// Inside "type (", "var (" and "const (" each line set in by one tab declares something.
	goBlock = regexp.MustCompile(`^(type|var|const)\s*\($`)
	goInner = regexp.MustCompile(`^\t(\w+)`)

	scriptForms = forms(
		`^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:class|interface|type|enum|namespace)\s+([A-Za-z_$][\w$]*)`,
		`^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:async\s+)?function\b\s*\*?\s*([A-Za-z_$][\w$]*)`+
			`|^(?:export\s+)?(?:declare\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)`+
			`|^(?:\t{1,2}|\s{2,4})(?:(?:public|private|protected|static|override|async|get|set)\s+)*([A-Za-z_$#][\w$]*)\s*(?:<[^>]*>)?\([^;]*\{$`+
			`|^(?:\t|\s{2,4})(?:(?:public|private|protected|static|readonly|override)\s+)+([A-Za-z_$#][\w$]*)\s*[?!:=]`)
	phpForms = forms(
		`^\s*(?:(?:abstract|final|readonly)\s+)*(?:class|interface|trait|enum)\s+(\w+)`,
		`^\s*(?:(?:abstract|final|public|protected|private|static)\s+)*function\s+&?(\w+)`+
			`|^\s*(?:(?:final|public|protected|private)\s+)*const\s+(?:\w+\s+)?(\w+)\s*=`+
			`|^\s*(?:public|protected|private|static|var)\s+(?:[^$()=]+\s)?\$(\w+)`)

	// words look like a method's name in a script, and aren't.
	words = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true, "function": true, "super": true, "with": true}
)

// Language is the family of languages a file belongs to, whose files can use each other's names, or "".
func Language(file string) string {
	switch strings.ToLower(path.Ext(file)) {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return "ts"
	case ".php":
		return "php"
	}
	return ""
}

// Of finds what a file declares. The names don't hold on to text.
func Of(file, text string) (out []model.Symbol) {
	var all []form
	language := Language(file)
	switch language {
	case "go":
		all = goForms
	case "ts":
		all = scriptForms
	case "php":
		all = phpForms
	default:
		return nil
	}
	n, block := -1, ""
	for line := range strings.Lines(text) {
		n++
		if len(line) > 500 { // a program wrote it
			continue
		}
		line = strings.TrimRight(line, " \t\r\n")
		if language == "go" {
			if m := goBlock.FindStringSubmatch(line); m != nil {
				block = m[1]
				continue
			}
			if block != "" {
				if m := goInner.FindStringSubmatchIndex(line); m != nil {
					out = append(out, model.Symbol{Name: strings.Clone(line[m[2]:m[3]]), Path: file, Line: n, Col: m[2], Type: block == "type"})
				}
				if line == ")" {
					block = ""
				}
				continue
			}
			if line == "" || line[0] != 'f' && line[0] != 't' && line[0] != 'v' && line[0] != 'c' {
				continue
			}
		}
		for _, f := range all {
			m := f.is.FindStringSubmatchIndex(line)
			if m == nil {
				continue
			}
			for i := 2; i < len(m); i += 2 {
				if m[i] >= 0 && !words[line[m[i]:m[i+1]]] {
					out = append(out, model.Symbol{Name: strings.Clone(line[m[i]:m[i+1]]), Path: file, Line: n, Col: m[i], Type: f.kind})
				}
			}
			break
		}
	}
	return out
}
