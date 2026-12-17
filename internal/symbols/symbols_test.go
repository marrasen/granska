package symbols

import (
	"strings"
	"testing"
)

func TestOf(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{"a.go", "type Box struct {\n\tWide int\n}\n\nfunc (b *Box) Open() {\n\treturn\n}\n\nconst (\n\tA = iota\n\tB\n)\n\nvar x = 1\n", "Box Open A B x"},
		{"a.tsx", "export default function App() {\n  const here = 1;\n  if (here) {\n  }\n}\nexport const Button = () => {\n};\nclass Store<T> {\n  private size = 0;\n  async load(id: string): Promise<T> {\n" +
			"    return call(function () {\n  }\n}\nexport type Props = {\n", "App Button Store size load Props"},
		{"a.php", "<?php\nfinal class User extends Model\n{\n    public const int MAX = 3;\n    protected ?string $name = null;\n    public static function find(int $id): self\n    {\n        $x = function () {};\n", "User MAX name find"},
		{"a.css", "a { }", ""},
	} {
		var got []string
		for _, s := range Of(c.file, c.text) {
			got = append(got, s.Name)
			if line := strings.Split(c.text, "\n")[s.Line]; !strings.HasPrefix(line[s.Col:], s.Name) {
				t.Errorf("%s: %s isn't at line %d, column %d", c.file, s.Name, s.Line, s.Col)
			}
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s: found %q, want %q", c.file, g, c.want)
		}
	}
}
