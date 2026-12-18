package browse

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/marrasen/granska/internal/model"
)

// Callers finds the calls of the function at a spot, each with the function it is in.
func (f *Flow) Callers(ctx context.Context, from model.Spot, name string) (*Uses, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, err := f.usages(ctx, from, name)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, x := range u.List {
		if !x.At.Outside && (len(files) == 0 || files[len(files)-1] != x.At.Path) {
			files = append(files, x.At.Path)
		}
	}
	texts, err := f.world.Texts(ctx, f.commit(from.Old), files)
	if err != nil {
		return nil, err
	}
	all, err := f.Index(ctx, from.Old)
	if err != nil {
		return nil, err
	}
	lines, declared := map[string][]string{}, map[string][]model.Symbol{}
	for i, b := range texts {
		lines[files[i]], declared[files[i]] = strings.Split(string(b), "\n"), nil
	}
	for _, s := range all {
		if _, ok := lines[s.Path]; ok && !s.Type {
			declared[s.Path] = append(declared[s.Path], s)
		}
	}
	calls, guessed := u.List[:0], len(u.List)-u.Guessed
	u.Guessed = 0
	for i, x := range u.List {
		l := lines[x.At.Path]
		if x.At.Line >= len(l) || !called(l[x.At.Line], x.At.Col, x.At.Len) {
			u.Beside++
			continue
		}
		if s := around(l, declared[x.At.Path], x.At.Line); s != nil {
			x.In, x.InAt = s.Name, model.Spot{Path: s.Path, Old: from.Old, Line: s.Line, Col: s.Col, Len: len(s.Name)}
		}
		if calls = append(calls, x); i >= guessed {
			u.Guessed++
		}
	}
	u.Kind, u.List, u.More, u.Total = Called, calls, u.More || u.Total > listed, len(calls)
	if len(calls) == 0 {
		return nil, fmt.Errorf("%s is never called directly, but it's used in %d other places. Press u to see them", name, u.Beside)
	}
	return u, nil
}

// argued is what may stand between a function's name and its arguments: types, and a question mark in TypeScript.
var argued = regexp.MustCompile(`^(?:\[[^\[\]]*(?:\[[^\[\]]*\][^\[\]]*)*\]|<[^()]*>)?\s*(?:\?\.)?\(`)

// called reports whether the name at a place in a line is called there. A component's tag counts as a call of it.
func called(line string, col, length int) bool {
	if col+length > len(line) {
		return false
	}
	before, tag := strings.CutSuffix(line[:col], "<")
	tag = tag && (before == "" || !letter(before[len(before)-1]))
	return tag || argued.MatchString(line[col+length:])
}

// body is how a line looks that begins a function.
var body = regexp.MustCompile(`^func\b|\bfunction\b|=>|\)[^;]*\{\s*$`)

// around is the function that a line is in, or nil, going by how far the lines are set in: those of a function are further
// in than its first. all are what its file declares, in order.
func around(lines []string, all []model.Symbol, at int) *model.Symbol {
	least, seen := inset(lines[at]), at // the least that the lines after seen are set in
	for i := len(all) - 1; i >= 0; i-- {
		s := &all[i]
		if s.Line > at || s.Line >= len(lines) {
			continue
		}
		for ; seen > s.Line+1; seen-- {
			// A line may be empty, or end the arguments, or hold the brace that opens the function.
			if l := strings.TrimSpace(lines[seen-1]); l != "" && l[0] != ')' && l != "{" {
				least = min(least, inset(lines[seen-1]))
			}
		}
		if l := lines[s.Line]; (s.Line == at || inset(l) < least) && body.MatchString(l) {
			return s
		}
	}
	return nil
}

// inset is how far a line is set in.
func inset(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }
