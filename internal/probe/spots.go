package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/lsp"
	"github.com/marrasen/granska/internal/proc"
	"github.com/marrasen/granska/internal/servers"
)

// language is how one kind of code is tried out: which files it has, the folder its server starts in, and where in the
// code there is a name worth jumping from.
type language struct {
	name  string
	ends  []string
	roots []string         // files whose folder the server starts in, the nearest one up from the code
	name1 []*regexp.Regexp // the first group is the name
	start func(context.Context, servers.Dir, string) (proc.Spec, error)
}

var languages = []language{
	{
		name: "Go", ends: []string{".go"}, roots: []string{"go.work", "go.mod"},
		name1: []*regexp.Regexp{regexp.MustCompile(`\b[a-z]\w*\.([A-Za-z]\w+)\(`)},
		start: func(ctx context.Context, d servers.Dir, work string) (proc.Spec, error) {
			bin, err := d.Gopls(ctx)
			if err != nil {
				return proc.Spec{}, err
			}
			// Lookups ignore the user's go settings, so they are told where the modules are.
			mods, err := proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: work, Path: "go", Args: []string{"env", "GOMODCACHE"}})
			return proc.Spec{Kind: proc.GoLookup, Path: bin, Env: []string{
				"GOMEMLIMIT=500MiB", "GOPLSCACHE=" + filepath.Join(work, "gopls-cache"), "GOMODCACHE=" + strings.TrimSpace(string(mods)),
			}}, err
		},
	},
	{
		name: "TypeScript", ends: []string{".tsx", ".ts"}, roots: []string{"tsconfig.json", "package.json"},
		name1: []*regexp.Regexp{regexp.MustCompile(`<([A-Z]\w+)[\s/>]`), regexp.MustCompile(`\b(use[A-Z]\w+)\(`), regexp.MustCompile(`= ([a-z]\w+)\(`)},
		start: func(ctx context.Context, d servers.Dir, _ string) (proc.Spec, error) {
			bin, err := d.TypeScript(ctx)
			return proc.Spec{Kind: proc.Server, Path: bin, Args: []string{"--lsp", "--stdio"}}, err
		},
	},
	{
		name: "PHP", ends: []string{".php"}, roots: []string{"composer.json"},
		name1: []*regexp.Regexp{regexp.MustCompile(`\$this->(\w+)\(`), regexp.MustCompile(`\bnew ([A-Z]\w+)`), regexp.MustCompile(`\b([A-Z]\w+)::`)},
		start: func(ctx context.Context, d servers.Dir, _ string) (proc.Spec, error) {
			bin, err := d.PHPantom(ctx)
			return proc.Spec{Kind: proc.Server, Path: bin}, err
		},
	},
}

// has reports whether file is in the language and code a person wrote: no declarations, tests or fetched packages.
func (l language) has(file string) bool {
	if strings.Contains("/"+file, "/vendor/") || strings.Contains("/"+file, "/node_modules/") || strings.HasSuffix(file, ".d.ts") {
		return false
	}
	return slices.Contains(l.ends, path.Ext(file))
}

// rootOf is the folder in tree the server starts in for file: the nearest one up that has one of the root files.
func (l language) rootOf(tree, file string) string {
	for _, r := range l.roots {
		for d := path.Dir(file); ; d = path.Dir(d) {
			if _, err := os.Stat(filepath.Join(tree, filepath.FromSlash(d), r)); err == nil {
				return d
			}
			if d == "." {
				break
			}
		}
	}
	return "."
}

// spots finds up to n names to jump from, below the folder where most of the files are, at most three in a file. The
// files come in order of interest.
func (l language) spots(tree string, files []string, n int) (root string, out []lsp.Place) {
	count := map[string]int{}
	rootOf := map[string]string{}
	for _, f := range files {
		d := path.Dir(f)
		if _, ok := rootOf[d]; !ok {
			rootOf[d] = l.rootOf(tree, f)
		}
		count[rootOf[d]]++
	}
	for r, c := range count {
		if c > count[root] || c == count[root] && r < root {
			root = r
		}
	}
	for _, f := range files {
		if rootOf[path.Dir(f)] != root {
			continue
		}
		full := filepath.Join(tree, filepath.FromSlash(f))
		b, err := os.ReadFile(full)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		here, number := 0, 0
		for line := range bytes.Lines(b) {
			s := strings.TrimSpace(string(line))
			comment := strings.HasPrefix(s, "//") || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "/*") || strings.HasPrefix(s, "#")
			for _, re := range l.name1 {
				if m := re.FindSubmatchIndex(line); m != nil && !comment && here < 3 {
					out = append(out, lsp.Place{File: full, Line: number, Col: m[2] + 1})
					here++
					break
				}
			}
			number++
			if len(out) == n {
				return root, out
			}
		}
	}
	return root, out
}

// trial is what one run of a server showed.
type trial struct {
	first         time.Duration // from the start of the server to its first right answer
	later         []time.Duration
	found, asked  int
	importOnly    int // jumps that ended in the file they began in, on a line that imports the name
	usages        int
	usagesTook    time.Duration
	peak, settled int64
	failures      []string
}

// try starts a server in root and jumps from every spot.
func try(ctx context.Context, s proc.Spec, root string, spots []lsp.Place) (t trial, err error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	began := time.Now()
	sv, err := lsp.Start(ctx, s, root)
	if err != nil {
		return t, err
	}
	defer sv.Stop()
	// Watched from the side, since the peak comes while the server loads.
	stop, peak := make(chan struct{}), make(chan int64)
	go func() {
		var most int64
		for {
			most = max(most, sv.Process.Memory())
			select {
			case <-stop:
				peak <- most
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}()
	defer func() {
		close(stop)
		t.peak = <-peak
	}()
	if err := firstAnswer(ctx, sv, spots); err != nil {
		return t, err
	}
	t.first = time.Since(began)
	var ours *lsp.Place // a name the project itself declares, to ask the usages of
	for _, p := range spots {
		from := time.Now()
		where, err := sv.Definition(ctx, p)
		t.asked++
		if err != nil && len(t.failures) < 3 {
			t.failures = append(t.failures, err.Error())
		}
		if len(where) == 0 {
			continue
		}
		file, _ := lsp.Path(where[0].URI)
		if len(where) == 1 && same(file, p.File) && imports(file, where[0].Range.Start.Line) {
			t.importOnly++
			continue
		}
		if rel, err := filepath.Rel(root, file); ours == nil && err == nil && filepath.IsLocal(rel) && !strings.Contains(rel, "node_modules") {
			ours = &p
		}
		t.found++
		t.later = append(t.later, time.Since(from))
	}
	if ours != nil {
		from := time.Now()
		uses, err := sv.References(ctx, *ours)
		if err != nil {
			t.failures = append(t.failures, "usages: "+err.Error())
		}
		t.usages, t.usagesTook = len(uses), time.Since(from)
	}
	time.Sleep(4 * time.Second)
	t.settled = sv.Process.Memory()
	return t, nil
}

// firstAnswer goes round the spots until one of them leads somewhere, as a server may answer "nothing" until it has
// read the code.
func firstAnswer(ctx context.Context, sv *lsp.Server, spots []lsp.Place) error {
	var last error
	for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		for _, p := range spots {
			where, err := sv.Definition(ctx, p)
			if len(where) > 0 {
				return nil
			}
			if err != nil {
				last = err
			}
			select {
			case <-sv.Done():
				return fmt.Errorf("the server ended: %s", sv.Process.Complaint())
			case <-ctx.Done():
				return fmt.Errorf("no answer in time: %s", sv.Process.Complaint())
			default:
			}
		}
	}
	return errors.Join(errors.New("none of the jumps led anywhere"), last)
}

func same(a, b string) bool {
	if proc.Windows {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// imports reports whether a line looks like a part of an import.
func imports(file string, line int) bool {
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	lines := strings.Split(string(b), "\n")
	for i := line; i >= 0 && i < len(lines) && i > line-30; i-- {
		s := strings.TrimSpace(lines[i])
		if strings.HasPrefix(s, "import ") || strings.HasPrefix(s, "use ") {
			return true
		}
		if strings.HasSuffix(s, ";") && i != line {
			return false
		}
	}
	return false
}

func (t trial) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "first jump %.2f s, %d of %d jumps found", t.first.Seconds(), t.found, t.asked)
	if t.importOnly > 0 {
		fmt.Fprintf(&b, ", %d stopped at the import", t.importOnly)
	}
	if len(t.later) > 0 {
		slices.Sort(t.later)
		fmt.Fprintf(&b, ", later ones %d ms in the middle, %d ms at worst", t.later[len(t.later)/2].Milliseconds(), t.later[len(t.later)-1].Milliseconds())
	}
	fmt.Fprintf(&b, "; %d usages in %d ms; memory %d MB at most, %d MB settled", t.usages, t.usagesTook.Milliseconds(), t.peak>>20, t.settled>>20)
	for _, f := range t.failures {
		b.WriteString("\n      " + strings.ReplaceAll(f, "\n", " "))
	}
	return b.String()
}
