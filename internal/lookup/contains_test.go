package lookup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/testutil"
)

type entry struct {
	ID    uint
	Title string
	Order string // a word of SQL
	Size  *int
}

func TestContains(t *testing.T) {
	db := testutil.NewTestDB(t, &entry{})
	size := 1234
	titles := []string{
		"Hello World", "Новости Києва", "Über uns", "İstanbul", "50% off", "50 off", "a_b", "axb",
		`C:\new`, "what?", "what*", "whatx", "[draft]", "d^2-1", "ΟΔΟΣ", "O'Neil",
	}
	for _, title := range titles {
		db.Create(&entry{Title: title})
	}
	db.Create(&entry{Title: "sized", Order: "First", Size: &size})
	if db.Dialector.Name() == "postgres" { // as in a database that was made with this locale
		if err := db.Exec(`ALTER TABLE entries ALTER COLUMN title TYPE text COLLATE "C"`).Error; err != nil {
			t.Fatal(err)
		}
	}

	find := func(text string, columns ...string) []string {
		t.Helper()
		var found []string
		q := db.Model(&entry{}).Where("id > ?", 0).Where(lookup.Contains(text, columns...))
		if err := q.Order("id").Pluck("title", &found).Error; err != nil {
			t.Errorf("%q: %v", text, err)
		}
		return found
	}
	for text, want := range map[string][]string{
		"hello": {"Hello World"}, "LO WO": {"Hello World"},
		"новости": {"Новости Києва"}, "КИЄВА": {"Новости Києва"},
		"über": {"Über uns"}, "ÜBER": {"Über uns"}, "istanbul": {"İstanbul"}, "İSTANBUL": {"İstanbul"},
		"50%": {"50% off"}, "a_b": {"a_b"}, `c:\N`: {`C:\new`}, `\`: {`C:\new`},
		"what?": {"what?"}, "what*": {"what*"}, "[DRAFT]": {"[draft]"}, "]": {"[draft]"}, "D^2-1": {"d^2-1"}, "^": {"d^2-1"},
		"οδο": {"ΟΔΟΣ"}, "o'neil": {"O'Neil"}, "nothing": nil,
	} {
		if got := find(text, "title"); !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", text, got, want)
		}
	}
	for _, text := range []string{"SIZED", "first", "23"} {
		if got := find(text, "title", "order", "size"); !slices.Equal(got, []string{"sized"}) {
			t.Errorf("%q in three columns finds %q", text, got)
		}
	}
	if got := find("", "title"); len(got) != len(titles)+1 {
		t.Errorf("no text finds %d rows, want all", len(got))
	}
	if got := find(strings.Repeat("ю", 5000), "title"); len(got) != 0 {
		t.Errorf("a long text finds %q", got)
	}
}
