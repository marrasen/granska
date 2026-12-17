package browse

import (
	"strings"
	"testing"

	"github.com/marrasen/granska/internal/model"
)

// A call is told from other uses of a name, and the function it is in is found.
func TestCallers(t *testing.T) {
	code := `class A {
  function first(
    a: string,
  ) {
    go()
  }
  other = () => {
    go<B<string>>(1)
  }
  last() {

    if (x) { pass(go) }
    return <go a="1"/>
  }
}
const list: Array<go> = new go?.()`
	lines := strings.Split(code, "\n")
	all := []model.Symbol{{Name: "first", Line: 1}, {Name: "last", Line: 9}, {Name: "list", Line: 15}}
	for at, want := range map[int]string{4: "first", 7: "", 12: "last", 15: ""} {
		l := lines[at]
		got := ""
		if s := around(lines, all, at); s != nil {
			got = s.Name
		}
		if got != want {
			t.Errorf("line %d is in %q; want %q", at+1, got, want)
		}
		if at := strings.LastIndex(l, "go"); !called(l, at, 2) {
			t.Errorf("%q has a call", l)
		}
	}
	for _, at := range []int{11, 15} {
		if l := lines[at]; called(l, strings.Index(l, "go"), 2) {
			t.Errorf("%q has no call first", l)
		}
	}
}

// A declaration ends where its own lines do.
func TestEnds(t *testing.T) {
	for code, want := range map[string]int{
		"const a = 1\nconst b = 2": 0, "func f(\n\ta int,\n) error {\n\n\treturn nil\n}\n\nfunc g()": 5,
		"function f()\n{\n  if (x) {\n  } else {\n  }\n}\nf()": 5, "  a: number\n  b: string\n}": 0,
	} {
		if got := ends(strings.Split(code, "\n"), 0); got != want {
			t.Errorf("%q ends at %d, want %d", code, got, want)
		}
	}
}
