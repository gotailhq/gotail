package audit

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLongDetailsStayValid(t *testing.T) {
	store, ctx := newStore(t)
	for i := range 4 {
		details := Details(strings.Repeat("a", i)+strings.Repeat("Ї", 1500), map[string]any{"more": strings.Repeat("b", 3000)})
		if err := store.Record(ctx, Entry{Action: "test", Details: details}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _, err := store.List(ctx, Filter{})
	if err != nil || len(entries) != 4 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	for _, e := range entries {
		if len(e.Details) > 2000 || !json.Valid([]byte(e.Details)) || !utf8.ValidString(e.Summary()) || !strings.Contains(e.Summary(), "ЇЇЇ") {
			t.Errorf("details of %d bytes are cut wrong: %q", len(e.Details), e.Details)
		}
	}
}
