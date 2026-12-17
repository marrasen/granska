package window

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/gunim/syntax"
)

func HL(p string) syntax.Highlighter {
	switch filepath.Ext(p) {
	case ".tsx", ".jsx", ".js":
		return tsx.TSX
	case ".ts":
		return tsx.TS
	}
	return syntax.ForName(p)
}

// Generate makes a change of about changed lines over at most n real files below root, plus one new file of big lines.
func Generate(root string, n, changed, big int) (m *Model, finding, reading time.Duration, err error) {
	began := time.Now()
	rnd := rand.New(rand.NewPCG(1, 2))
	var paths []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if HL(p) != nil && Code[strings.ToLower(filepath.Ext(p))] {
			if st, err := d.Info(); err == nil && st.Size() > 1500 && st.Size() < 400000 {
				paths = append(paths, p)
			}
		}
		if len(paths) == n {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	if len(paths) == 0 {
		return nil, 0, 0, errors.New("found no code to make a diff of")
	}
	finding = time.Since(began)
	m = &Model{}
	per := changed / len(paths)
	var lines []string
	for _, p := range paths {
		from := time.Now()
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, 0, 0, err
		}
		reading += time.Since(from)
		src := strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		if filepath.Ext(p) == filepath.Ext(paths[0]) && len(lines) < big {
			lines = append(lines, strings.Split(src, "\n")...)
		}
		rel, _ := filepath.Rel(root, p)
		m.addFile(filepath.ToSlash(rel), src, per, rnd)
	}
	for len(lines) < big {
		lines = append(lines, lines...)
	}
	name := "one-big-file" + filepath.Ext(paths[0])
	f := int32(len(m.Files))
	m.Files = append(m.Files, File{Path: name, New: NewText(strings.Join(lines[:big], "\n"), HL(name)), Old: NewText("", nil), Added: big})
	m.Rows = append(m.Rows, Row{File: f, Old: -1, New: -1, Op: Head})
	for i := range big {
		m.Rows = append(m.Rows, Row{File: f, Old: -1, New: int32(i), Op: Add})
	}
	m.Index()
	return m, finding, reading, nil
}

// Code are the kinds of file the diff is made of.
var Code = map[string]bool{".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".php": true}

func (m *Model) addFile(path, src string, per int, rnd *rand.Rand) {
	news := strings.Split(src, "\n")
	var olds []string
	type r = Row
	f := int32(len(m.Files))
	var rows []r
	hunks := max(1, per/8)
	start := map[int]bool{}
	for range hunks {
		start[rnd.IntN(len(news))] = true
	}
	fl := File{Path: path}
	for i := 0; i < len(news); {
		if !start[i] {
			rows = append(rows, r{File: f, Old: int32(len(olds)), New: int32(i)})
			olds = append(olds, news[i])
			i++
			continue
		}
		k := min(1+rnd.IntN(7), len(news)-i)
		for j := range k {
			rows = append(rows, r{File: f, Old: int32(len(olds)), New: -1, Op: Del, Pair: int16(k)})
			o := news[i+j]
			if w := strings.Fields(o); len(w) > 0 {
				o = strings.Replace(o, w[rnd.IntN(len(w))], "oldName", 1)
			}
			olds = append(olds, o)
		}
		for j := range k {
			rows = append(rows, r{File: f, Old: -1, New: int32(i + j), Op: Add, Pair: int16(-k)})
		}
		fl.Added += k
		fl.Deleted += k
		i += k
	}
	fl.New, fl.Old = NewText(src, HL(path)), NewText(strings.Join(olds, "\n"), HL(path))
	// Three lines of context round each change.
	keep := make([]bool, len(rows))
	for i, x := range rows {
		if x.Op != Same {
			for j := max(0, i-3); j < min(len(rows), i+4); j++ {
				keep[j] = true
			}
		}
	}
	m.Files = append(m.Files, fl)
	m.Rows = append(m.Rows, r{File: f, Old: -1, New: -1, Op: Head})
	for i, x := range rows {
		if keep[i] {
			if i > 0 && !keep[i-1] {
				m.Rows = append(m.Rows, r{File: f, Old: -1, New: -1, Op: Hunk})
			}
			m.Rows = append(m.Rows, x)
		}
	}
}
