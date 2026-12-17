package browse

import (
	"cmp"
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// Index makes the list of what the project declares, if it isn't made, and returns it.
func (f *Flow) Index(ctx context.Context, old bool) ([]model.Symbol, error) {
	f.indexing.Lock()
	defer f.indexing.Unlock()
	i := side(old)
	if f.symbols[i] == nil {
		all, err := f.world.Symbols(ctx, f.commit(old))
		if err != nil {
			return nil, err
		}
		f.symbols[i] = append([]model.Symbol{}, all...)
	}
	return f.symbols[i], nil
}

// paths are the files of the project on one side of the change.
func (f *Flow) paths(ctx context.Context, old bool) ([]string, error) {
	f.indexing.Lock()
	defer f.indexing.Unlock()
	i := side(old)
	if f.files1[i] == nil {
		all, err := f.world.Files(ctx, f.commit(old))
		if err != nil {
			return nil, err
		}
		f.files1[i] = append([]string{}, all...)
	}
	return f.files1[i], nil
}

// guess finds where a name may be declared, by the name alone. at is the import that brings it into the file, or from.
func (f *Flow) guess(ctx context.Context, at, from model.Spot, name string) (a Answer, ok bool, err error) {
	if name = strings.TrimPrefix(name, "$"); name == "" || at.Outside {
		return a, false, nil
	}
	all, err := f.Index(ctx, from.Old)
	if err != nil {
		return a, false, err
	}
	text, err := f.text(ctx, at)
	if err != nil {
		return a, false, err
	}
	if imports(text, at.Line) {
		files, err := f.paths(ctx, from.Old)
		if err != nil {
			return a, false, err
		}
		module, first := imported(text, at.Line, name)
		if file := resolve(files, at.Path, module); file != "" {
			to := model.Spot{Path: file, Old: from.Old}
			if i := slices.IndexFunc(all, func(s model.Symbol) bool { return s.Path == file && s.Name == first }); i >= 0 {
				to.Line, to.Col, to.Len = all[i].Line, all[i].Col, len(all[i].Name)
			} else if l, err := f.text(ctx, to); err == nil {
				before, _, found := strings.Cut(l, "export default")
				if found && first == name {
					to.Line = strings.Count(before, "\n")
				}
			}
			return Answer{To: to, ByName: true}, true, nil
		}
		name = first
	}
	var found []model.Symbol
	family := f.world.Engine("", from.Path).Language
	for _, s := range all {
		here := s.Path == from.Path && s.Line == from.Line
		if s.Name == name && !here && (family == "" || f.world.Engine("", s.Path).Language == family) {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		return a, false, nil
	}
	slices.SortStableFunc(found, func(a, b model.Symbol) int { return cmp.Compare(near(b.Path, from.Path), near(a.Path, from.Path)) })
	spot := func(s model.Symbol) model.Spot {
		return model.Spot{Path: s.Path, Old: from.Old, Line: s.Line, Col: s.Col, Len: len(s.Name)}
	}
	if len(found) == 1 || found[0].Path == from.Path && found[1].Path != from.Path {
		return Answer{To: spot(found[0]), ByName: true}, true, nil
	}
	u := &Uses{Kind: Declared, Of: name, ByName: true, Total: len(found)}
	var files []string
	for _, s := range found[:min(len(found), 100)] {
		u.List = append(u.List, Use{At: spot(s)})
		files = append(files, s.Path)
	}
	texts, err := f.world.Texts(ctx, f.commit(from.Old), files)
	if err != nil {
		return a, false, err
	}
	for i := range u.List {
		u.List[i].Line = strings.TrimSpace(line(string(texts[i]), u.List[i].At.Line))
		u.List[i].Changed = f.touched(u.List[i].At)
	}
	return Answer{Uses: u, ByName: true}, true, nil
}

// near is how many of the folders of two files are the same, and one more for the same file.
func near(a, b string) int {
	if a == b {
		return 1 << 20
	}
	as, bs := strings.Split(path.Dir(a), "/"), strings.Split(path.Dir(b), "/")
	n := 0
	for n < min(len(as), len(bs)) && as[n] == bs[n] {
		n++
	}
	return n
}

// named lists where a name stands in files of the same language, whatever it stands for there. Unless in is nil, it lists
// those in these files only.
func (f *Flow) named(ctx context.Context, from model.Spot, name string, in map[string]bool) (*Uses, error) {
	language := f.world.Engine("", from.Path).Language
	u, err := f.search(ctx, from.Old, name, func(m *model.Match) bool {
		if in != nil && !in[m.At.Path] {
			return false
		}
		at := word(m.Text, name, m.At.Col)
		if at >= 0 {
			m.At.Col = at
		}
		return at >= 0 && f.world.Engine("", m.At.Path).Language == language
	})
	if u != nil {
		u.Kind, u.ByName = Used, true
	}
	return u, err
}

// word is where a name first stands by itself in a line, from a byte on, or -1.
func word(l, name string, at int) int {
	for {
		i := strings.Index(l[min(at, len(l)):], name)
		if i < 0 {
			return -1
		}
		at += i
		if to := at + len(name); (at == 0 || !letter(l[at-1])) && (to == len(l) || !letter(l[to])) {
			return at
		}
		at++
	}
}

func letter(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// Search finds a text in the project as it is after the change.
func (f *Flow) Search(ctx context.Context, text string) (*Uses, error) {
	return f.search(ctx, false, text, func(*model.Match) bool { return true })
}

func (f *Flow) search(ctx context.Context, old bool, text string, keep func(*model.Match) bool) (*Uses, error) {
	found, more, err := f.world.Search(ctx, f.commit(old), text, 20*listed)
	if err != nil {
		return nil, err
	}
	u := &Uses{Kind: Found, Of: text, More: more}
	for _, m := range found {
		if !keep(&m) {
			continue
		}
		if u.Total++; len(u.List) == listed {
			continue
		}
		m.At.Old = old
		l := m.Text
		if m.At.Col > 150 { // the start of so long a line says nothing
			l = "…" + l[model.Bytes(l, max(0, model.Units(l, m.At.Col)-60)):]
		}
		u.List = append(u.List, Use{At: m.At, Line: strings.TrimSpace(l), Changed: f.touched(m.At)})
	}
	return u, nil
}

var (
	importing = regexp.MustCompile(`^\s*(?:import\b[^(]|use\s+[\w\\]|export\s*(?:type\s*)?\{)`)
	from      = regexp.MustCompile(`(?:from|import|require\()\s*["']([^"']+)["']`)
)

// imports reports whether a line is part of an import, which may take several.
func imports(text string, at int) bool {
	lines := strings.Split(text, "\n")
	for i := at; i >= 0 && i < len(lines) && i > at-100; i-- {
		if i != at && strings.ContainsAny(lines[i], ";()='\"") {
			return false // an import that ended, or something else
		}
		if importing.MatchString(lines[i]) {
			return true
		}
	}
	return false
}

// imported is the module that the import at a line reads, and what it calls a name there.
func imported(text string, at int, name string) (module, first string) {
	lines := strings.Split(text, "\n")
	if at < 0 || at >= len(lines) {
		return "", name
	}
	rest := strings.Join(lines[at:min(len(lines), at+100)], "\n")
	m := from.FindStringSubmatchIndex(rest)
	if m == nil {
		return "", name
	}
	first = name
	if as := regexp.MustCompile(`([\w$]+)\s+as\s+` + regexp.QuoteMeta(name) + `\b`).FindStringSubmatch(rest[:m[0]]); as != nil {
		first = as[1]
	}
	return rest[m[2]:m[3]], first
}

// endings are what an import leaves out of a file's name, the likeliest first.
var endings = []string{"", ".ts", ".tsx", ".d.ts", ".js", ".jsx", ".mjs", ".vue", "/index.ts", "/index.tsx", "/index.js", "/index.jsx"}

// resolve finds the file of the project that an import of module in the file at means, or "". One that doesn't start with a
// dot may count from any folder, as tsconfig.json's baseUrl has it, so the nearest file that fits is taken.
func resolve(files []string, at, module string) string {
	best, nearest := "", -1
	if strings.HasPrefix(module, ".") {
		module = path.Join(path.Dir(at), module)
		for _, e := range endings {
			if slices.Contains(files, module+e) {
				return module + e
			}
		}
		return ""
	}
	module = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(module, "@/"), "~/"), "#/")
	if !strings.Contains(module, "/") { // more likely a package
		return ""
	}
	for _, e := range endings {
		for _, f := range files {
			if n := near(f, at); n > nearest && (f == module+e || strings.HasSuffix(f, "/"+module+e)) {
				best, nearest = f, n
			}
		}
	}
	return best
}
