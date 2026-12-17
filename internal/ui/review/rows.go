// Package review has the panes that show one change: what changed, and the files it changed.
package review

import (
	"context"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/tsx"
)

const (
	around = 3  // lines shown round a change
	more   = 20 // lines that a click on a gap shows at each of its ends
	whole  = 1 << 30
)

// shown is how much of a file is shown.
type shown struct {
	folded bool
	open   map[int]int // the lines shown beyond the usual at each end of a gap, by the hunk after it
}

// rows are the rows of one file.
func rows(out []codeview.Row, at int, f review.File, s shown, newLines int, talk talks) []codeview.Row {
	row := func(op codeview.Op, o, n int) codeview.Row {
		return codeview.Row{File: int32(at), Old: int32(o), New: int32(n), Op: op}
	}
	out = append(out, row(codeview.Head, -1, -1))
	if s.folded {
		return out
	}
	// said puts what was said about a line under it. Under a gap it says first which line it was.
	said := func(o, n int, hidden bool) {
		for _, t := range talk[line{n >= 0, max(n, o)}] {
			if !hidden {
				t[0]++
			}
			for i := t[0]; i < t[1]; i++ {
				r := row(codeview.Talk, o, n)
				r.N = i
				out = append(out, r)
			}
		}
	}
	said(-1, -1, true) // about the whole file
	if f.Note != "" {
		return append(out, row(codeview.Note, -1, -1))
	}
	o, n := 0, 0
	same := func(k, to int) { // the lines before hunk k, up to new line to
		count := to - n
		head, tail := around+s.open[k], around+s.open[k]
		if k == 0 {
			head = 0 // the top of the file: there is no change above
		}
		if k == len(f.Hunks) {
			tail = 0
		}
		hidden := count - head - tail
		if hidden <= around {
			hidden = 0
		}
		for i := 0; i < count; i++ {
			if hidden > 0 && i == head {
				r := row(codeview.Gap, o+i, n+i)
				r.N = int32(hidden)
				out = append(out, r)
				for k := 0; k < hidden && len(talk) > 0; k++ {
					said(-1, n+i+k, true)
				}
				i += hidden - 1
				continue
			}
			out = append(out, row(codeview.Same, o+i, n+i))
			said(-1, n+i, false)
		}
		o, n = o+count, n+count
	}
	var was, now []int // the rows of a hunk's lines
	for k, h := range f.Hunks {
		same(k, h.NewFrom)
		was, now = was[:0], now[:0]
		for i := h.OldFrom; i < h.OldTo; i++ {
			was = append(was, len(out))
			out = append(out, row(codeview.Del, i, -1))
			said(i, -1, false)
		}
		for i := h.NewFrom; i < h.NewTo; i++ {
			now = append(now, len(out))
			out = append(out, row(codeview.Add, -1, i))
			said(-1, i, false)
		}
		for i := range min(len(was), len(now)) {
			if by := now[i] - was[i]; by < 1<<15 {
				out[was[i]].Pair, out[now[i]].Pair = int16(by), int16(-by)
			}
		}
		o, n = h.OldTo, h.NewTo
	}
	if len(f.Hunks) > 0 && f.Status != 'D' && f.Status != 'A' {
		same(len(f.Hunks), newLines)
	}
	return out
}

// line is a line of one side of a file, and talks the lines of conversation about each, from and up to which of the file's.
// The first of them only says where the line is. What is about the whole file is at line -1 before the change.
type (
	line struct {
		now bool // after the change
		n   int
	}
	talks map[line][][2]int32
)

// before is the hunk that a gap starting at new line n stands before.
func before(f review.File, n int) int {
	for k, h := range f.Hunks {
		if h.NewFrom > n {
			return k
		}
	}
	return len(f.Hunks)
}

// Coloured hands the diff the colours of one file.
type Coloured struct {
	File     int
	Old, New *codeview.Colours
}

// Colour finds the colours of a change's files, one after the other, and hands each to send. It takes a while for a large
// change, so run it apart from the window.
func Colour(ctx context.Context, c review.Change, send func(Coloured) error) error {
	for i, f := range c.Files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.Note != "" {
			continue
		}
		if err := send(Coloured{i, codeview.Colour(f.OldText, tsx.ForName(f.Old)), codeview.Colour(f.NewText, tsx.ForName(f.New))}); err != nil {
			return err
		}
	}
	return nil
}
