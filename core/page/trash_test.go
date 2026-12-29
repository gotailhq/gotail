package page_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/versioning"
	"gotail.org/internal/refusal"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// everything returns the rows of all tables that know something about pages.
func everything(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var out strings.Builder
	for _, table := range []string{"gotail_pages", "section_section_page", "blog_blog_post_page", "gotail_page_drafts", "gotail_page_reviews", "gotail_redirects"} {
		var rows []map[string]any
		if err := db.Table(table).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		lines := make([]string, len(rows))
		for i, row := range rows {
			lines[i] = fmt.Sprint(table, " ", row)
		}
		slices.Sort(lines)
		out.WriteString(strings.Join(lines, "\n") + "\n")
	}
	return out.String()
}

func onlyTrashed(t *testing.T, db *gorm.DB) *trash.Entry {
	t.Helper()
	var entries []trash.Entry
	if err := db.Find(&entries).Error; err != nil || len(entries) != 1 {
		t.Fatalf("%d things are in the trash (%v), want 1", len(entries), err)
	}
	return &entries[0]
}

func deletePage(t *testing.T, s *page.Store, p page.PageInterface) *trash.Entry {
	t.Helper()
	if err := s.DeletePage(context.Background(), p.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	return onlyTrashed(t, s.DB())
}

// deleteLarge is deletePage for a section that has more than one entry.
func deleteLarge(t *testing.T, s *page.Store, p page.PageInterface) (e trash.Entry) {
	t.Helper()
	if err := errors.Join(s.DeletePage(context.Background(), p.GetBasePage(), true), s.DB().Where("kind = ?", trash.Page).Take(&e).Error); err != nil {
		t.Fatal(err)
	}
	return e
}

// The rules of a project change, and what was there before may stay where it is.
func TestAPageComesBackToAPlaceWhereItsTypeIsNoLongerAllowed(t *testing.T) {
	s, root := newTestStore(t)
	old := mustCreate(t, s, root, "old")
	if err := s.DB().Exec("UPDATE gotail_pages SET content_type = 'blog.BlogPostPage' WHERE id = ?", old.ID).Error; err != nil {
		t.Fatal(err)
	}
	e := deletePage(t, s, old)
	if _, err := s.RestorePage(context.Background(), e.ID, nil, true); err != nil {
		t.Error(err)
	}
}

func TestARestoredSectionIsWhatItWas(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	mustCreate(t, s, root, "home")
	news := mustCreate(t, s, root, "news")
	mustCreate(t, s, root, "about")
	post := &BlogPostPage{Date: time.Date(1890, 5, 1, 0, 0, 0, 0, time.UTC), Excerpt: "It’s “here”\n", AuthorID: 7}
	post.Title, post.Slug = "The ferry", "ferry"
	if err := s.CreatePage(ctx, news.GetBasePage(), post); err != nil {
		t.Fatal(err)
	}
	for _, p := range []page.PageInterface{news, post} {
		if err := s.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	post.Title, post.Slug = "The new ferry", "new-ferry"
	if err := s.SavePage(ctx, post); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(ctx, post, 3, "Please look"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&redirect.Redirect{SiteID: 1, OldPath: "/old", PageID: &post.ID}).Error; err != nil {
		t.Fatal(err)
	}
	before := everything(t, db)

	e := deletePage(t, s, news)
	if e.Kind != trash.Page || e.ObjectID != news.ID || e.Title != "news" || e.Below != 1 || e.ParentID != root.ID {
		t.Errorf("the trash has %+v", e)
	}
	if left := everything(t, db); strings.Contains(left, "ferry") || strings.Contains(left, "/old") || strings.Contains(left, "Please look") {
		t.Errorf("this is left of a deleted section:\n%s", left)
	}

	back, err := s.RestorePage(ctx, e.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if back.Page.ID != news.ID || !back.Page.Live || back.IsRenamed || back.Drafts != nil {
		t.Errorf("what came back is %+v", back)
	}
	for _, p := range []*page.BasePage{news.GetBasePage(), post.GetBasePage()} {
		now, err := s.GetPage(ctx, p.ID)
		if err != nil || now.LastPublishedAt.Equal(*now.FirstPublishedAt) {
			t.Errorf("%s looks as if it went online for the first time (%v)", p.Title, err)
		}
		if moved := now.LastPublishedAt.Sub(*p.LastPublishedAt).Abs(); moved > 2*time.Microsecond {
			t.Errorf("%s was published last at %v, and that has moved by %v", p.Title, p.LastPublishedAt, moved)
		}
		if err := db.Model(now).UpdateColumn("last_published_at", p.LastPublishedAt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if after := everything(t, db); after != before {
		t.Errorf("the tables were\n%s\nand are\n%s", before, after)
	}
	if _, err := s.RestorePage(ctx, e.ID, nil, true); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("restoring it again: %v", err)
	}
}

// manyPosts writes posts with a draft and a redirect below a page.
func manyPosts(t *testing.T, db *gorm.DB, below *page.BasePage, n int) {
	t.Helper()
	posts := " FROM gotail_pages WHERE content_type = 'blog.BlogPostPage'"
	for _, sql := range []string{
		fmt.Sprintf(`INSERT INTO gotail_pages (path, depth, title, slug, content_type)
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
			SELECT '%s.p' || i, 2, 'Post ' || i, 'p' || i, 'blog.BlogPostPage' FROM n`, n, below.Path),
		"INSERT INTO blog_blog_post_page (base_id, date, excerpt, author_id) SELECT id, '2026-05-01', 'Text of ' || slug, id" + posts,
		`INSERT INTO gotail_page_drafts (page_id, slug, data, updated_at) SELECT id, slug, '{"Title":"Draft of ' || slug || '"}', '2026-05-01'` + posts,
		"INSERT INTO gotail_redirects (site_id, old_path, page_id) SELECT 1, '/old/' || slug, id" + posts,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// refusesAsBefore does what the versions 0.1.0 and 0.1.1 do with an entry. They know nothing of the rest, and must not forget it.
func refusesAsBefore(t *testing.T, db *gorm.DB, e trash.Entry) {
	t.Helper()
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, table := range e.Data {
			if err := table.Try(tx, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil || err.Error() != "The table gotail_trash is not there any more, so this cannot be restored." {
		t.Fatalf("an older version restores a part of the section: %v", err)
	}
}

func TestALargeSectionIsNeverInMemoryAsAWhole(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	news := mustCreate(t, s, root, "news")
	manyPosts(t, db, news.GetBasePage(), 450)
	before := everything(t, db)
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	if left := everything(t, db); strings.Contains(left, "Post") || strings.Contains(left, "/old/") {
		t.Errorf("this is left of a deleted section:\n%.400s", left)
	}
	var entries []trash.Entry
	if err := db.Order("id").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		for _, table := range e.Data {
			if len(table.Rows) > 200 && table.Name != "gotail_pages" { // whose rows are short
				t.Errorf("one row of the trash has %d rows of %s", len(table.Rows), table.Name)
			}
		}
	}
	if len(entries) < 7 || entries[0].Kind != trash.Page || entries[0].Below != 450 {
		t.Errorf("the trash has %d rows", len(entries))
	}
	refusesAsBefore(t, db, entries[0])

	heard := map[string]int{}
	hooks.AfterSave(func(_ context.Context, p *BlogPostPage) error { heard[p.Excerpt]++; return nil })
	if _, err := s.RestorePage(ctx, entries[0].ID, nil, true); err != nil {
		t.Fatal(err)
	}
	if after := everything(t, db); after != before {
		t.Errorf("the tables were\n%.600s\nand are\n%.600s", before, after)
	}
	if len(heard) != 450 || heard["Text of p450"] != 1 {
		t.Errorf("AfterSave has heard of %d posts", len(heard))
	}
	trashed := func() (n int64) {
		if err := db.Model(&trash.Entry{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := trashed(); n != 0 {
		t.Errorf("%d rows are left in the trash", n)
	}

	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	other := mustCreate(t, s, root, "other")
	if err := s.DeletePage(ctx, other.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	all := trashed()
	deleteFor := func(title string) {
		t.Helper()
		n, err := trash.Empty(ctx, db, nil, func(q *gorm.DB) *gorm.DB { return q.Where("title = ?", title) })
		if err != nil || n != 1 {
			t.Errorf("deleting %s for good: %d, %v", title, n, err)
		}
	}
	if deleteFor("other"); trashed() != all-1 {
		t.Errorf("another page took something of the section along: %d of %d rows are left", trashed(), all)
	}
	if deleteFor("news"); trashed() != 0 {
		t.Errorf("%d rows are left of what was deleted for good", trashed())
	}
}

func TestALargeSectionTakesTheRowsOfTheProjectAlong(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	if db.Dialector.Name() == "sqlite" {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1) // the next line is for one connection
		db.Exec("PRAGMA foreign_keys = ON")
	}
	news := mustCreate(t, s, root, "news")
	manyPosts(t, db, news.GetBasePage(), 450)
	posts := "FROM gotail_pages WHERE content_type = 'blog.BlogPostPage'"
	for _, sql := range []string{
		"DELETE FROM blog_blog_post_page", "DELETE FROM gotail_page_drafts", "DELETE FROM gotail_redirects", // so there is nothing else that is too much
		"CREATE TABLE comments (id integer PRIMARY KEY, page_id bigint REFERENCES gotail_pages (id) ON DELETE CASCADE, " +
			"also_on bigint REFERENCES gotail_pages (id) ON DELETE CASCADE, answers integer REFERENCES comments (id))",
		"INSERT INTO comments (id, page_id, also_on) SELECT id, id, (SELECT max(id) " + posts + ") " + posts,
		"INSERT INTO comments (id, page_id) SELECT 10000 + id, id " + posts,
		"UPDATE comments SET answers = (SELECT max(id) FROM comments) WHERE id % 50 = 0", // which comes back after them
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	comments := func() (rows []map[string]any) {
		t.Helper()
		if err := db.Table("comments").Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := comments()
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil || len(before) != 900 || len(comments()) != 0 {
		t.Fatalf("%d comments were there, and %d are, %v", len(before), len(comments()), err)
	}
	var entries []trash.Entry
	if err := db.Order("id").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		for _, table := range e.Belongings {
			if len(table.Rows) > 400 {
				t.Errorf("one row of the trash has %d comments", len(table.Rows))
			}
		}
	}
	refusesAsBefore(t, db, entries[0])
	if _, err := s.RestorePage(ctx, entries[0].ID, nil, true); err != nil {
		t.Fatal(err)
	}
	if after := comments(); !reflect.DeepEqual(after, before) {
		t.Errorf("%d comments were there, and %d are, or they have changed", len(before), len(after))
	}
}

// While a page is in the trash bin, others are deleted that its comments refer to. If they had been there, the database would have
// emptied that.
func TestTheRowsOfAProjectComeBackAsTheyWouldBeByNow(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	if db.Dialector.Name() == "sqlite" {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1) // the next line is for one connection
		db.Exec("PRAGMA foreign_keys = ON")
	}
	news := mustCreate(t, s, root, "news")
	post := &BlogPostPage{BasePage: page.BasePage{Title: "The ferry", Slug: "ferry"}, Date: time.Now()}
	if err := s.CreatePage(ctx, news.GetBasePage(), post); err != nil {
		t.Fatal(err)
	}
	run := func(statements ...string) {
		t.Helper()
		for _, sql := range statements {
			if err := db.Exec(strings.ReplaceAll(sql, "POST", fmt.Sprint(post.ID))).Error; err != nil {
				t.Fatal(sql, err)
			}
		}
	}
	run("CREATE TABLE people (id integer PRIMARY KEY)", "INSERT INTO people (id) VALUES (1), (2), (3)",
		"CREATE TABLE comments (id integer PRIMARY KEY, page_id bigint REFERENCES gotail_pages (id) ON DELETE CASCADE, writer integer REFERENCES people (id) ON DELETE SET NULL, "+
			"editor integer DEFAULT 3 REFERENCES people (id) ON DELETE SET DEFAULT, answers integer REFERENCES comments (id) ON DELETE SET NULL)",
		"INSERT INTO comments (id, page_id, writer, editor) VALUES (2, POST, 2, 2)", "INSERT INTO comments (id, page_id, writer, editor, answers) VALUES (1, POST, 1, 1, 2)",
		// These refer to the table of the type, and the first one to that of all pages as well.
		"CREATE TABLE post_tags (id integer PRIMARY KEY, post_id bigint REFERENCES blog_blog_post_page ON DELETE CASCADE, page_id bigint REFERENCES gotail_pages (id) ON DELETE CASCADE)",
		"INSERT INTO post_tags (id, post_id, page_id) VALUES (1, POST, POST), (2, POST, NULL)",
		"CREATE TABLE featured (id integer PRIMARY KEY, post_id bigint REFERENCES blog_blog_post_page (base_id) ON DELETE SET NULL)", "INSERT INTO featured (id, post_id) VALUES (1, POST)")
	e := deletePage(t, s, news)
	run("DELETE FROM people WHERE id = 1")
	if _, err := s.RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]string{
		"SELECT id || ':' || coalesce(writer, 0) || ',' || editor || ',' || coalesce(answers, 0) FROM comments ORDER BY id": "1:0,3,2 2:2,2,0",
		"SELECT id || ':' || (post_id = POST) || ',' || coalesce(page_id = POST, false) FROM post_tags ORDER BY id":         "",
		"SELECT id || ':' || (post_id = POST) FROM featured":                                                                "",
	} {
		var rows []string
		if err := db.Raw(strings.ReplaceAll(table, "POST", fmt.Sprint(post.ID))).Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		got := strings.Join(rows, " ")
		if want == "" { // SQLite writes 1 and 0
			got = strings.NewReplacer("true", "1", "false", "0").Replace(got)
			if want = "1:1,1 2:1,0"; strings.Contains(table, "featured") {
				want = "1:1"
			}
		}
		if got != want {
			t.Errorf("%s is %s, want %s", table, got, want)
		}
	}
}

// Somebody writes a comment, others answer, and the first one's account is deleted while the page is in the trash bin.
func TestRepliesToSomebodyWhoIsGoneComeBack(t *testing.T) {
	for _, action := range []string{"CASCADE", "SET NULL"} {
		t.Run(action, func(t *testing.T) {
			s, root := newTestStore(t)
			ctx, db := context.Background(), s.DB()
			if db.Dialector.Name() == "sqlite" {
				pool, err := db.DB()
				if err != nil {
					t.Fatal(err)
				}
				pool.SetMaxOpenConns(1) // the next line is for one connection
				db.Exec("PRAGMA foreign_keys = ON")
			}
			news := mustCreate(t, s, root, "news")
			run := func(statements ...string) {
				t.Helper()
				for _, sql := range statements {
					if err := db.Exec(strings.ReplaceAll(sql, "PAGE", fmt.Sprint(news.ID))).Error; err != nil {
						t.Fatal(sql, err)
					}
				}
			}
			run("CREATE TABLE people (id integer PRIMARY KEY)", "INSERT INTO people (id) VALUES (1), (2)",
				"CREATE TABLE comments (id integer PRIMARY KEY, page_id bigint REFERENCES gotail_pages (id) ON DELETE CASCADE, "+
					"writer integer REFERENCES people (id) ON DELETE SET NULL, answers integer REFERENCES comments (id) ON DELETE "+action+")",
				"INSERT INTO comments (id, page_id, writer, answers) VALUES (9, PAGE, 1, NULL)",
				"INSERT INTO comments (id, page_id, writer, answers) VALUES (3, PAGE, 2, 9)", "INSERT INTO comments (id, page_id, writer, answers) VALUES (2, PAGE, 2, 3)",
				"INSERT INTO comments (id, page_id, writer, answers) VALUES (4, PAGE, 1, 3)", "UPDATE comments SET answers = 2 WHERE id = 4")
			e := deletePage(t, s, news)
			run("DELETE FROM people WHERE id = 1")
			if _, err := s.RestorePage(ctx, e.ID, nil, true); err != nil {
				t.Fatal(err)
			}
			var rows []string
			if err := db.Raw("SELECT id || ':' || coalesce(writer, 0) || ',' || coalesce(answers, 0) FROM comments ORDER BY id").Scan(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if got, want := strings.Join(rows, " "), "2:2,3 3:2,9 4:0,2 9:0,0"; got != want {
				t.Errorf("came back: %s, want %s", got, want)
			}
		})
	}
}

type gallery struct {
	page.BasePage
	Cover *uint `json:"cover"`
}

func (gallery) ContentType() string          { return "boats.Gallery" }
func (gallery) AllowedParentTypes() []string { return nil }
func (gallery) AllowedChildTypes() []string  { return nil }
func (gallery) TemplatePath() string         { return "" }

// The photos go with their page, and one of them is its cover. A photo refers to the page, or to the row of its type.
func TestAGalleryComesBackWithItsCover(t *testing.T) {
	for _, tc := range []struct{ of, cover string }{
		{"gotail_pages", "REFERENCES photos"}, {"gotail_pages", "REFERENCES photos ON DELETE SET NULL"}, {"gotail_pages", "NOT NULL REFERENCES photos"},
		{"boats_gallery", "REFERENCES photos"}, {"boats_gallery", "REFERENCES photos ON DELETE SET NULL"},
	} {
		t.Run(tc.of+" "+tc.cover, func(t *testing.T) {
			s, root := newTestStore(t)
			ctx, db, key := context.Background(), s.DB(), "bigint"
			testutil.KeepForeignKeys(t, db)
			if db.Dialector.Name() == "sqlite" {
				key = "integer" // GORM would change another type, and the column would lose its foreign key
			}
			page.RegisterPageType(&gallery{})
			run := func(statements ...string) {
				t.Helper()
				for _, sql := range statements {
					if err := db.Exec(strings.ReplaceAll(sql, "KEY_TYPE", key)).Error; err != nil {
						t.Fatal(sql, err)
					}
				}
			}
			run("CREATE TABLE photos (id KEY_TYPE PRIMARY KEY)", "INSERT INTO photos VALUES (7), (8)",
				"CREATE TABLE boats_gallery (base_id KEY_TYPE PRIMARY KEY, cover KEY_TYPE "+tc.cover+")")
			if err := page.MigrateExtras(db); err != nil {
				t.Fatal(err)
			}
			boats := &gallery{BasePage: page.BasePage{Title: "Boats", Slug: "boats"}, Cover: new(uint(7))}
			if err := s.CreatePage(ctx, root, boats); err != nil {
				t.Fatal(err)
			}
			run("ALTER TABLE photos ADD page_id KEY_TYPE REFERENCES "+tc.of+" ON DELETE CASCADE", fmt.Sprint("UPDATE photos SET page_id = ", boats.ID))
			for range 2 {
				if _, err := s.RestorePage(ctx, deletePage(t, s, boats).ID, nil, true); err != nil {
					t.Fatal(err)
				}
				var photos, covers int
				if err := db.Raw("SELECT (SELECT count(*) FROM photos), (SELECT count(*) FROM boats_gallery WHERE cover = 7)").Row().Scan(&photos, &covers); err != nil || photos != 2 || covers != 1 {
					t.Errorf("%d of 2 photos came back, and %d of 1 cover, %v", photos, covers, err)
				}
			}
		})
	}
}

// The versions 0.1.0 and 0.1.1 have written everything into one row.
func TestASectionFromAnOlderVersionComesBack(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	news := mustCreate(t, s, root, "news")
	manyPosts(t, db, news.GetBasePage(), 450)
	before := everything(t, db)
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	var entries []trash.Entry
	if err := db.Order("id").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	old := &entries[0]
	old.Data = slices.DeleteFunc(old.Data, func(table trash.Table) bool { return len(table.Rows) == 0 })
	for _, e := range entries[1:] {
		at := slices.IndexFunc(old.Data, func(table trash.Table) bool { return table.Name == e.Data[0].Name })
		old.Data[at].Rows = append(old.Data[at].Rows, e.Data[0].Rows...)
	}
	if err := errors.Join(db.Save(old).Error, db.Where("id <> ?", old.ID).Delete(&trash.Entry{}).Error); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, old.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	if after := everything(t, db); after != before {
		t.Errorf("the tables were\n%.600s\nand are\n%.600s", before, after)
	}
}

func TestARestoredPageGetsAFreeAddress(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	about := mustCreate(t, s, root, "about")
	mustCreate(t, s, about.GetBasePage(), "team")
	if err := s.Publish(ctx, about); err != nil {
		t.Fatal(err)
	}
	about.Title = "About us"
	if err := s.SavePage(ctx, about); err != nil {
		t.Fatal(err)
	}
	e := deletePage(t, s, about)
	mustCreate(t, s, root, "about")
	mustCreate(t, s, root, "about-2")

	back, err := s.RestorePage(ctx, e.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if !back.IsRenamed || back.Page.Slug != "about-3" || back.Page.Path != "root.about-3" {
		t.Errorf("it is at %s with the slug %q", back.Page.Path, back.Page.Slug)
	}
	if _, err := s.GetPageByPath(ctx, "root.about-3.team"); err != nil {
		t.Errorf("the page below it: %v", err)
	}
	draft, err := s.GetDraft(ctx, about.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b := draft.GetBasePage(); b.Title != "About us" || b.Slug != "about-3" {
		t.Errorf("its draft is %q at %q", b.Title, b.Slug)
	}
	if err := s.Publish(ctx, draft); err != nil {
		t.Errorf("its draft cannot be published: %v", err)
	}
}

func TestTheDraftOfARestoredPageCanBePublished(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	news := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, news); err != nil {
		t.Fatal(err)
	}
	news.Slug = "journal"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	restore := func(slug, want, told string) page.PageInterface {
		t.Helper()
		back, err := s.RestorePage(ctx, onlyTrashed(t, s.DB()).ID, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		draft, err := s.GetDraft(ctx, news.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := draft.GetBasePage().Slug; back.Page.Slug != slug || got != want || back.DraftSlug != told {
			t.Errorf("it is at %s, and its draft at %q (told: %q), want %q and %q (told: %q)", back.Page.Path, got, back.DraftSlug, slug, want, told)
		}
		if err := s.CreatePage(ctx, root, newSection(want)); !errors.Is(err, page.ErrSlugTaken) {
			t.Errorf("another page got the slug of the draft: %v", err)
		}
		return draft
	}
	deletePage(t, s, news)
	restore("news", "journal", "")
	deletePage(t, s, news)
	mustCreate(t, s, root, "journal") // nobody waits for it now
	draft := restore("news", "journal-2", "journal-2")
	draft.GetBasePage().Slug = "news-2"
	if err := s.SavePage(ctx, draft); err != nil {
		t.Fatal(err)
	}
	deletePage(t, s, news)
	mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, restore("news-2", "news-2", "")); err != nil {
		t.Errorf("the draft cannot be published: %v", err)
	}
}

type (
	linkedStory struct {
		page.BasePage
		Next   *uint `json:"next"`
		Writer *uint `json:"writer"`
	}
	linkedWriter struct {
		page.BasePage
		Name string `json:"name"`
	}
)

func (linkedStory) ContentType() string           { return "linked.Story" }
func (linkedStory) AllowedParentTypes() []string  { return nil }
func (linkedStory) AllowedChildTypes() []string   { return nil }
func (linkedStory) TemplatePath() string          { return "" }
func (linkedWriter) ContentType() string          { return "linked.Writer" }
func (linkedWriter) AllowedParentTypes() []string { return nil }
func (linkedWriter) AllowedChildTypes() []string  { return nil }
func (linkedWriter) TemplatePath() string         { return "" }

// The project has foreign keys between the tables of its types. Every story refers to the next one and to its writer, and all of them
// are in the section.
func TestPagesOfASectionStillReferToEachOther(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db, key := context.Background(), s.DB(), "bigint"
	if db.Dialector.Name() == "sqlite" {
		key = "integer" // GORM would change another type, and the column would lose its foreign key
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1) // the next line is for one connection
		db.Exec("PRAGMA foreign_keys = ON")
	}
	page.RegisterPageType(&linkedStory{})
	page.RegisterPageType(&linkedWriter{})
	run := func(sql string) {
		t.Helper()
		if err := db.Exec(strings.ReplaceAll(sql, "KEY_TYPE", key)).Error; err != nil {
			t.Fatal(sql, err)
		}
	}
	run("CREATE TABLE linked_writer (base_id KEY_TYPE PRIMARY KEY, name text)")
	run("CREATE TABLE linked_story (base_id KEY_TYPE PRIMARY KEY, next KEY_TYPE REFERENCES linked_story (base_id) ON DELETE SET NULL, writer KEY_TYPE REFERENCES linked_writer (base_id) ON DELETE SET NULL)")
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	news, writer := &linkedWriter{BasePage: page.BasePage{Title: "News", Slug: "news"}}, &linkedWriter{BasePage: page.BasePage{Title: "Yann", Slug: "yann"}}
	if err := s.CreatePage(ctx, root, news); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePage(ctx, news.GetBasePage(), writer); err != nil {
		t.Fatal(err)
	}
	const stories = trash.Portion + 20
	for i := range stories {
		p := &linkedStory{BasePage: page.BasePage{Title: fmt.Sprint("Story ", i), Slug: fmt.Sprint("story-", i)}, Writer: &writer.ID}
		if err := s.CreatePage(ctx, news.GetBasePage(), p); err != nil {
			t.Fatal(err)
		}
	}
	run("UPDATE linked_story SET next = base_id + 1 WHERE base_id < (SELECT max(base_id) FROM linked_story)")
	for range 3 { // the types have another order each time
		if _, err := s.RestorePage(ctx, deleteLarge(t, s, news).ID, nil, true); err != nil {
			t.Fatal(err)
		}
		var nexts, writers int
		if err := db.Raw("SELECT count(next), count(writer) FROM linked_story").Row().Scan(&nexts, &writers); err != nil || nexts != stories-1 || writers != stories {
			t.Fatalf("%d of %d stories know the next one, and %d their writer, %v", nexts, stories-1, writers, err)
		}
	}
	// One story is not in the section, and goes to the trash bin before it.
	alone := &linkedStory{BasePage: page.BasePage{Title: "Alone", Slug: "alone"}, Writer: &writer.ID}
	if err := s.CreatePage(ctx, root, alone); err != nil {
		t.Fatal(err)
	}
	e := deletePage(t, s, alone)
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, e.ID, nil, true); err == nil || err.Error() != "This refers to “News”, which is in the trash bin as well. Restore that first." {
		t.Errorf("a story whose writer went with a section: %v", err)
	}
}

// Their writer is deleted while the section is in the trash bin.
func TestASectionWhosePagesLackTheSameThing(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db, key := context.Background(), s.DB(), "bigint"
	if db.Dialector.Name() == "sqlite" {
		key = "integer"
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1) // the next line is for one connection
		db.Exec("PRAGMA foreign_keys = ON")
	}
	page.RegisterPageType(&linkedStory{})
	page.RegisterPageType(&linkedWriter{})
	for _, sql := range []string{"CREATE TABLE linked_writer (base_id KEY_TYPE PRIMARY KEY, name text)",
		"CREATE TABLE linked_story (base_id KEY_TYPE PRIMARY KEY, next KEY_TYPE, writer KEY_TYPE REFERENCES linked_writer (base_id) ON DELETE SET NULL)"} {
		if err := db.Exec(strings.ReplaceAll(sql, "KEY_TYPE", key)).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	news, writer := &linkedWriter{BasePage: page.BasePage{Title: "News", Slug: "news"}}, &linkedWriter{BasePage: page.BasePage{Title: "Yann", Slug: "yann"}}
	if err := errors.Join(s.CreatePage(ctx, root, news), s.CreatePage(ctx, root, writer)); err != nil {
		t.Fatal(err)
	}
	const stories = 60
	for i := range stories {
		if err := s.CreatePage(ctx, news.GetBasePage(), &linkedStory{BasePage: page.BasePage{Title: "Story", Slug: fmt.Sprint("story-", i)}, Writer: &writer.ID}); err != nil {
			t.Fatal(err)
		}
	}
	e := deletePage(t, s, news)
	if err := errors.Join(s.DeletePage(ctx, writer.GetBasePage(), true), db.Where("object_id = ?", writer.ID).Delete(&trash.Entry{}).Error); err != nil {
		t.Fatal(err)
	}
	statements := 0
	if err := db.Callback().Raw().After("gorm:raw").Register("test:count", func(*gorm.DB) { statements++ }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	var back, writers int
	if err := db.Raw("SELECT count(*), count(writer) FROM linked_story").Row().Scan(&back, &writers); err != nil || back != stories || writers != 0 || statements > stories {
		t.Errorf("%d of %d stories are back, %d with their writer, after %d statements, %v", back, stories, writers, statements, err)
	}
}

// Pages in the trash bin cannot be opened, so an editor would have to try which of them is in the way.
func TestASectionThatCannotComeBackSaysBecauseOfWhichPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	page.RegisterPageType(&numberedPage{})
	if err := page.MigrateExtras(s.DB()); err != nil {
		t.Fatal(err)
	}
	create := func(parent *page.BasePage, title, number string) *numberedPage {
		t.Helper()
		p := &numberedPage{Number: &number, BasePage: page.BasePage{Title: title, Slug: strings.ToLower(title)}}
		if err := errors.Join(s.CreatePage(ctx, parent, p), s.Publish(ctx, p)); err != nil {
			t.Fatal(err)
		}
		return p
	}
	knives := create(root, "Knives", "SKU-1")
	create(&knives.BasePage, "Bread", "SKU-2")
	for i := range trash.Portion { // so that the last one is in an entry of its own
		if err := s.CreatePage(ctx, &knives.BasePage, &numberedPage{BasePage: page.BasePage{Title: "Knife", Slug: fmt.Sprint("knife-", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	create(&knives.BasePage, "Cheese", "SKU-3")
	e := deleteLarge(t, s, knives)
	fish := create(root, "Fish", "SKU-3")
	const says = "“Cheese” is in this section and cannot come back: Number “SKU-3” is already taken by another page."
	if _, err := s.RestorePage(ctx, e.ID, nil, true); err == nil || err.Error() != says {
		t.Errorf("%v, want %s", err, says)
	}
	fish.Number = new("SKU-1")
	if err := s.Publish(ctx, fish); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, e.ID, nil, true); err == nil || err.Error() != "Number “SKU-1” is already taken by another page." {
		t.Errorf("of the page itself: %v", err)
	}
}

func TestAPageGoesBackBelowTheSameParent(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	archive := mustCreate(t, s, root, "archive")
	news := mustCreate(t, s, root, "news")
	ferry := mustCreate(t, s, news.GetBasePage(), "ferry")
	e := deletePage(t, s, ferry)

	if err := s.MovePage(ctx, news.GetBasePage(), archive.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	news.Slug = "old-news"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	back, err := s.RestorePage(ctx, e.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if back.Page.Path != "root.archive.old-news.ferry" || back.Page.Depth != 3 {
		t.Errorf("it is at %s, %d deep", back.Page.Path, back.Page.Depth)
	}
	if parent, err := s.GetPage(ctx, news.ID); err != nil || parent.NumChild != 1 {
		t.Errorf("its parent counts %d pages, %v", parent.NumChild, err)
	}
}

func TestAPageWithoutItsParentNeedsANewPlace(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	news, other := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "other")
	post := &BlogPostPage{}
	post.Title, post.Slug = "Ferry", "ferry"
	if err := s.CreatePage(ctx, news.GetBasePage(), post); err != nil {
		t.Fatal(err)
	}
	e := deletePage(t, s, post)
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}

	refuses := func(want string) {
		t.Helper()
		_, err := s.RestorePage(ctx, e.ID, nil, true)
		var refused *refusal.Error
		if !errors.As(err, &refused) || !slices.Equal(refused.Fields, []string{"parent"}) || err.Error() != want {
			t.Errorf("without its parent: %v, want %s", err, want)
		}
	}
	refuses("The page above it, “news”, is in the trash bin as well. Restore that first, or choose a new place.")
	if err := s.DB().Where("object_id = ?", news.ID).Delete(&trash.Entry{}).Error; err != nil {
		t.Fatal(err)
	}
	refuses("The page above it was deleted as well. Restore its section first if that is still in the trash bin, or choose a new place.")
	if _, err := s.RestorePage(ctx, e.ID, root, true); err == nil || !strings.Contains(err.Error(), "cannot be at the top level") {
		t.Errorf("a post at the top level: %v", err)
	}
	back, err := s.RestorePage(ctx, e.ID, other.GetBasePage(), true)
	if err != nil || back.Page.Path != "root.other.ferry" {
		t.Errorf("below another page: %+v, %v", back, err)
	}
}

func TestARestoredPageIsADraftForSomebodyWhoMayNotPublish(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()
	news := mustCreate(t, s, root, "news")
	ferry := mustCreate(t, s, news.GetBasePage(), "ferry")
	if err := s.Publish(ctx, ferry); err != nil {
		t.Fatal(err)
	}
	var heard []string
	hooks.AfterPublish(func(_ context.Context, p *page.BasePage) error {
		heard = append(heard, "published "+p.Slug)
		return nil
	})
	hooks.AfterSave(func(_ context.Context, p *page.BasePage) error { heard = append(heard, "saved "+p.Slug); return nil })

	back, err := s.RestorePage(ctx, deletePage(t, s, news).ID, nil, false)
	if err != nil || !slices.Equal(back.Drafts, []uint{ferry.ID}) {
		t.Fatalf("restored %+v, %v; want page %d as a draft", back, err, ferry.ID)
	}
	if p, err := s.GetPage(ctx, ferry.ID); err != nil || p.Live {
		t.Errorf("the page is online: %+v, %v", p, err)
	}
	if err := s.Publish(ctx, ferry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, deletePage(t, s, news).ID, nil, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"saved news", "saved ferry", "published ferry", "saved news", "published ferry"}
	if !slices.Equal(heard, want) {
		t.Errorf("the signals were %q, want %q", heard, want)
	}

	// As after Unpublish, lists and the search have what its editors see.
	ferry.GetBasePage().Title = "The new ferry"
	if err := s.SavePage(ctx, ferry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePage(ctx, deletePage(t, s, news).ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if p, err := s.GetPage(ctx, ferry.ID); err != nil || p.Live || p.HasUnpublishedChanges || p.Title != "The new ferry" {
		t.Errorf("a page with a draft came back as %+v, %v", p, err)
	}
}

func TestOnlyOneOfTwoPeopleRestoresAPage(t *testing.T) {
	s, root := newTestStore(t)
	e := deletePage(t, s, mustCreate(t, s, root, "news"))
	var restored atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, err := s.RestorePage(context.Background(), e.ID, nil, true)
			if err == nil {
				restored.Add(1)
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := restored.Load(); n != 1 {
		t.Errorf("it was restored %d times", n)
	}
	if home, err := s.GetPage(context.Background(), root.ID); err != nil || home.NumChild != 1 {
		t.Errorf("the top level counts %d pages, %v", home.NumChild, err)
	}
}

func TestDeletingWithoutATrashForgetsTheHistory(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	trash.UseDefault(false)
	s = page.NewStore(s.DB())
	news, about := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "about")
	ferry := mustCreate(t, s, news.GetBasePage(), "ferry")
	revisions := versioning.NewStore(s.DB())
	for _, id := range []uint{news.ID, about.ID, ferry.ID} {
		if _, err := revisions.CreateRevision(ctx, news.ContentType(), id, "x", 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeletePage(ctx, news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	var of []uint
	var trashed int64
	err := errors.Join(s.DB().Model(&versioning.Revision{}).Pluck("object_id", &of).Error, s.DB().Model(&trash.Entry{}).Count(&trashed).Error)
	if err != nil || trashed != 0 || !slices.Equal(of, []uint{about.ID}) {
		t.Errorf("%d things in the trash, and a history of the pages %v, %v", trashed, of, err)
	}
}

func TestARestoredPageGoesOnlineAtItsTimeUnlessThatIsOver(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	news := mustCreate(t, s, root, "news")
	planned, missed := mustCreate(t, s, news.GetBasePage(), "planned"), mustCreate(t, s, news.GetBasePage(), "missed")
	failed := mustCreate(t, s, news.GetBasePage(), "failed")
	at := time.Now().Add(48 * time.Hour)
	for _, p := range []page.PageInterface{planned, missed, failed} {
		if err := s.SchedulePublish(ctx, p, at, 7); err != nil {
			t.Fatal(err)
		}
	}
	want, err := s.Schedules(ctx, []uint{planned.GetBasePage().ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&page.Schedule{}).Where("page_id <> ?", planned.GetBasePage().ID).Update("at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailSchedule(ctx, *scheduleOf(t, s, failed.ID), "It could not."); err != nil {
		t.Fatal(err)
	}

	entry := deletePage(t, s, news)
	if due, err := s.DueSchedules(ctx); err != nil || len(due) != 0 {
		t.Errorf("%v are due while they are in the trash (%v)", due, err)
	}
	back, err := s.RestorePage(ctx, entry.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Missed) != 1 || back.Missed[0].PageID != missed.ID {
		t.Errorf("%+v will not go online any more, want only page %d", back.Missed, missed.ID)
	}
	got, err := s.Schedules(ctx, []uint{planned.ID, missed.ID, failed.ID})
	if err != nil || len(got) != 1 || !got[planned.GetBasePage().ID].At.Equal(want[planned.GetBasePage().ID].At) || got[planned.GetBasePage().ID].SetBy != 7 {
		t.Errorf("after they came back %v are scheduled (%v), want %v", got, err, want)
	}
	if next, err := s.NextSchedules(ctx, 10); err != nil || len(next) != 1 {
		t.Errorf("next is %v (%v)", next, err)
	}
}
