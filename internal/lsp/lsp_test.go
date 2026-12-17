package lsp

import (
	"encoding/json"
	"testing"

	"github.com/marrasen/granska/internal/model"
)

func TestParseLocations(t *testing.T) {
	place := `"range":{"start":{"line":3,"character":1},"end":{"line":3,"character":4}}`
	for raw, want := range map[string]int{
		``: 0, `null`: 0, `[]`: 0,
		`{"uri":"file:///a.go",` + place + `}`:                                        1,
		`[{"uri":"file:///a.go",` + place + `},{"uri":"file:///a.go",` + place + `}]`: 2,
		`[{"targetUri":"file:///a.go","targetSelectionRange":{"start":{"line":3}}}]`:  1,
	} {
		got, err := parseLocations(json.RawMessage(raw))
		if err != nil || len(got) != want || want > 0 && (got[0].URI != "file:///a.go" || got[0].Range.Start.Line != 3) {
			t.Errorf("%s: got %v, %v", raw, got, err)
		}
	}
}

func TestColumns(t *testing.T) {
	const line = "å := \"😀\" + x"
	at := len(line) - 1 // the x: å is 2 bytes and 1 unit, the face 4 bytes and 2 units
	if got := model.Units(line, at); got != 12 {
		t.Errorf("UTF-16 column %d", got)
	}
	if got := model.Bytes(line, 12); got != at {
		t.Errorf("byte %d, want %d", got, at)
	}
}
