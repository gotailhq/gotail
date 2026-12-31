package search_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/search"
	"gotail.org/internal/testutil"
	"gotail.org/internal/txctx"
)

func newFullText(t *testing.T, language string) (*search.PostgresFTSBackend, *gorm.DB) {
	t.Helper()
	db := testutil.NewTestDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("full-text search needs PostgreSQL")
	}
	b, err := search.NewPostgresFTSBackend(db, language)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range []search.Entry{
		{Title: "Go Tips", Body: "Running a server. <b>Nothing</b> & more.", URL: "/tips", TypeLabel: "Page", Page: true, Live: true},
		{Title: "Server", Body: "It has tips too."},
		{Title: "Новости Києва", Body: "Über uns, O'Neil and C++."},
	} {
		d.Type, d.ID = "blog.Post", uint(i+1)
		if err := b.Index(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	return b, db
}

func fullText(t *testing.T, b search.SearchBackend, query string, opts search.SearchOptions) []search.SearchResult {
	t.Helper()
	found, err := b.Search(context.Background(), query, opts)
	if err != nil {
		t.Errorf("%q: %v", query, err)
	}
	return found
}

func TestFullText(t *testing.T) {
	b, _ := newFullText(t, "english")
	for query, want := range map[string]int{
		"run": 1, "tips": 2, "tips server": 2, "tips київ": 0, "НОВОСТИ": 1, "über": 1, "o'neil": 1, "c++": 1,
		"": 0, "  ": 0, "the": 0, "&": 0, "!tips | (server) <-> :*": 2, `\'`: 0, "'": 0, "a:x": 0,
	} {
		if got := fullText(t, b, query, search.SearchOptions{}); len(got) != want {
			t.Errorf("%q finds %d, want %d: %+v", query, len(got), want, got)
		}
	}
	fuzzy := search.SearchOptions{Fuzzy: true}
	for query, want := range map[string]int{"новос": 1, "serv ti": 2, "o'ne": 1, "erver": 0} {
		if got := fullText(t, b, query, fuzzy); len(got) != want {
			t.Errorf("the start %q finds %d, want %d: %+v", query, len(got), want, got)
		}
	}

	hits := fullText(t, b, "tips", search.SearchOptions{})
	if len(hits) != 2 || hits[0].ID != 1 || hits[0].URL != "/tips" || hits[0].TypeLabel != "Page" || !hits[0].Page || !hits[0].Live {
		t.Fatalf("results: %+v", hits)
	}
	if s := fullText(t, b, "server", search.SearchOptions{ContentTypes: []string{"blog.Post"}, Limit: 1, Offset: 1}); len(s) != 1 || !strings.Contains(s[0].Snippet, "Running a server. <b>Nothing</b> & more.") {
		t.Errorf("the second result: %+v", s)
	}
	if got := fullText(t, b, "tips", search.SearchOptions{Live: true}); len(got) != 1 || !got[0].Live {
		t.Errorf("visitors find %+v", got)
	}
	if got := fullText(t, b, "tips", search.SearchOptions{ContentTypes: []string{"other"}}); len(got) != 0 {
		t.Errorf("another type: %+v", got)
	}
	if err := b.Remove(context.Background(), "blog.Post", 1); err != nil {
		t.Fatal(err)
	}
	if got := fullText(t, b, "tips", search.SearchOptions{}); len(got) != 1 {
		t.Errorf("after a removal: %+v", got)
	}
}

func TestFullTextInAnotherLanguage(t *testing.T) {
	_, db := newFullText(t, "english")
	for range 2 {
		b, err := search.NewPostgresFTSBackend(db, "simple")
		if err != nil {
			t.Fatal(err)
		}
		if got := fullText(t, b, "run", search.SearchOptions{}); len(got) != 0 {
			t.Errorf("words are still read as English: %+v", got)
		}
		if got := fullText(t, b, "running", search.SearchOptions{}); len(got) != 1 {
			t.Errorf("the word itself finds %+v", got)
		}
	}
	for _, language := range []string{"klingon", "x'); DROP TABLE gotail_pages; --", ""} {
		if _, err := search.NewPostgresFTSBackend(db, language); err == nil {
			t.Errorf("the language %q is accepted", language)
		}
	}
}

// PostgreSQL takes "<b and c>" for markup, and would leave it out.
func TestFullTextFindsWhatIsBetweenAngleBrackets(t *testing.T) {
	b, _ := newFullText(t, "english")
	const text = "a <tenth and c> d"
	if err := b.Index(context.Background(), search.Entry{Type: "blog.Post", ID: 4, Title: text, Body: strings.ReplaceAll(text, "tenth", "ninth")}); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"tenth", "ninth", "<tenth>", "a<ninth>"} {
		if got := fullText(t, b, word, search.SearchOptions{}); len(got) != 1 {
			t.Errorf("%q finds %+v", word, got)
		}
	}
}

// PostgreSQL refuses a row with more than a megabyte of different words, and the page could not even be found by its title.
func TestFullTextOfAVeryLongList(t *testing.T) {
	b, db := newFullText(t, "simple")
	var numbers, short strings.Builder
	for i := range 150_000 {
		fmt.Fprintf(&numbers, "part-%08d ", i)
		fmt.Fprintf(&short, "%s ", strconv.FormatInt(int64(i), 36))
	}
	err := b.Index(context.Background(), search.Entry{Type: "blog.Post", ID: 10, Title: "Catalogue", Body: numbers.String()},
		search.Entry{Type: "blog.Post", ID: 11, Title: "Codes", Body: "ж" + short.String() + numbers.String()})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *gorm.DB) error { // of the project, which goes on after that
		err := b.Index(txctx.With(t.Context(), tx), search.Entry{Type: "blog.Post", ID: 12, Title: "Register", Body: numbers.String()})
		return errors.Join(err, tx.Exec("SELECT 1").Error)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"catalogue", "codes", "register", "part-00000007"} {
		if got := fullText(t, b, query, search.SearchOptions{}); len(got) == 0 {
			t.Errorf("%q finds nothing", query)
		}
	}
}
