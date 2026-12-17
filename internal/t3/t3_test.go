package t3

import "testing"

func TestThread(t *testing.T) {
	const name = "98f1c882-0933-4450-b2e8-2267302673d6/8491c8ba-0291-4fe4-a976-d7e1e909c3c2"
	for _, link := range []string{"https://app.t3.codes/threads/" + name, " t3code://threads/" + name + "?prompt=x", "https://app.t3.codes/" + name + "?prompt=x"} {
		if got, err := Thread(link); got != name || err != nil {
			t.Errorf("%s: %q, %v", link, got, err)
		}
	}
	if _, err := Thread("https://app.t3.codes/new?pr=1"); err == nil {
		t.Error("a link to no thread was taken")
	}
	if got, ok := Draft("a/b", "x + y&z\n\"q\""); got != "t3code://threads/a/b?prompt=x%20%2B%20y%26z%0A%22q%22" || !ok {
		t.Error(got)
	}
}
