// Package browse follows names through the code of a change: to where they are declared, to where they are used, and back.
package browse

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/granska/internal/diff"
	"github.com/marrasen/granska/internal/model"
)

// Server looks names up in one checkout.
type Server interface {
	Definition(ctx context.Context, at model.Point) ([]model.Point, error)
	// Usages are where a name is used, and the packages that weren't there to look in.
	Usages(ctx context.Context, at model.Point) (uses []model.Point, missing Missing, err error)
	// Implementations are what fits an interface or its method, or the interfaces that a type or a method fits.
	Implementations(ctx context.Context, at model.Point) (found []model.Point, missing Missing, err error)
	Hover(ctx context.Context, at model.Point) (string, error)
	Gone() bool // it has ended by itself
	Stop()
}

// Engine names a language server: the family of languages it knows, and the folder it runs in.
type Engine struct{ Language, Root string }

// World is what the flow needs from outside.
type World interface {
	// Checkout puts a commit's files in a folder, if they aren't there, and returns it.
	Checkout(ctx context.Context, commit string, old bool) (string, error)
	// Engine is the server for a file in a checkout. One with no Language knows nothing of such a file.
	Engine(dir, file string) Engine
	// Start starts a server for a file, or returns [Absent].
	Start(ctx context.Context, dir string, e Engine, file string) (Server, error)
	// Install downloads the server for a language.
	Install(ctx context.Context, language string, say func(string)) error
	// Fetch downloads the packages that a file's project needs.
	Fetch(ctx context.Context, dir, file string, say func(string)) error
	Texts(ctx context.Context, commit string, files []string) ([][]byte, error)
	Files(ctx context.Context, commit string) ([]string, error)
	// Lend has the checkouts use the packages installed in a checkout of the user's, and Lent reports whether they do.
	Lend(ctx context.Context, from string) error
	Lent() bool
	// Symbols are what a commit's files declare, by how their lines look.
	Symbols(ctx context.Context, commit string) ([]model.Symbol, error)
	// Search finds a text, in up to most places.
	Search(ctx context.Context, commit, text string, most int) (found []model.Match, more bool, err error)
	Read(file string) ([]byte, error)
	// Blame and History are what git knows of a file at a commit.
	Blame(ctx context.Context, commit, file string) (model.Blame, error)
	History(ctx context.Context, commit, file string) ([]model.Commit, error)
}

// ErrLanguage is the answer for a file in a language that can't be looked things up in.
var ErrLanguage = errors.New("code lookup only supports Go, TypeScript, JavaScript and PHP")

// ErrNothing is the answer where there is no name, or none that leads anywhere.
var ErrNothing = errors.New("no declaration found")

// Missing is the answer where packages aren't on this computer. A download may bring Packages, but not Lost. Unread are
// files of the project that hold the name asked about, and that the server didn't read.
type Missing struct{ Packages, Lost, Unread []string }

func (m *Missing) Error() string {
	if len(m.Packages) > 0 {
		return "These packages aren't on this computer: " + some(m.Packages)
	}
	return "Go can't find " + some(m.Lost) + ". Downloading won't help: it may be generated code that isn't committed, or missing from go.mod or go.sum"
}

// Absent is the answer where the language's server has not been downloaded yet.
type Absent struct{ Language, Name, Size string }

func (a *Absent) Error() string {
	return "Download " + a.Name + " (" + a.Size + ") for exact results. It's a one-time download"
}

// Unpacked is the answer where a name may come from a package, and no packages are in granska's copy of the project.
type Unpacked struct{ Name string }

func (u *Unpacked) Error() string {
	return "It may come from a dependency, and granska's copy of the project has none installed. If you have a checkout of this project with its dependencies installed, granska can use it"
}

// some are the first of a list.
func some(list []string) string {
	if len(list) > 3 {
		list = append(append([]string{}, list[:3]...), fmt.Sprintf("%d more", len(list)-3))
	}
	return strings.Join(list, ", ")
}

// Use is a place where a name is used.
type Use struct {
	At      model.Spot
	Line    string
	Changed bool // the change touched this line
	// In is the function that a call is in, and InAt where that is declared. It is empty for a call outside functions.
	In   string
	InAt model.Spot
}

// Kind says what a list of places is of.
type Kind int

// The kinds of list.
const (
	Used     Kind = iota // where a name is used
	Declared             // where a name may be declared
	Found                // where a text was found
	Called               // where a function is called
	Fitting              // what fits an interface, or the interfaces that something fits
)

// Uses is a list of places.
type Uses struct {
	Kind    Kind
	Of      string // the name or the text
	ByName  bool   // found by the name alone, so that other things of the same name are among them
	List    []Use
	Total   int  // may be more than are listed
	More    bool // and there are more than Total
	Beside  int  // for Called, the usages that don't call it
	Guessed int  // how many, the last of them, were found by the name alone, in files that the server doesn't read
	Missing Missing
}

// Answer is where a name leads: to a spot, or else to a list of places.
type Answer struct {
	To     model.Spot
	Uses   *Uses
	ByName bool  // found by the name alone, so it is the best guess
	Why    error // why there is nothing better than a guess, when granska can tell
	Peek   *Peek // for [Flow.Peek], what is at To
}

// File is a file to show, as it is before the change or after it, or of a library. It isn't changed once made.
type File struct {
	MR      model.MR
	At      model.Spot // the file's
	Text    string
	Changed [][2]int // the lines that the change touched, from 0, as half-open ranges
}

// Flow is the work behind the screen. Its methods wait for answers, and may be called at the same time.
type Flow struct {
	mr    model.MR
	files []diff.File
	world World

	mu      sync.Mutex
	dirs    [2]string // the checkouts: after the change, and before
	servers map[seat]Server
	idle    *time.Timer
	last    string // the project's file looked up from last
	lastOld bool
	offer   offer           // the last packages said to be missing
	tried   map[string]bool // those that a download didn't bring

	reading sync.Mutex // apart from the other, as a file must open also while a lookup takes its time
	texts   map[string]string

	indexing sync.Mutex // and an index takes its time too
	symbols  [2][]model.Symbol
	files1   [2][]string
}

// seat is a server's place among those that run.
type seat struct {
	old bool
	Engine
}

// offer is what a download is to bring: a language's server, or packages, and the file that needs them.
type offer struct {
	language  string
	dir, file string
	packages  []string
}

// sort moves the packages that a download already failed to bring to the lost ones, and keeps the rest to offer.
func (f *Flow) sort(m *Missing) {
	o := offer{dir: f.dirs[side(f.lastOld)], file: f.last}
	for _, p := range m.Packages {
		if f.tried[o.dir+p] {
			m.Lost = append(m.Lost, p)
		} else {
			o.packages = append(o.packages, p)
		}
	}
	if m.Packages = o.packages; len(o.packages) > 0 {
		f.offer = o
	}
}

// New makes the flow for a change.
func New(mr model.MR, files []diff.File, w World) *Flow {
	return &Flow{mr: mr, files: files, world: w, texts: map[string]string{}, tried: map[string]bool{}, servers: map[seat]Server{}}
}

// rest is how long a server may be idle before it is stopped, as it holds much memory.
const rest = 5 * time.Minute

// listed is how many usages are shown.
const listed = 1000

func side(old bool) int {
	if old {
		return 1
	}
	return 0
}

func (f *Flow) commit(old bool) string {
	if old {
		return f.mr.Base
	}
	return f.mr.Head
}

// Knows reports whether names in a file can be looked up.
func (f *Flow) Knows(file string) bool { return f.world.Engine("", file).Language != "" }

// Prepare makes the checkout before it is asked for, so that the first jump is sooner.
func (f *Flow) Prepare(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.dir(ctx, false)
	return err
}

func (f *Flow) dir(ctx context.Context, old bool) (string, error) {
	i := side(old)
	if f.dirs[i] == "" {
		dir, err := f.world.Checkout(ctx, f.commit(old), old)
		if err != nil {
			return "", err
		}
		f.dirs[i] = dir
	}
	return f.dirs[i], nil
}

// ask has the server answer about a spot. One that ended by itself is started once more.
func (f *Flow) ask(ctx context.Context, at model.Spot, question func(Server, model.Point) error) error {
	dir, err := f.dir(ctx, at.Old)
	if err != nil {
		return err
	}
	text, err := f.text(ctx, at)
	if err != nil {
		return err
	}
	p := model.Point{File: at.Path, Line: at.Line, Col: model.Units(line(text, at.Line), at.Col)}
	if !at.Outside {
		p.File = filepath.Join(dir, filepath.FromSlash(at.Path))
		f.last, f.lastOld = p.File, at.Old
	}
	i := seat{at.Old, f.world.Engine(dir, p.File)}
	if i.Language == "" {
		return ErrLanguage
	}
	if at.Outside { // the server that led there knows of it
		i.Root = dir
		for k := range f.servers {
			if k.old == at.Old && k.Language == i.Language {
				i = k
			}
		}
	}
	for again := true; ; again = false {
		if f.servers[i] == nil {
			s, err := f.world.Start(ctx, dir, i.Engine, p.File)
			if a := (*Absent)(nil); errors.As(err, &a) {
				f.offer = offer{language: a.Language}
			}
			if err != nil {
				return err
			}
			f.servers[i] = s
		}
		err = question(f.servers[i], p)
		if f.idle != nil {
			f.idle.Stop()
		}
		f.idle = time.AfterFunc(rest, f.Close)
		if !f.servers[i].Gone() {
			return err
		}
		f.servers[i].Stop()
		delete(f.servers, i)
		if !again {
			return err
		}
	}
}

// Close stops the servers. They start again when they are needed.
func (f *Flow) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.servers {
		s.Stop()
		delete(f.servers, i)
	}
}

// text is a file's text. Those of the repository come from git, as a checkout's files are slow to read the first time.
func (f *Flow) text(ctx context.Context, at model.Spot) (string, error) {
	f.reading.Lock()
	defer f.reading.Unlock()
	key := fmt.Sprint(at.Old, at.Path)
	if t, ok := f.texts[key]; ok {
		return t, nil
	}
	var b []byte
	if at.Outside {
		var err error
		if b, err = f.world.Read(at.Path); err != nil {
			return "", err
		}
	} else {
		got, err := f.world.Texts(ctx, f.commit(at.Old), []string{at.Path})
		if err != nil {
			return "", err
		}
		if b = got[0]; b == nil {
			return "", fmt.Errorf("couldn't read %s", at.Path)
		}
	}
	if len(f.texts) > 100 {
		clear(f.texts)
	}
	f.texts[key] = string(b)
	return string(b), nil
}

// line is line n of a text, from 0.
func line(text string, n int) string {
	for ; n > 0; n-- {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			return ""
		}
		text = text[i+1:]
	}
	l, _, _ := strings.Cut(text, "\n")
	return strings.TrimSuffix(l, "\r")
}

// spot is a place on disk as the rest of granska names it, with its column still in UTF-16.
func (f *Flow) spot(p model.Point, old bool) model.Spot {
	s := model.Spot{Path: p.File, Outside: true, Old: old, Line: p.Line, Col: p.Col, Len: p.Len}
	dir := f.dirs[side(old)] + string(filepath.Separator)
	if len(p.File) > len(dir) && (p.File[:len(dir)] == dir || filepath.Separator == '\\' && strings.EqualFold(p.File[:len(dir)], dir)) {
		s.Path, s.Outside = filepath.ToSlash(p.File[len(dir):]), false
	}
	return s
}

// inBytes turns a spot's column into bytes.
func inBytes(s model.Spot, l string) model.Spot {
	from := model.Bytes(l, s.Col)
	s.Len = model.Bytes(l[from:], s.Len)
	s.Col = from
	return s
}

// Follow finds where the name at a spot is declared. At the declaration itself it finds the usages instead. Where no server
// can tell, the name alone gives a guess.
func (f *Flow) Follow(ctx context.Context, from model.Spot, name string) (Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.follow(ctx, from, name, func() (Answer, error) {
		uses, err := f.usages(ctx, from, name)
		return Answer{Uses: uses}, err
	})
}

// follow finds where a name is declared. here answers at the declaration itself.
func (f *Flow) follow(ctx context.Context, from model.Spot, name string, here func() (Answer, error)) (Answer, error) {
	var found []model.Point
	err := f.ask(ctx, from, func(s Server, p model.Point) (err error) { found, err = s.Definition(ctx, p); return err })
	if m := (*Missing)(nil); errors.As(err, &m) {
		f.sort(m)
		return Answer{}, err
	}
	if ctx.Err() != nil {
		return Answer{}, ctx.Err()
	}
	at := from // where the name comes from as far as is known
	if err == nil && len(found) > 0 {
		to := f.spot(found[0], from.Old)
		text, err := f.text(ctx, to)
		if err != nil {
			return Answer{}, err
		}
		to = inBytes(to, line(text, to.Line))
		if to.Path != from.Path || to.Outside || !imports(text, to.Line) {
			if to.Path == from.Path && to.Line == from.Line && from.Col >= to.Col && from.Col <= to.Col+to.Len {
				return here()
			}
			return Answer{To: to}, nil
		}
		at = to
	}
	if err == nil {
		err = ErrNothing
	}
	a, ok, err2 := f.guess(ctx, at, from, name)
	switch {
	case err2 != nil:
		return Answer{}, err2
	case !ok && errors.Is(err, ErrNothing) && !f.world.Lent() && f.world.Engine("", from.Path).Language != "go":
		err = &Unpacked{name}
	}
	switch {
	case !ok && at != from: // the import is all there is
		return Answer{To: at, Why: err}, nil
	case !ok:
		return Answer{}, err
	}
	if !errors.Is(err, ErrNothing) && !errors.Is(err, ErrLanguage) {
		a.Why = err
	}
	return a, nil
}

// Usages finds where the name at a spot is used.
func (f *Flow) Usages(ctx context.Context, from model.Spot, name string) (*Uses, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usages(ctx, from, name)
}

func (f *Flow) usages(ctx context.Context, from model.Spot, name string) (*Uses, error) {
	u, err := f.list(ctx, from, name, Used, func(s Server, p model.Point) ([]model.Point, Missing, error) { return s.Usages(ctx, p) })
	if errors.Is(err, ErrLanguage) || errors.As(err, new(*Absent)) {
		return f.named(ctx, from, name)
	}
	var none *unused
	if errors.As(err, &none) && len(none.unread) > 0 {
		u, err = &Uses{Kind: Used, Of: name}, nil
		u.Missing.Unread = none.unread
	}
	if err != nil || len(u.Missing.Unread) == 0 {
		return u, err
	}
	if err := f.alsoNamed(ctx, u, from.Old, name); err != nil {
		return nil, err
	}
	if u.Total == 0 {
		return nil, &unused{name: name}
	}
	return u, nil
}

// alsoNamed adds to a list where the name stands in the files that the server didn't read.
func (f *Flow) alsoNamed(ctx context.Context, u *Uses, old bool, name string) error {
	var files []string
	for _, p := range u.Missing.Unread {
		files = append(files, f.spot(model.Point{File: p}, old).Path)
	}
	texts, err := f.world.Texts(ctx, f.commit(old), files)
	if err != nil {
		return err
	}
	for i, b := range texts {
		for n, l := range strings.Split(string(b), "\n") {
			for at := word(l, name, 0); at >= 0; at = word(l, name, at+len(name)) {
				if u.Total++; u.Guessed < listed {
					x := model.Spot{Path: files[i], Old: old, Line: n, Col: at, Len: len(name)}
					u.List, u.Guessed = append(u.List, Use{At: x, Line: strings.TrimSpace(l), Changed: f.touched(x)}), u.Guessed+1
				}
			}
		}
	}
	return nil
}

// unused is the answer about a name that nothing uses, as far as the server has read.
type unused struct {
	name   string
	unread []string
}

func (u *unused) Error() string { return u.name + " isn't used anywhere in the project" }

// Implementations finds what fits the interface at a spot, or the interfaces that the type or the method there fits.
func (f *Flow) Implementations(ctx context.Context, from model.Spot, name string) (*Uses, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.list(ctx, from, name, Fitting, func(s Server, p model.Point) ([]model.Point, Missing, error) { return s.Implementations(ctx, p) })
}

// list makes a list of the places that a server answers with.
func (f *Flow) list(ctx context.Context, from model.Spot, name string, kind Kind, ask func(Server, model.Point) ([]model.Point, Missing, error)) (*Uses, error) {
	var found []model.Point
	var missing Missing
	err := f.ask(ctx, from, func(s Server, p model.Point) (err error) { found, missing, err = ask(s, p); return err })
	if m := (*Missing)(nil); errors.As(err, &m) {
		f.sort(m)
	}
	if err != nil {
		return nil, err
	}
	f.sort(&missing)
	u := &Uses{Kind: kind, Of: name, Total: len(found), Missing: missing}
	if len(found) == 0 {
		if len(missing.Packages) > 0 {
			return nil, &missing
		}
		if kind == Fitting {
			return nil, fmt.Errorf("%s has no implementations and implements no interface in the project", name)
		}
		return nil, &unused{name, missing.Unread}
	}
	// The files' texts are read together, as git answers many at once about as fast as one.
	var files []string
	for _, p := range found[:min(len(found), listed)] {
		s := f.spot(p, from.Old)
		if !s.Outside && (len(files) == 0 || files[len(files)-1] != s.Path) {
			files = append(files, s.Path)
		}
		u.List = append(u.List, Use{At: s})
	}
	lines := map[string][]string{}
	texts, err := f.world.Texts(ctx, f.commit(from.Old), files)
	if err != nil {
		return nil, err
	}
	for i, b := range texts {
		lines[files[i]] = strings.Split(string(b), "\n")
	}
	for i := range u.List {
		s := &u.List[i]
		l, ok := lines[s.At.Path]
		if !ok {
			text, err := f.text(ctx, s.At)
			if err != nil {
				continue
			}
			l = strings.Split(text, "\n")
			lines[s.At.Path] = l
		}
		if s.At.Line < len(l) {
			s.At = inBytes(s.At, l[s.At.Line])
			s.Line = strings.TrimSpace(l[s.At.Line])
		}
		s.Changed = f.touched(s.At)
	}
	return u, nil
}

// touched reports whether the change touched a spot's line.
func (f *Flow) touched(at model.Spot) bool {
	for _, r := range f.changed(at) {
		if at.Line >= r[0] && at.Line < r[1] {
			return true
		}
	}
	return false
}

// Open reads a file to show.
func (f *Flow) Open(ctx context.Context, at model.Spot) (File, error) {
	text, err := f.text(ctx, at)
	if err != nil {
		return File{}, err
	}
	if strings.ContainsRune(text[:min(len(text), 8000)], 0) {
		return File{}, errors.New("this is a binary file")
	}
	return File{MR: f.mr, At: at, Text: text, Changed: f.changed(at)}, nil
}

// Files are the paths of all files as they are after the change.
func (f *Flow) Files(ctx context.Context) ([]string, error) { return f.world.Files(ctx, f.mr.Head) }

// changed are the lines of a file that the change touched.
func (f *Flow) changed(at model.Spot) (out [][2]int) {
	for _, d := range f.files {
		if at.Outside || at.Old && d.Old != at.Path || !at.Old && d.New != at.Path {
			continue
		}
		for _, h := range d.Hunks {
			r := [2]int{h.NewFrom, h.NewTo}
			if at.Old {
				r = [2]int{h.OldFrom, h.OldTo}
			}
			if r[0] < r[1] {
				out = append(out, r)
			}
		}
	}
	return out
}

// Hover says what the name at a spot is: its code, and what its comment says.
func (f *Flow) Hover(ctx context.Context, at model.Spot) (code, doc string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil { // the pointer has moved on while another answer was waited for
		return "", "", ctx.Err()
	}
	var text string
	if err := f.ask(ctx, at, func(s Server, p model.Point) (err error) { text, err = s.Hover(ctx, p); return err }); err != nil {
		return "", "", err
	}
	before, rest, ok := strings.Cut("\n"+text, "\n```")
	if !ok {
		return "", strings.TrimSpace(text), nil
	}
	_, rest, _ = strings.Cut(rest, "\n")
	code, doc, _ = strings.Cut(rest, "\n```")
	code = strings.TrimSpace(strings.TrimPrefix(code, "<?php"))
	doc = tag.ReplaceAllString(doc, "$1")
	return fold(code), strings.TrimSpace(strings.TrimSpace(before) + "\n\n" + strings.TrimSpace(doc)), nil
}

// tag is a word such as @param as TypeScript writes it in Markdown.
var tag = regexp.MustCompile(`\*(@\w+)\*`)

// fold breaks lines of code that are too long for a card, after a comma where there is one.
func fold(code string) string {
	const most = 76
	var out []string
	for l := range strings.SplitSeq(code, "\n") {
		for len(l) > most {
			at := max(strings.LastIndex(l[:most], ", "), strings.LastIndex(l[:most], "{ "))
			if at < most/3 {
				if at = strings.LastIndex(l[:most], " "); at < most/3 {
					break
				}
			}
			out = append(out, l[:at+1])
			l = "    " + strings.TrimLeft(l[at+1:], " ")
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// Lend has the code use the packages installed in a checkout of the user's. The servers start anew, to see them.
func (f *Flow) Lend(ctx context.Context, from string) error {
	if err := f.world.Lend(ctx, from); err != nil {
		return err
	}
	f.Close()
	return nil
}

// Fetch downloads the server or the packages last said to be missing. The servers start anew, to see packages.
func (f *Flow) Fetch(ctx context.Context, say func(string)) error {
	f.mu.Lock()
	o := f.offer
	f.mu.Unlock()
	if o.language != "" {
		return f.world.Install(ctx, o.language, say)
	}
	if o.file == "" {
		return ErrNothing
	}
	if err := f.world.Fetch(ctx, o.dir, o.file, say); err != nil {
		return err
	}
	f.mu.Lock()
	for _, p := range o.packages {
		f.tried[o.dir+p] = true
	}
	f.mu.Unlock()
	f.Close()
	return nil
}

// Name is a file's name for a reader: that of a library without where it is kept.
func Name(s model.Spot) string {
	if !s.Outside {
		return s.Path
	}
	p := filepath.ToSlash(s.Path)
	for _, before := range []string{"/pkg/mod/", "/node_modules/", "/vendor/", "/src/"} {
		if i := strings.LastIndex(p, before); i >= 0 {
			return p[i+len(before):]
		}
	}
	return p
}
