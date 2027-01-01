package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

type chronicle struct {
	page.BasePage
	Summary string `json:"summary"`
	Year    int    `json:"year"`
}

func (chronicle) ContentType() string  { return "tests.Chronicle" }
func (chronicle) TemplatePath() string { return "templates/gallery.html" }

// The search is a part of an ordinary query, with everything that GORM has for that.
func TestSearchWithGORM(t *testing.T) {
	t.Run("as usual", func(t *testing.T) { searchWithGORM(t, false, false) })
	t.Run("with prepared statements", func(t *testing.T) { searchWithGORM(t, true, false) })
	if os.Getenv("GOTAIL_TEST_POSTGRES") != "" {
		t.Run("with the search of PostgreSQL", func(t *testing.T) { searchWithGORM(t, false, true) })
	}
}

func searchWithGORM(t *testing.T, prepare, isFullText bool) {
	t.Chdir(t.TempDir())
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&ware{})
	cfg := gotail.Config{DB: testutil.NewTestDB(t, &warePart{}).Session(&gorm.Session{PrepareStmt: prepare}), SecretKey: testutil.SecretKey}
	if isFullText {
		find, err := search.NewPostgresFTSBackend(cfg.DB, "simple")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Search = find
	}
	db := startProject(t, cfg, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{}, &gallery{}).DB()
	add := func(title, summary string, year int, isOnline bool) *chronicle {
		t.Helper()
		e := &chronicle{BasePage: page.BasePage{Title: title}, Summary: summary, Year: year}
		if isOnline {
			e.PublishedAt = new(time.Now())
		}
		if err := db.Create(e).Error; err != nil {
			t.Fatal(err)
		}
		return e
	}
	add("In the town", "Everybody waits for the night ferry", 2024, true)
	add("The Night Ferry is late", "Again", 2026, true)
	draft := add("A night on the ferry", "Nobody has read it yet", 2026, false)
	add("Night ferry", "A poem", 2025, true)
	add("Bread", "Baked at night", 2026, true)
	testutil.Stored(t, db, gallery{BasePage: page.BasePage{Title: "Photos of the night ferry", PublishedAt: new(time.Now())}})
	testutil.Stored(t, db, ware{Name: "Ferry ticket", Stock: 3})
	testutil.Stored(t, db, ware{Name: "Night lamp"})
	testutil.Stored(t, db, media.Document{Title: "Ferry timetable", DownloadFilename: "times.txt", Upload: strings.NewReader("8:00")})

	ferry := search.For(" the “Night ferry” ")
	titles := func(q *gorm.DB) (found []string) {
		t.Helper()
		var entries []chronicle
		if err := q.Find(&entries).Error; err != nil {
			t.Error(err)
		}
		for _, e := range entries {
			if found = append(found, e.Title); e.Summary == "" || e.URL() == "" {
				t.Errorf("without its own fields: %+v", e)
			}
		}
		return found
	}
	night := search.For("night ferry")
	for what, c := range map[string]struct {
		q    *gorm.DB
		want string
	}{
		"the best match first":       {db.Scopes(night).Where("live"), "Night ferry|The Night Ferry is late|In the town"},
		"with drafts":                {db.Scopes(night), "Night ferry|A night on the ferry|The Night Ferry is late|In the town"},
		"every word":                 {db.Scopes(ferry).Where("live"), "The Night Ferry is late|In the town"},
		"with another condition":     {db.Where("live AND year > ?", 2024).Scopes(night), "Night ferry|The Night Ferry is late"},
		"the second page":            {db.Scopes(night).Where("live").Limit(1).Offset(1), "The Night Ferry is late"},
		"an order of the project":    {db.Scopes(night).Where("live").Order("year"), "In the town|Night ferry|The Night Ferry is late"},
		"an order that comes before": {db.Order("year DESC").Scopes(night).Where("live"), "The Night Ferry is late|Night ferry|In the town"},
		"a part of a word":           {db.Scopes(search.For("FERR")).Where("live AND year = ?", 2026), "The Night Ferry is late"},
		"or another condition":       {db.Scopes(night).Where("live AND year = ?", 2025).Or("live AND year = ?", 2026), "Night ferry|The Night Ferry is late"},
		"in brackets":                {db.Where(db.Where("title = ?", "Bread").Or(db.Scopes(night))).Where("live AND year = ?", 2026).Order("title"), "Bread|The Night Ferry is late"},
		"only in brackets":           {db.Where(db.Scopes(night)).Where("live").Order("year"), "In the town|Night ferry|The Night Ferry is late"},
		"without Scopes":             {night(db).Where("live"), "Night ferry|The Night Ferry is late|In the town"},
		"no words":                   {db.Scopes(search.For(" ,. ")), ""},
		"what nobody has written":    {db.Scopes(search.For("night bus")), ""},
		"signs of a pattern":         {db.Scopes(search.For("*")), ""},
	} {
		if isFullText && (what == "a part of a word" || what == "with drafts") {
			continue // it knows only whole ones, and has an opinion of its own about two that are as good for the others
		}
		if got := strings.Join(titles(c.q), "|"); got != c.want {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
	}

	var n int64
	var one chronicle
	var years []int
	var groups []struct{ Year, N int }
	var pages []page.BasePage
	var wares []ware
	var files []media.Document
	if err := errors.Join(
		db.Model(&chronicle{}).Scopes(night).Where("live").Count(&n).Error,
		db.Scopes(night).Where("live").First(&one).Error,
		db.Model(&chronicle{}).Scopes(night).Distinct().Pluck("year", &years).Error,
		db.Model(&chronicle{}).Scopes(night).Select("year, count(*) AS n").Group("year").Scan(&groups).Error,
		db.Scopes(night).Where("live").Find(&pages).Error,
		db.Scopes(search.For("ferry")).Where("stock > 0").Find(&wares).Error,
		db.Scopes(search.For("ferry")).Find(&files).Error,
	); err != nil {
		t.Fatal(err)
	}
	slices.Sort(years)
	if n != 3 || one.Title != "Night ferry" || !slices.Equal(years, []int{2024, 2025, 2026}) || len(groups) != 3 {
		t.Errorf("%d, %q, %v, %v", n, one.Title, years, groups)
	}
	var all []string
	for _, p := range pages {
		all = append(all, p.Title)
	}
	if !slices.Equal(all, []string{"Night ferry", "Photos of the night ferry", "The Night Ferry is late", "In the town"}) {
		t.Errorf("of all types it finds %q", all)
	}
	if len(wares) != 1 || wares[0].Name != "Ferry ticket" || len(files) != 1 || files[0].Title != "Ferry timetable" {
		t.Errorf("wares %+v, documents %+v", wares, files)
	}
	type visit struct{ ID uint }
	if err := db.Scopes(search.For("ferry")).Find(&[]visit{}).Error; err == nil || !strings.Contains(err.Error(), "tests.visit is none of them") {
		t.Errorf("a table that the search does not know: %v", err)
	}

	// A search page with numbers: GORM goes on with the same query.
	q := db.Model(&chronicle{}).Scopes(night).Where("live")
	var years2 struct{ First, Last, N int }
	var last int
	var each []int
	if err := errors.Join(q.Count(&n).Error, db.Model(&chronicle{}).Scopes(night).Where("live").Select("min(year) AS first, max(year) AS last, count(*) AS n").Scan(&years2).Error,
		db.Model(&chronicle{}).Scopes(night).Where("live").Select("max(year)").Scan(&last).Error, db.Model(&chronicle{}).Scopes(night).Pluck("DISTINCT year", &each).Error); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(titles(q.Limit(2)), "|"); n != 3 || got != "Night ferry|The Night Ferry is late" || fmt.Sprint(years2) != "{2024 2026 3}" || last != 2026 || len(each) != 3 {
		t.Errorf("%d pages, the first are %q, %v, %d, %v", n, got, years2, last, each)
	}

	// A whole word counts for more than a part of one.
	add("Modern art", "A word", 1950, true)
	for _, title := range []string{"Party", "Start", "Apartments"} {
		add(title, "A part of one", 1950, true)
	}
	if got := titles(db.Scopes(search.For("art")).Limit(1)); !slices.Equal(got, []string{"Modern art"}) {
		t.Errorf("for art the first one is %q", got)
	}

	// What it finds can be changed, also in a transaction.
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&chronicle{}).Scopes(night).Where("live").Update("year", 1999).Error
	}); err != nil {
		t.Fatal(err)
	}
	if got := titles(db.Where("year = ?", 1999)); len(got) != 3 {
		t.Errorf("changed are %q", got)
	}
	if err := db.Delete(draft).Error; err != nil {
		t.Fatal(err)
	}
	if got := titles(db.Scopes(night).Where("title LIKE ?", "A night%")); len(got) != 0 {
		t.Errorf("it finds what is in the trash bin: %q", got)
	}
	var trashed []string
	if err := db.Unscoped().Model(&chronicle{}).Scopes(night).Where("deleted_at IS NOT NULL").Pluck("title", &trashed).Error; err != nil || !slices.Equal(trashed, []string{draft.Title}) {
		t.Errorf("in the trash bin it finds %q, %v", trashed, err)
	}
}

// foundElsewhere is a search of the project, which knows only IDs.
type foundElsewhere struct{ found []search.SearchResult }

func (f *foundElsewhere) Index(context.Context, ...search.Entry) error  { return nil }
func (f *foundElsewhere) Remove(context.Context, string, ...uint) error { return nil }
func (f *foundElsewhere) Clear(context.Context) error                   { return nil }
func (f *foundElsewhere) Search(_ context.Context, words string, opts search.SearchOptions) ([]search.SearchResult, error) {
	if words != "ferry" || len(opts.ContentTypes) != 1 || opts.ContentTypes[0] != "tests.Chronicle" {
		return nil, fmt.Errorf("asked for %q with %+v", words, opts)
	}
	return f.found, nil
}

// synonyms is one of GoTail's with a little more.
type synonyms struct{ *search.SimpleBackend }

func (s synonyms) Search(ctx context.Context, words string, opts search.SearchOptions) ([]search.SearchResult, error) {
	return s.SimpleBackend.Search(ctx, strings.ReplaceAll(words, "boat", "ferry"), opts)
}

func TestASearchAroundThatOfGoTail(t *testing.T) {
	own := testutil.NewTestDB(t)
	t.Chdir(t.TempDir())
	db := startProject(t, gotail.Config{DB: own, SecretKey: testutil.SecretKey, Search: synonyms{search.NewSimpleBackend(own)}}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{}).DB()
	testutil.Stored(t, db, chronicle{BasePage: page.BasePage{Title: "The ferry"}})
	var found []chronicle
	if err := db.Scopes(search.For("boat")).Find(&found).Error; err != nil || len(found) != 1 {
		t.Errorf("%v, %v", found, err)
	}
}

// The index may be somewhere else than the content.
func TestAnIndexInAnotherDatabaseWithGORM(t *testing.T) {
	elsewhere := testutil.NewTestDB(t, &search.ContentIndex{})
	db := newProject(t, gotail.Config{Search: search.NewSimpleBackend(elsewhere)}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{}).DB()
	first := testutil.Stored(t, db, chronicle{BasePage: page.BasePage{Title: "The ferry"}})
	testutil.Stored(t, db, chronicle{BasePage: page.BasePage{Title: "Ferry"}})
	check := func(when string, want ...string) {
		t.Helper()
		var found []string
		if err := db.Model(&chronicle{}).Scopes(search.For("ferry")).Pluck("title", &found).Error; err != nil || !slices.Equal(found, want) {
			t.Errorf("%s it finds %q, %v, want %q", when, found, err, want)
		}
	}
	check("at first", "Ferry", "The ferry")
	if err := db.Delete(first).Error; err != nil {
		t.Fatal(err)
	}
	check("after a deletion", "Ferry")
	if err := db.Unscoped().Model(first).Update("deleted_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	check("when it is back", "Ferry", "The ferry")
}

func TestAnotherSearchWithGORM(t *testing.T) {
	elsewhere := &foundElsewhere{}
	db := newProject(t, gotail.Config{Search: elsewhere}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{}).DB()
	for i, title := range []string{"One", "Two", "Three"} {
		e := testutil.Stored(t, db, chronicle{BasePage: page.BasePage{Title: title, PublishedAt: new(time.Now())}, Year: i})
		if title != "Two" {
			elsewhere.found = append([]search.SearchResult{{ContentType: "tests.Chronicle", ID: e.ID}}, elsewhere.found...)
		}
	}
	var found []chronicle
	var n int64
	err := errors.Join(db.Scopes(search.For("ferry")).Where("live").Find(&found).Error, db.Model(&chronicle{}).Scopes(search.For("ferry")).Where("year > 0").Count(&n).Error)
	if err != nil || len(found) != 2 || found[0].Title != "Three" || found[1].Title != "One" || n != 1 {
		t.Errorf("%+v, %d, %v", found, n, err)
	}
	elsewhere.found = nil
	if err := db.Scopes(search.For("ferry")).Find(&found).Error; err != nil || len(found) != 0 {
		t.Errorf("%+v, %v", found, err)
	}
}

// A page keeps its text in the index while it is in the trash bin. Once it is gone for good, the text is gone as well.
func TestPagesThatCodeDeletesForGoodLeaveTheIndex(t *testing.T) {
	t.Chdir(t.TempDir())
	p := startProject(t, gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{})
	year := testutil.Stored(t, p.DB(), chronicle{BasePage: page.BasePage{Title: "Year"}})
	day := testutil.Stored(t, p.DB(), chronicle{BasePage: page.BasePage{Title: "Day", ParentID: year.ID}, Summary: "lawyer"})
	entries := func() (n int64) {
		if err := p.DB().Model(&search.ContentIndex{}).Where("page AND object_id IN ?", []uint{year.ID, day.ID}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := p.DB().Select("Children").Delete(year).Error; err != nil || entries() != 2 {
		t.Fatalf("in the trash bin: %d entries, %v", entries(), err)
	}
	if err := p.DB().Unscoped().Select("Children").Delete(year).Error; err != nil || entries() != 0 {
		t.Errorf("gone for good: %d entries, %v", entries(), err)
	}
}
