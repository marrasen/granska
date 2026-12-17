package servers

import "testing"

// What a go.mod asks for comes from the code under review, and must name a version and no folder.
func TestEnough(t *testing.T) {
	for need, want := range map[string]string{"1.99": "1.99.0", "1.99.3": "1.99.3", "1.99rc1": "1.99rc1", "1.21": GoVersion, "": GoVersion,
		"1.99.0-/../../../out": GoVersion, `1.99.0-\..\out`: GoVersion} {
		if got := enough(need); got != want {
			t.Errorf("for %q comes %q, not %q", need, got, want)
		}
	}
}
