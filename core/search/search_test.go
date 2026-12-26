package search_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"gorm.io/gorm"

	"gotail.org/core/search"
	"gotail.org/internal/testutil"
)

func setup(t *testing.T) *search.SimpleBackend {
	t.Helper()
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	return search.NewSimpleBackend(db)
}

func TestSimpleSearch(t *testing.T) {
	b := setup(t)
	ctx := context.Background()

	docs := []search.Entry{
		{Title: "CMS History", Body: "GoTail is a CMS built on Go, with plenty of practical tips.", URL: "/blog/cms-history"},
		{Title: "Go Tailwind", Body: "Styling Go web apps with Tailwind CSS.", URL: "/blog/go-tailwind"},
		{Title: "Go Tips", Body: "Ten tips for writing Go views.", URL: "/blog/go-tips"},
	}
	for i, d := range docs {
		d.Type, d.ID = "blog.BlogPage", uint(i+1)
		if err := b.Index(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	// Basic match: "tips" hits two docs; title hit scores higher.
	res, err := b.Search(ctx, "tips", search.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("results = %+v", res)
	}
	if res[0].Title != "Go Tips" {
		t.Errorf("top result = %q (want title-hit first)", res[0].Title)
	}

	res, err = b.Search(ctx, "tips", search.SearchOptions{ContentTypes: []string{"snippet.Author"}})
	if err != nil || len(res) != 0 {
		t.Errorf("filtered results = %+v, %v", res, err)
	}

	// Fuzzy: prefix "tail" matches "Tailwind".
	res, err = b.Search(ctx, "tail", search.SearchOptions{Fuzzy: true})
	if err != nil || len(res) != 1 || res[0].Title != "Go Tailwind" {
		t.Errorf("fuzzy results = %+v, %v", res, err)
	}

	res, err = b.Search(ctx, "tips", search.SearchOptions{Limit: 1, Offset: 1})
	if err != nil || len(res) != 1 {
		t.Errorf("paged results = %+v, %v", res, err)
	}

	res, err = b.Search(ctx, "gotail", search.SearchOptions{})
	if err != nil || len(res) != 1 {
		t.Fatalf("snippet search = %+v, %v", res, err)
	}
	if !strings.Contains(strings.ToLower(res[0].Snippet), "gotail") {
		t.Errorf("snippet = %q", res[0].Snippet)
	}

	if err := b.Remove(ctx, "blog.BlogPage", 1); err != nil {
		t.Fatal(err)
	}
	res, _ = b.Search(ctx, "gotail", search.SearchOptions{})
	if len(res) != 0 {
		t.Errorf("after remove = %+v", res)
	}

	if err := b.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if res, err = b.Search(ctx, "tips", search.SearchOptions{}); err != nil || len(res) != 0 {
		t.Errorf("after Clear = %+v, %v", res, err)
	}
}

func TestDraftsDoNotPushLivePagesOut(t *testing.T) {
	b := setup(t)
	err := b.Index(context.Background(),
		search.Entry{Type: "story", ID: 1, Title: "Regatta plan", Page: true},
		search.Entry{Type: "story", ID: 2, Title: "Sunday", Body: "The regatta starts at noon.", Page: true, Live: true})
	if err != nil {
		t.Fatal(err)
	}
	found, err := b.Search(context.Background(), "regatta", search.SearchOptions{Live: true, Limit: 1})
	if err != nil || len(found) != 1 || found[0].ID != 2 {
		t.Errorf("visitors find %+v, %v", found, err)
	}
}

func TestSimpleSearchWildcardsAndLetters(t *testing.T) {
	b := setup(t)
	ctx := context.Background()

	docs := []search.Entry{
		{Title: "Discounts", Body: "Save 50% on everything, every day."},
		{Title: "Über uns", Body: "Wer wir sind."},
		{Title: "Underscores", Body: "file_name and other_slug."},
	}
	for i, d := range docs {
		d.Type, d.ID = "blog.BlogPage", uint(i+1)
		if err := b.Index(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	// "%" is a literal here: it matches the page that says 50% and no other.
	res, err := b.Search(ctx, "50%", search.SearchOptions{Limit: 10})
	if err != nil || len(res) != 1 || res[0].Title != "Discounts" {
		t.Errorf("wildcard results = %+v, %v", res, err)
	}
	res, err = b.Search(ctx, "%", search.SearchOptions{Limit: 10})
	if err != nil || len(res) != 1 {
		t.Errorf("a bare wildcard matched %d rows: %+v, %v", len(res), res, err)
	}
	res, err = b.Search(ctx, "_", search.SearchOptions{Limit: 10})
	if err != nil || len(res) != 1 || res[0].Title != "Underscores" {
		t.Errorf("underscore results = %+v, %v", res, err)
	}

	res, err = b.Search(ctx, "über", search.SearchOptions{Limit: 10})
	if err != nil || len(res) != 1 || res[0].Title != "Über uns" {
		t.Errorf("umlaut results = %+v, %v", res, err)
	}
}

func TestQuotesAndCommasAroundAWord(t *testing.T) {
	b := setup(t)
	ctx := context.Background()
	for i, title := range []string{`The “Regatta” of 1926`, "«Регата» (1926)", "Fish, chips and C++"} {
		if err := b.Index(ctx, search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]uint{
		"regatta": 1, `"the regatta"`: 1, "“Regatta”": 1, "регата": 2, "(регата)": 2, "fish,": 3, "chips?": 3, "c++": 3, "+": 3,
	} {
		for _, fuzzy := range []bool{false, true} {
			if query == "+" && fuzzy { // no word starts with it
				continue
			}
			res, err := b.Search(ctx, query, search.SearchOptions{Fuzzy: fuzzy})
			if err != nil || len(res) != 1 || res[0].ID != want {
				t.Errorf("%s, fuzzy %v: %+v, %v; want %d", query, fuzzy, res, err, want)
			}
		}
	}
}

func TestWordsInQuotesAndBehindHyphensAreFound(t *testing.T) {
	b := setup(t)
	ctx := context.Background()
	if err := b.Index(ctx, search.Entry{Type: "blog.BlogPage", ID: 1, Title: "The “Marie-Louise” sails", Body: "Skipper/owner: Yann."}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		"marie": 1, "lou": 1, "owner": 1, `"marie-louise"`: 1, "„marie-louise“, sails": 1, "yann.": 1,
		"ouise": 0, "ann": 0, `"`: 0, "": 0,
	} {
		res, err := b.Search(ctx, query, search.SearchOptions{Fuzzy: true})
		if err != nil || len(res) != want {
			t.Errorf("%q finds %d, %v, want %d", query, len(res), err, want)
		}
	}
}

func TestSearchReadsOnlyTheRowsThatMatch(t *testing.T) {
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	b := search.NewSimpleBackend(db)
	ctx := context.Background()
	for i, title := range []string{"Über uns", "ПРИВІТ", "ΑΘΗΝΑ", "Contact"} {
		if err := b.Index(ctx, search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	var read int64
	if err := db.Callback().Query().After("gorm:query").Register("count", func(tx *gorm.DB) { read = tx.RowsAffected }); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"über", "привіт", "αθηνα", "contact"} {
		res, err := b.Search(ctx, query, search.SearchOptions{Limit: 10})
		if err != nil || len(res) != 1 || read != 1 {
			t.Errorf("%s: %d results out of %d rows, %v", query, len(res), read, err)
		}
	}
}

func TestSnippetOfLettersThatChangeSize(t *testing.T) {
	b := setup(t)
	ctx := context.Background()
	for i, body := range []string{
		strings.Repeat("Ⱥ", 300) + " needle",
		strings.Repeat("\u212a", 300) + " needle " + strings.Repeat("ж", 300),
		strings.Repeat("ж", 100) + "Needle" + strings.Repeat("ж", 300),
	} {
		if err := b.Index(ctx, search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: "Letters", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{"needle", "letters"} {
		res, err := b.Search(ctx, query, search.SearchOptions{})
		if err != nil || len(res) != 3 {
			t.Fatalf("%s: results = %+v, %v", query, res, err)
		}
		for _, r := range res {
			if !utf8.ValidString(r.Snippet) {
				t.Errorf("%s: the snippet of page %d is cut inside a letter: %q", query, r.ID, r.Snippet)
			}
			if query == "needle" && !strings.Contains(strings.ToLower(r.Snippet), "needle") {
				t.Errorf("the snippet of page %d does not show the match: %q", r.ID, r.Snippet)
			}
		}
	}
}
