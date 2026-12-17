package diff

import (
	"reflect"
	"strings"
	"testing"
)

const z = "0000000000000000000000000000000000000000"

func TestParse(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	raw := strings.Join([]string{
		":100644 100644 " + a + " " + b + " M", "a.go",
		":100644 100644 " + a + " " + b + " R090", "old name.go", "new name.go",
		":000000 100644 " + z + " " + b + " A", "pic.png",
		":100644 120000 " + a + " " + b + " T", "link",
		":100644 000000 " + a + " " + z + " D", "gone",
	}, "\x00") + "\x00\x00"
	patch := `diff --git a/a.go b/a.go
index a..b 100644
--- a/a.go
+++ b/a.go
@@ -2,2 +2 @@ func x() {
-diff --git a/not a/header
-@@ -1 +1 @@
+new
@@ -9,0 +9,2 @@
+one
+two
\ No newline at end of file
diff --git a/old name.go b/new name.go
similarity index 90%
@@ -1 +0,0 @@
-first
diff --git a/pic.png b/pic.png
Binary files /dev/null and b/pic.png differ
diff --git a/link b/link
deleted file mode 100644
@@ -1,3 +0,0 @@
-1
-2
-3
diff --git a/link b/link
new file mode 120000
@@ -0,0 +1 @@
+target
\ No newline at end of file
diff --git a/gone b/gone
`
	got, err := Parse([]byte(raw + patch))
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{Status: 'M', Old: "a.go", New: "a.go", OldBlob: a, NewBlob: b, Added: 3, Deleted: 2, Hunks: []Hunk{{1, 3, 1, 2}, {9, 9, 8, 10}}},
		{Status: 'R', Old: "old name.go", New: "new name.go", OldBlob: a, NewBlob: b, Deleted: 1, Hunks: []Hunk{{0, 1, 0, 0}}},
		{Status: 'A', Old: "pic.png", New: "pic.png", OldBlob: z, NewBlob: b, Binary: true},
		{Status: 'T', Old: "link", New: "link", OldBlob: a, NewBlob: b, Link: true, Added: 1, Deleted: 3, Hunks: []Hunk{{0, 3, 0, 1}}},
		{Status: 'D', Old: "gone", New: "gone", OldBlob: a, NewBlob: z},
	}
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("file %d:\n got %+v\nwant %+v", i, got[min(i, len(got)-1)], want[min(i, len(want)-1)])
		}
	}
	for _, cut := range []string{raw[:30], raw + patch[:120], ":x\x00", raw + "@@ -x +1 @@\n"} {
		if _, err := Parse([]byte(cut)); err == nil {
			t.Errorf("took a broken diff: %q", cut)
		}
	}
}
