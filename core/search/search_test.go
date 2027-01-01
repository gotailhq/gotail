package search_test

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/internal/instead"
	"gotail.org/internal/testutil"
)

func setup(t *testing.T) *search.SimpleBackend {
	t.Helper()
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	return search.NewSimpleBackend(db)
}

// backendsOf returns those of GoTail that work with db.
func backendsOf(t *testing.T, db *gorm.DB) []search.SearchBackend {
	t.Helper()
	backends := []search.SearchBackend{search.NewSimpleBackend(db)}
	if db.Name() == "postgres" {
		b, err := search.NewPostgresFTSBackend(db, "simple")
		if err != nil {
			t.Fatal(err)
		}
		backends = append(backends, b)
	}
	return backends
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

func TestTheBestPageOfALargeSiteComesFirst(t *testing.T) {
	b := setup(t)
	var entries []search.Entry
	for i := range 1500 {
		entries = append(entries, search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: fmt.Sprint("Story ", i), Body: "News from the harbour"})
	}
	entries = append(entries, search.Entry{Type: "blog.BlogPage", ID: 5000, Title: "The Harbour Festival", Body: "Boats and music"})
	if err := b.Index(context.Background(), entries...); err != nil {
		t.Fatal(err)
	}
	found, err := b.Search(context.Background(), "harbour", search.SearchOptions{Limit: 3})
	if err != nil || len(found) != 3 || found[0].Title != "The Harbour Festival" {
		t.Errorf("the first three are %+v, %v", found, err)
	}
}

// People type the name of what they look for. The admin shows the kind of content with the best result first.
func TestWhatIsCalledLikeTheTypedWordsComesFirst(t *testing.T) {
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	for _, b := range backendsOf(t, db) {
		var entries []search.Entry
		for i, e := range []search.Entry{
			{Title: "News from the harbour", Body: "Harbour, harbour, harbour. Nobody sails in winter."},
			{Title: "Adapting to winter", Body: "Ada adapts, and Adam too."},
			{Title: "Harbours of the north", Body: "Every harbour has a lighthouse."},
			{Title: "«Harbour life», in pictures", Body: "The harbour in winter."},
			{Title: "Harbour", Body: "Boats."},
			{Title: "Portrait of Ada", Body: "Ada at her desk."},
			{Title: "Ada Marsh"},
			{Title: "ПРИВІТ, світе"},
			{Title: "Знову привіт", Body: "Привіт, привіт."},
		} {
			e.Type, e.ID = "blog.BlogPage", uint(i+1)
			entries = append(entries, e)
		}
		if err := b.Index(t.Context(), entries...); err != nil {
			t.Fatal(err)
		}
		for query, want := range map[string][]string{
			"harbour":      {"Harbour", "«Harbour life», in pictures"},
			"harb":         {"Harbours of the north", "«Harbour life», in pictures", "Harbour"},
			"harbour life": {"«Harbour life», in pictures"},
			"“harbour” li": {"«Harbour life», in pictures"},
			"ada":          {"Ada Marsh"},
			"привіт":       {"ПРИВІТ, світе", "Знову привіт"},
		} {
			found, err := b.Search(t.Context(), query, search.SearchOptions{Limit: len(want), Fuzzy: true})
			var got []string
			for _, r := range found {
				got = append(got, r.Title)
			}
			if query == "harb" { // which of them comes first does not matter
				slices.Sort(got)
				slices.Sort(want)
			}
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%T: %s finds %q, %v, want %q", b, query, got, err, want)
			}
		}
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

// PostgreSQL refuses every query with such a character, and anybody can write /search?q=%00.
func TestANulInTheWordsIsLeftOut(t *testing.T) {
	for _, b := range backendsOf(t, testutil.NewTestDB(t, &search.ContentIndex{})) {
		if err := b.Index(t.Context(), search.Entry{Type: "blog.BlogPage", ID: 1, Title: "Regatta"}); err != nil {
			t.Fatal(err)
		}
		for query, want := range map[string]int{"\x00": 0, "rega\x00tta": 1, "regatta \x00": 1} {
			if found, err := b.Search(t.Context(), query, search.SearchOptions{}); err != nil || len(found) != want {
				t.Errorf("%T: %q finds %d, %v, want %d", b, query, len(found), err, want)
			}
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
	var read int
	count := func(tx *gorm.DB) {
		if read > 0 {
			return // the results are read again by their IDs
		}
		sql := "SELECT COUNT(*) FROM (" + tx.Statement.SQL.String() + ") AS found"
		if err := tx.Statement.ConnPool.QueryRowContext(ctx, sql, tx.Statement.Vars...).Scan(&read); err != nil {
			t.Error(err)
		}
	}
	if err := db.Callback().Row().After("gorm:row").Register("count", count); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"über", "привіт", "αθηνα", "contact"} {
		read = 0
		res, err := b.Search(ctx, query, search.SearchOptions{Limit: 10})
		if err != nil || len(res) != 1 || read != 1 {
			t.Errorf("%s: %d results out of %d rows, %v", query, len(res), read, err)
		}
	}
}

// On SQLite a save waits until nobody reads. When many people searched a large site, it waited for too long.
func TestSomebodyCanSaveWhileOthersSearch(t *testing.T) {
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	b := search.NewSimpleBackend(db)
	entries := make([]search.Entry, 1200)
	for i := range entries {
		entries[i] = search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: "Harbour"}
	}
	if err := b.Index(t.Context(), entries...); err != nil {
		t.Fatal(err)
	}
	saves := 0
	err := db.Callback().Row().Before("gorm:row").Register("save", func(*gorm.DB) {
		saves++
		if err := b.Index(t.Context(), search.Entry{Type: "blog.BlogPage", ID: uint(5000 + saves), Title: "Ferry"}); err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if found, err := b.Search(t.Context(), "harbour", search.SearchOptions{}); err != nil || len(found) != 1200 {
		t.Errorf("%d results, %v", len(found), err)
	}
	if saves < 3 {
		t.Errorf("there were %d moments to save something", saves)
	}
}

// Otherwise a few people who search at the same time end the program on a small server.
func TestASearchHoldsOneTextAtATime(t *testing.T) {
	const texts, size = 200, 100 << 10
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	entries := make([]search.Entry, texts)
	for i := range entries {
		entries[i] = search.Entry{Type: "blog.BlogPage", ID: uint(i + 1), Title: "Harbour", Body: strings.Repeat("The ferry leaves at noon. ", size/26)}
	}
	if err := search.NewSimpleBackend(db).Index(t.Context(), entries...); err != nil {
		t.Fatal(err)
	}
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	inUse := func() uint64 { // at the last garbage collection, and there are many of them during a search
		live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		metrics.Read(live)
		return live[0].Value.Uint64()
	}
	for _, b := range backendsOf(t, db) {
		for _, opts := range []search.SearchOptions{{Limit: 3}, {}} {
			runtime.GC()
			before := inUse()
			found, err := b.Search(t.Context(), "ferry", opts)
			if err != nil || len(found) != cmp.Or(opts.Limit, texts) {
				t.Fatalf("%T finds %d, %v", b, len(found), err)
			}
			if after := inUse(); after > before+texts*size/4 {
				t.Errorf("%T, %d results: %d MB of the texts are in memory together, of %d MB", b, len(found), (after-before)>>20, texts*size>>20)
			}
		}
	}
}

func TestAnExcerptHasWholeWords(t *testing.T) {
	b := setup(t)
	body := strings.Repeat("Every morning the ferry crosses the bay. ", 6) + "Then a needle falls. " + strings.Repeat("Nobody has seen it since. ", 6)
	if err := b.Index(t.Context(), search.Entry{Type: "blog.BlogPage", ID: 1, Title: "Ferry", Body: body}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"needle", "every", "since"} {
		found, err := b.Search(t.Context(), query, search.SearchOptions{})
		if err != nil || len(found) != 1 {
			t.Fatalf("%s: %+v, %v", query, found, err)
		}
		text := found[0].Snippet
		words := strings.Fields(strings.Trim(text, "…"))
		if !strings.Contains(strings.ToLower(text), query) || !strings.Contains(" "+body, " "+strings.Join(words, " ")+" ") {
			t.Errorf("%s: a word is cut in %q", query, text)
		}
		if n := utf8.RuneCountInString(text); n < 120 || n > 162 {
			t.Errorf("%s: the excerpt has %d letters", query, n)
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

func TestTheSearchOfOneSiteLeavesOutThePagesOfOthers(t *testing.T) {
	db := testutil.NewTestDB(t, &search.ContentIndex{}, &page.BasePage{})
	backends := backendsOf(t, db)
	ctx := context.Background()
	author := search.Entry{Type: "snippet:authors", ID: 3, Title: "Tickets by Ada"}
	if err := backends[0].Index(ctx, author); err != nil {
		t.Fatal(err)
	}
	for id, path := range map[uint]page.Path{3: "root.home", 4: "root.home.tickets", 5: "root.festival", 6: "root.festival.tickets", 7: "root.festival-2.tickets"} {
		if err := instead.Own(db).Create(&page.BasePage{ID: id, Path: path, Title: "Tickets", Slug: path.Slug(), ContentType: "blog.Post"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := backends[0].Index(ctx, search.Entry{Type: "blog.Post", ID: id, Title: "Tickets", Page: true, Live: id != 5}); err != nil {
			t.Fatal(err)
		}
	}
	festival := page.SiteTree{Site: page.Site{ID: 2}, RootPath: "root.festival"}
	gone := page.SiteTree{Site: page.Site{ID: 9}}
	for _, b := range backends {
		for _, c := range []struct {
			opts search.SearchOptions
			want string
		}{
			{search.SearchOptions{}, "3 3 4 5 6 7"},
			{search.SearchOptions{Site: festival}, "3 5 6"},
			{search.SearchOptions{Site: festival, Live: true}, "6"},
			{search.SearchOptions{Site: festival, ContentTypes: []string{"blog.Post"}}, "5 6"},
			{search.SearchOptions{Site: gone}, "3"},
		} {
			found, err := b.Search(ctx, "tickets", c.opts)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, hit := range found {
				ids = append(ids, fmt.Sprint(hit.ID))
			}
			slices.Sort(ids)
			if got := strings.Join(ids, " "); got != c.want {
				t.Errorf("%T with %+v finds %s, want %s", b, c.opts, got, c.want)
			}
		}
	}
}
