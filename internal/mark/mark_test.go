package mark

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	a, b := strings.Repeat("a1", 20), strings.Repeat("b2", 20)
	want := Mark{Head: a, Base: b, Tested: true}
	good := want.Format()
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"as written":       {good, true},
		"Windows newlines": {strings.ReplaceAll(good, "\n", "\r\n"), true},
		"newest first":     {good + "\n" + Mark{Head: b, Base: a}.Format(), true},
		"unknown key":      {strings.Replace(good, "tested", "mood=fine tested", 1), true},
		"quoted":           {"> " + strings.ReplaceAll(good, "\n", "\n> "), false},
		"newer version":    {strings.Replace(good, ":v1", ":v2", 1), false},
		"short sha":        {strings.ReplaceAll(good, a, "a1a1a1a"), false},
		"plain text":       {"looks good", false},
	} {
		got, ok := Parse(c.body)
		if ok != c.ok || ok && got != want {
			t.Errorf("%s: got %+v, %v", name, got, ok)
		}
	}
}
