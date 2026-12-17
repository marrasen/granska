package codeview

import "testing"

func TestChanged(t *testing.T) {
	for _, c := range []struct{ a, b, gone, came string }{
		{"return nil, err", "return nil, 0, err", "", "0, "}, // err is in both
		{"x := oldName(1)", "x := oldNames(1)", "oldName", "oldNames"},
		{"s := \"på\"", "s := \"pö\"", "på", "pö"}, // the letters share a byte
		{"return a", "for i := range 10 {", "", ""},
	} {
		from, aTo, bTo := changed(c.a, c.b)
		if gone, came := c.a[from:aTo], c.b[from:bTo]; gone != c.gone || came != c.came {
			t.Errorf("%q to %q: %q went and %q came", c.a, c.b, gone, came)
		}
	}
}
