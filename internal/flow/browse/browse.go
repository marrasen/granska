// Package browse follows names through the code of a change: to where they are declared, to where they are used, and back.
package browse

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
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
	Hover(ctx context.Context, at model.Point) (string, error)
	Gone() bool // it has ended by itself
	Stop()
}

// World is what the flow needs from outside.
type World interface {
	// Checkout puts a commit's files in a folder, if they aren't there, and returns it.
	Checkout(ctx context.Context, commit string, old bool) (string, error)
	// Start starts the server for a file in a checkout, or returns ErrLanguage.
	Start(ctx context.Context, dir, file string) (Server, error)
	// Fetch downloads the packages that a file's project needs.
	Fetch(ctx context.Context, dir, file string, say func(string)) error
	Texts(ctx context.Context, commit string, files []string) ([][]byte, error)
	Read(file string) ([]byte, error)
}

// ErrLanguage is the answer for a file in a language that can't be looked things up in.
var ErrLanguage = errors.New("granska can only look things up in Go code so far")

// ErrNothing is the answer where there is no name, or none that leads anywhere.
var ErrNothing = errors.New("nothing to go to here")

// Missing is the answer where packages aren't on this computer. A download may bring Packages, but not Lost.
type Missing struct{ Packages, Lost []string }

func (m *Missing) Error() string {
	if len(m.Packages) > 0 {
		return "The code needs packages that aren't on this computer: " + some(m.Packages)
	}
	return "Go can't find " + some(m.Lost) + ". A download won't help. It may be generated code that isn't checked in, or missing from go.mod or go.sum"
}

// some are the first of a list.
func some(list []string) string {
	if len(list) > 3 {
		list = append(append([]string{}, list[:3]...), fmt.Sprintf("%d more", len(list)-3))
	}
	return strings.Join(list, ", ")
}

// Step is a place on the way the reader came.
type Step struct {
	At   model.Spot
	Name string // that was followed to get here
}

// Use is a place where a name is used.
type Use struct {
	At      model.Spot
	Line    string
	Changed bool // the change touched this line
}

// Uses is the answer to where a name is used.
type Uses struct {
	Of      string
	List    []Use
	Total   int // may be more than are listed
	Missing Missing
}

// State is what the screen shows. It isn't changed once made.
type State struct {
	MR      model.MR
	Trail   []Step // from the first jump up to here
	At      model.Spot
	Text    string
	Changed [][2]int // the lines of the file that the change touched, from 0, as half-open ranges
	Uses    *Uses    // beside the file, when usages were asked for
}

// Flow is the work behind the screen. Its methods wait for answers, and may be called at the same time.
type Flow struct {
	mr    model.MR
	files []diff.File
	world World

	mu      sync.Mutex
	dirs    [2]string // the checkouts: after the change, and before
	servers [2]Server
	idle    *time.Timer
	trail   []entry
	last    string // the project's file looked up from last
	lastOld bool
	offer   offer           // the last packages said to be missing
	tried   map[string]bool // those that a download didn't bring
	texts   map[string]string
}

type entry struct {
	Step
	uses *Uses
	from model.Spot // where the usages were asked for
}

// offer is what a download is to bring, and the file that needs it.
type offer struct {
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
	return &Flow{mr: mr, files: files, world: w, texts: map[string]string{}, tried: map[string]bool{}}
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
	i := side(at.Old)
	for again := true; ; again = false {
		if f.servers[i] == nil {
			if f.servers[i], err = f.world.Start(ctx, dir, p.File); err != nil {
				f.servers[i] = nil
				return err
			}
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
		f.servers[i] = nil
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
		if s != nil {
			s.Stop()
			f.servers[i] = nil
		}
	}
}

// text is a file's text. Those of the repository come from git, as a checkout's files are slow to read the first time.
func (f *Flow) text(ctx context.Context, at model.Spot) (string, error) {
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
			return "", fmt.Errorf("%s can't be shown", at.Path)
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

// Follow goes to where the name at a spot is declared. At the declaration itself it finds the usages instead.
func (f *Flow) Follow(ctx context.Context, from model.Spot, name string) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []model.Point
	err := f.ask(ctx, from, func(s Server, p model.Point) (err error) { found, err = s.Definition(ctx, p); return err })
	if m := (*Missing)(nil); errors.As(err, &m) {
		f.sort(m)
	}
	if err != nil {
		return State{}, err
	}
	if len(found) == 0 {
		return State{}, ErrNothing
	}
	to := f.spot(found[0], from.Old)
	text, err := f.text(ctx, to)
	if err != nil {
		return State{}, err
	}
	to = inBytes(to, line(text, to.Line))
	if to.Path == from.Path && to.Line == from.Line && from.Col >= to.Col && from.Col <= to.Col+to.Len {
		return f.usages(ctx, from, name)
	}
	return f.push(ctx, from, entry{Step: Step{At: to, Name: name}})
}

// Usages finds where the name at a spot is used.
func (f *Flow) Usages(ctx context.Context, from model.Spot, name string) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usages(ctx, from, name)
}

func (f *Flow) usages(ctx context.Context, from model.Spot, name string) (State, error) {
	var found []model.Point
	var missing Missing
	err := f.ask(ctx, from, func(s Server, p model.Point) (err error) { found, missing, err = s.Usages(ctx, p); return err })
	if m := (*Missing)(nil); errors.As(err, &m) {
		f.sort(m)
	}
	if err != nil {
		return State{}, err
	}
	f.sort(&missing)
	u := &Uses{Of: name, Total: len(found), Missing: missing}
	if len(found) == 0 {
		if len(missing.Packages) > 0 {
			return State{}, &missing
		}
		return State{}, fmt.Errorf("%s isn't used anywhere in the project", name)
	}
	// The files' texts are read together, as git answers many at once about as fast as one.
	var files []string
	for _, p := range found[:min(len(found), listed)] {
		s := f.spot(p, from.Old)
		if _, have := f.texts[fmt.Sprint(s.Old, s.Path)]; !s.Outside && !have && (len(files) == 0 || files[len(files)-1] != s.Path) {
			files = append(files, s.Path)
		}
		u.List = append(u.List, Use{At: s})
	}
	lines := map[string][]string{}
	texts, err := f.world.Texts(ctx, f.commit(from.Old), files)
	if err != nil {
		return State{}, err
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
		for _, r := range f.changed(s.At) {
			s.Changed = s.Changed || s.At.Line >= r[0] && s.At.Line < r[1]
		}
	}
	to := entry{Step: Step{At: u.List[0].At, Name: name}, uses: u, from: from}
	n := len(f.trail)
	if n == 0 || f.trail[n-1].uses == nil || f.trail[n-1].from != from || f.trail[n-1].Name != name {
		return f.push(ctx, from, to)
	}
	// The same question once more, as after a download, is no new step.
	if at := f.trail[n-1].At; slices.ContainsFunc(u.List, func(x Use) bool { return x.At == at }) {
		to.At = at
	}
	trail := append(append([]entry{}, f.trail[:n-1]...), to)
	s, err := f.state(ctx, trail)
	if err == nil {
		f.trail = trail
	}
	return s, err
}

// push goes to a new place. The one left is remembered as it was left, to come back to.
func (f *Flow) push(ctx context.Context, from model.Spot, to entry) (State, error) {
	trail := append([]entry{}, f.trail...)
	if n := len(trail); n > 0 {
		trail[n-1].At = from
	}
	s, err := f.state(ctx, append(trail, to))
	if err == nil {
		f.trail = append(trail, to)
	}
	return s, err
}

// Show goes to one of the usages listed. It is not a step of its own: back leads to before the list.
func (f *Flow) Show(ctx context.Context, use int) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.trail)
	if n == 0 || f.trail[n-1].uses == nil || use < 0 || use >= len(f.trail[n-1].uses.List) {
		return State{}, ErrNothing
	}
	trail := append([]entry{}, f.trail...)
	trail[n-1].At = trail[n-1].uses.List[use].At
	s, err := f.state(ctx, trail)
	if err == nil {
		f.trail = trail
	}
	return s, err
}

// Back goes one step back. It returns false when that leads out of the code, to the change.
func (f *Flow) Back(ctx context.Context) (State, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.trail) > 0 {
		f.trail = f.trail[:len(f.trail)-1]
	}
	if len(f.trail) == 0 {
		return State{}, false, nil
	}
	s, err := f.state(ctx, f.trail)
	return s, true, err
}

// Forget drops the way the reader came.
func (f *Flow) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trail = nil
}

func (f *Flow) state(ctx context.Context, trail []entry) (State, error) {
	now := trail[len(trail)-1]
	text, err := f.text(ctx, now.At)
	if err != nil {
		return State{}, err
	}
	s := State{MR: f.mr, At: now.At, Text: text, Uses: now.uses, Changed: f.changed(now.At)}
	for _, e := range trail {
		s.Trail = append(s.Trail, e.Step)
	}
	return s, nil
}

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
	if rest, ok := strings.CutPrefix(text, "```"); ok {
		_, rest, _ = strings.Cut(rest, "\n")
		code, doc, _ = strings.Cut(rest, "\n```")
		return fold(code), strings.TrimSpace(doc), nil
	}
	return "", strings.TrimSpace(text), nil
}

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

// Fetch downloads the packages last said to be missing. The servers start anew, to see them.
func (f *Flow) Fetch(ctx context.Context, say func(string)) error {
	f.mu.Lock()
	o := f.offer
	f.mu.Unlock()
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
	for _, before := range []string{"/pkg/mod/", "/src/"} {
		if _, after, ok := strings.Cut(p, before); ok {
			return after
		}
	}
	return p
}

// Short is a step in a few words, such as "bar.go:943 Locked".
func (s Step) Short() string {
	return strings.TrimSpace(fmt.Sprintf("%s:%d %s", path.Base(filepath.ToSlash(s.At.Path)), s.At.Line+1, cmp.Or(s.Name, "")))
}
