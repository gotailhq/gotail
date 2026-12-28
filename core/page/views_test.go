package page_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

func blogView() string { return page.ViewName("blog.BlogPostPage") }

func TestViewNaming(t *testing.T) {
	registerTestTypes(t)
	if got := blogView(); got != "page_blog_blog_post_page" {
		t.Errorf("blog view = %q, want page_blog_blog_post_page", got)
	}
	if got := page.ViewName("section.SectionPage"); got != "page_section_section_page" {
		t.Errorf("section view = %q, want page_section_section_page", got)
	}
	if got := page.ViewName("root.RootPage"); got != "" {
		t.Errorf("a type with no extra fields must have no view, got %q", got)
	}
	if got := page.ViewName("nope.Nope"); got != "" {
		t.Errorf("ViewName for an unregistered type = %q, want empty", got)
	}
}

// seedBlogPost creates a section with one blog post and returns the post's id.
func seedBlogPost(t *testing.T) (*page.Store, uint) {
	t.Helper()
	store, root := newTestStore(t)
	ctx := context.Background()

	section := &SectionPage{Intro: "Section intro"}
	section.Title, section.Slug = "Blog", "blog"
	if err := store.CreatePage(ctx, root, section); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, section); err != nil {
		t.Fatal(err)
	}

	post := &BlogPostPage{
		Date:     time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC),
		Excerpt:  "An excerpt",
		AuthorID: 7,
	}
	post.Title, post.Slug = "Hello", "hello"
	if err := store.CreatePage(ctx, section.GetBasePage(), post); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, post); err != nil {
		t.Fatal(err)
	}
	return store, post.ID
}

func TestViewReadsAsOneTable(t *testing.T) {
	testutil.SetTimeZone(t, "west", -5)
	store, id := seedBlogPost(t)
	view := blogView()

	// Plain GORM against the view: one query, no MaterializePage.
	var posts []BlogPostPage
	if err := store.DB().Table(view).Order("id ASC").Find(&posts).Error; err != nil {
		t.Fatalf("reading the view: %v", err)
	}
	if len(posts) != 1 {
		t.Fatalf("got %d rows, want 1", len(posts))
	}
	got := posts[0]

	if got.Excerpt != "An excerpt" || got.AuthorID != 7 {
		t.Errorf("extras columns missing: %+v", got)
	}
	if got.Date.Format(time.DateOnly) != "2026-03-14" {
		t.Errorf("date = %v", got.Date)
	}
	if got.ID != id || got.Title != "Hello" || got.Slug != "hello" || !got.Live {
		t.Errorf("page columns missing: %+v", got.BasePage)
	}
	if got.ContentType() != "blog.BlogPostPage" || got.Path == "" {
		t.Errorf("tree columns missing: %+v", got.BasePage)
	}
	if got.Depth != 2 { // root -> blog -> hello
		t.Errorf("depth = %d, want 2", got.Depth)
	}
}

func TestViewSupportsFiltersOnTypeColumns(t *testing.T) {
	store, _ := seedBlogPost(t)
	view := blogView()

	var hit []BlogPostPage
	if err := store.DB().Table(view).Where("author_id = ?", 7).Find(&hit).Error; err != nil {
		t.Fatal(err)
	}
	if len(hit) != 1 {
		t.Errorf("author_id filter = %d rows", len(hit))
	}

	var miss []BlogPostPage
	if err := store.DB().Table(view).Where("author_id = ?", 8).Find(&miss).Error; err != nil {
		t.Fatal(err)
	}
	if len(miss) != 0 {
		t.Errorf("author_id filter matched %d rows, want 0", len(miss))
	}

	// Page columns and type columns in the same WHERE clause.
	var both []BlogPostPage
	err := store.DB().Table(view).
		Where("live = ? AND excerpt LIKE ?", true, "%excerpt%").
		Find(&both).Error
	if err != nil {
		t.Fatal(err)
	}
	if len(both) != 1 {
		t.Errorf("combined filter = %d rows", len(both))
	}
}

func TestViewServesOnlyItsOwnType(t *testing.T) {
	store, _ := seedBlogPost(t)

	var posts []BlogPostPage
	if err := store.DB().Table(blogView()).Find(&posts).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range posts {
		if p.Slug == "blog" {
			t.Fatal("the view returned a page of another type")
		}
	}

	var sections []SectionPage
	if err := store.DB().Table(page.ViewName("section.SectionPage")).Find(&sections).Error; err != nil {
		t.Fatal(err)
	}
	if len(sections) != 1 || sections[0].Intro != "Section intro" {
		t.Errorf("section view = %+v", sections)
	}
}

func TestViewSeesEdits(t *testing.T) {
	store, id := seedBlogPost(t)
	ctx := context.Background()

	// A view is a query, not a copy: a write through the Store shows up.
	obj, err := store.GetMaterialized(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	post := obj.(*BlogPostPage)
	post.Excerpt = "Updated excerpt"
	if err := store.Publish(ctx, post); err != nil {
		t.Fatal(err)
	}

	var got []BlogPostPage
	if err := store.DB().Table(blogView()).Find(&got).Error; err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Excerpt != "Updated excerpt" {
		t.Errorf("the view did not see the write: %+v", got)
	}
}

func TestCreateViewsIsIdempotentAndKeepsForeignViews(t *testing.T) {
	store, _ := seedBlogPost(t)
	db := store.DB()

	if err := db.Exec("CREATE VIEW app_view AS SELECT 1 AS one").Error; err != nil {
		t.Fatal(err)
	}
	if err := page.CreateViews(db); err != nil {
		t.Fatalf("second CreateViews: %v", err)
	}

	count := func(name string) int64 {
		catalog := "sqlite_master WHERE type = 'view' AND name = ?"
		if db.Dialector.Name() == "postgres" {
			catalog = "pg_views WHERE viewname = ?"
		}
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM "+catalog, name).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("app_view"); n != 1 {
		t.Error("CreateViews dropped a view it does not own")
	}
	if n := count(blogView()); n != 1 {
		t.Error("the page view is missing after regeneration")
	}

	var posts []BlogPostPage
	if err := db.Table(blogView()).Find(&posts).Error; err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 {
		t.Errorf("rebuilt view returned %d rows", len(posts))
	}
}

func TestViewNameForTypeWithoutExtras(t *testing.T) {
	registerTestTypes(t)
	if got := page.ViewName("root.RootPage"); got != "" {
		t.Errorf("ViewName(root.RootPage) = %q, want empty: a type with no "+
			"extra fields is fully described by its pages row", got)
	}
	if got := page.ViewName("nope.Nope"); got != "" {
		t.Errorf("ViewName for an unregistered type = %q, want empty", got)
	}
}

// ReservedNamesPage has fields whose column names are SQL keywords.
type ReservedNamesPage struct {
	page.BasePage `gorm:"embedded"`
	Order         int    `json:"order"`
	From          string `json:"from"`
}

func (ReservedNamesPage) ContentType() string          { return "test.ReservedNamesPage" }
func (ReservedNamesPage) AllowedParentTypes() []string { return nil }
func (ReservedNamesPage) AllowedChildTypes() []string  { return nil }
func (ReservedNamesPage) TemplatePath() string         { return "" }

func TestViewWithReservedColumnNames(t *testing.T) {
	store, root := newTestStore(t)
	page.RegisterPageType(&ReservedNamesPage{})
	if err := page.MigrateExtras(store.DB()); err != nil {
		t.Fatal(err)
	}
	p := &ReservedNamesPage{Order: 3, From: "Kyiv"}
	p.Title, p.Slug = "Trip", "trip"
	if err := store.CreatePage(context.Background(), root, p); err != nil {
		t.Fatal(err)
	}
	var got []ReservedNamesPage
	if err := store.DB().Table(page.ViewName(p.ContentType())).Find(&got).Error; err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Order != 3 || got[0].From != "Kyiv" || got[0].Title != "Trip" {
		t.Errorf("view rows = %+v", got)
	}
}

func TestCreateViewsLeavesOtherViewsAlone(t *testing.T) {
	store, _ := seedBlogPost(t)
	db := store.DB()
	if err := db.Exec("CREATE VIEW page_stats AS SELECT live, COUNT(*) AS n FROM gotail_pages p GROUP BY live").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE gotail_pages ADD COLUMN gone text").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE VIEW page_old AS SELECT p.gone FROM gotail_pages p JOIN section_section_page x ON x.base_id = p.id").Error; err != nil {
		t.Fatal(err)
	}
	if err := page.CreateViews(db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasTable("page_stats") && db.Exec("SELECT * FROM page_stats").Error != nil {
		t.Error("the project's own view is gone")
	}
	if db.Exec("SELECT * FROM page_old").Error == nil {
		t.Error("the view of a type that is gone was kept")
	}
}

type twinPage struct {
	page.BasePage
	Body string
	ct   string
}

func (p twinPage) ContentType() string        { return p.ct }
func (twinPage) AllowedParentTypes() []string { return nil }
func (twinPage) AllowedChildTypes() []string  { return nil }
func (twinPage) TemplatePath() string         { return "" }

func TestPageTypesDoNotShareATable(t *testing.T) {
	page.ResetPageTypes()
	t.Cleanup(page.ResetPageTypes)
	for ct, table := range map[string]string{
		"blog.ArticlePage": "blog_article_page",
		"news.ArticlePage": "news_article_page",
		"models.HTMLPage":  "models_html_page",
		"models.Page":      "models_page",
	} {
		page.RegisterPageType(&twinPage{ct: ct})
		if got := page.ExtrasTableName(ct); got != table {
			t.Errorf("%s is stored in %q, want %q", ct, got, table)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("two types with one table were accepted")
		}
	}()
	page.RegisterPageType(&twinPage{ct: "blog_article.Page"})
}

type longNamedPage struct {
	page.BasePage
	Text string
}

func (longNamedPage) ContentType() string {
	return "internationalconferences.InternationalConferenceRegistrationPage"
}
func (longNamedPage) AllowedParentTypes() []string { return nil }
func (longNamedPage) AllowedChildTypes() []string  { return nil }
func (longNamedPage) TemplatePath() string         { return "" }

func TestTypeNamesThatPostgresWouldCut(t *testing.T) {
	page.ResetPageTypes()
	defer func() {
		if said := fmt.Sprint(recover()); !strings.Contains(said, "too long") {
			t.Errorf("registering it says %q", said)
		}
	}()
	page.RegisterPageType(&longNamedPage{})
}

// SQLite would carry all stories with their texts through the sorting, for the ten newest.
func TestAListSortsOnlyTheIDs(t *testing.T) {
	s, root := newTestStore(t)
	db := s.DB()
	if err := page.ReadTypes(db); err != nil {
		t.Fatal(err)
	}
	news := mustCreate(t, s, root, "news")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if err := s.Publish(t.Context(), mustCreate(t, s, &news.BasePage, name)); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(pages []*SectionPage) (all string) {
		for _, p := range pages {
			if p.Intro != "intro of "+p.Title {
				t.Errorf("%s has the intro %q", p.Title, p.Intro)
			}
			all += p.Title + " "
		}
		return all
	}
	live := func() *gorm.DB { return db.Where("live AND intro <> ?", "intro of c") }
	for want, q := range map[string]*gorm.DB{
		"e d ":            live().Order("title DESC").Limit(2),
		"b a ":            live().Order("title DESC, id").Limit(2).Offset(2),
		"b d ":            live().Or("title = ?", "news").Order("title").Limit(2).Offset(1),
		"a b c d e news ": db.Order("title").Limit(10),
		"news a b ":       db.Order("depth").Order("title").Limit(3),
	} {
		var some []*SectionPage
		if err := q.Find(&some).Error; err != nil || titles(some) != want {
			t.Errorf("%q instead of %q, %v", titles(some), want, err)
		}
	}

	var some []*SectionPage
	var n int64
	q := live().Order("title").Limit(2)
	if err := q.Find(&some).Error; err != nil || len(some) != 2 {
		t.Fatalf("%d pages, %v", len(some), err)
	}
	if err := q.Model(&SectionPage{}).Count(&n).Error; err != nil || n != 4 {
		t.Errorf("counting with the same query gives %d, %v", n, err)
	}
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Order("title").Limit(2).Find(&some) })
	if db.Name() == "sqlite" && strings.Count(sql, "SELECT") != 2 {
		t.Errorf("everything is sorted: %s", sql)
	}
}
