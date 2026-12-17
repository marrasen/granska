// Package review is the screen that shows one change: its files on the left, and what changed in them on the right.
package review

import (
	"context"
	"path"
	"strings"

	"github.com/marrasen/granska/internal/codeview"
	"github.com/marrasen/granska/internal/flow/review"
	"github.com/marrasen/granska/internal/tsx"
	"github.com/marrasen/gunim/syntax"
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
func rows(out []codeview.Row, at int, f review.File, s shown, newLines int) []codeview.Row {
	row := func(op codeview.Op, o, n int) codeview.Row {
		return codeview.Row{File: int32(at), Old: int32(o), New: int32(n), Op: op}
	}
	out = append(out, row(codeview.Head, -1, -1))
	if s.folded {
		return out
	}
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
				i += hidden - 1
				continue
			}
			out = append(out, row(codeview.Same, o+i, n+i))
		}
		o, n = o+count, n+count
	}
	for k, h := range f.Hunks {
		same(k, h.NewFrom)
		gone, came := h.OldTo-h.OldFrom, h.NewTo-h.NewFrom
		pairs := min(gone, came)
		if gone >= 1<<15 {
			pairs = 0
		}
		for i := range gone {
			r := row(codeview.Del, h.OldFrom+i, -1)
			if i < pairs {
				r.Pair = int16(gone)
			}
			out = append(out, r)
		}
		for i := range came {
			r := row(codeview.Add, -1, h.NewFrom+i)
			if i < pairs {
				r.Pair = int16(-gone)
			}
			out = append(out, r)
		}
		o, n = h.OldTo, h.NewTo
	}
	if len(f.Hunks) > 0 && f.Status != 'D' && f.Status != 'A' {
		same(len(f.Hunks), newLines)
	}
	return out
}

// before is the hunk that a gap starting at new line n stands before.
func before(f review.File, n int) int {
	for k, h := range f.Hunks {
		if h.NewFrom > n {
			return k
		}
	}
	return len(f.Hunks)
}

func highlighter(name string) syntax.Highlighter {
	switch strings.ToLower(path.Ext(name)) {
	case ".tsx", ".jsx", ".js", ".mjs", ".cjs":
		return tsx.TSX
	case ".ts", ".mts", ".cts":
		return tsx.TS
	}
	return syntax.ForName(name)
}

// Coloured hands the screen the colours of one file.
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
		if err := send(Coloured{i, codeview.Colour(f.OldText, highlighter(f.Old)), codeview.Colour(f.NewText, highlighter(f.New))}); err != nil {
			return err
		}
	}
	return nil
}
