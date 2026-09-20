package page_test

import (
	"context"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/page"
)

// The page types registered by registerTestTypes give us both shapes: a type
// with extra fields (blog.BlogPostPage) and one without (root.RootPage).
//
// The view for blog.BlogPostPage is the point of these tests: it must let
// plain GORM read a page as a single flat table, with the page columns and the
// type's own columns side by side.

func blogView() string { return page.ViewName("blog.BlogPostPage") }

func TestViewNaming(t *testing.T) {
	registerTestTypes(t)
	// Derived from the type's storage table, prefixed so that an application's
	// own <something>_view is never mistaken for one of ours.
	if got := blogView(); got != "page_blog_post_pages" {
		t.Errorf("blog view = %q, want page_blog_post_pages", got)
	}
	if got := page.ViewName("section.SectionPage"); got != "page_section_pages" {
		t.Errorf("section view = %q, want page_section_pages", got)
	}
	if got := page.ViewName("root.RootPage"); got != "" {
		t.Errorf("a type with no extra fields must have no view, got %q", got)
	}
	if got := page.ViewName("nope.Nope"); got != "" {
		t.Errorf("ViewName for an unregistered type = %q, want empty", got)
	}
}

// seedBlogPost creates a section under the root and one blog post under it,
// and returns the store plus the post's id.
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
		Date:     time.Date(2026, 3, 14, 9, 0, 0, 0, time.UTC),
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

	// The type's own columns.
	if got.Excerpt != "An excerpt" || got.AuthorID != 7 {
		t.Errorf("extras columns missing: %+v", got)
	}
	if !got.Date.Equal(time.Date(2026, 3, 14, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("date = %v", got.Date)
	}
	// The page columns, from the same row.
	if got.ID != id || got.Title != "Hello" || got.Slug != "hello" || !got.Live {
		t.Errorf("page columns missing: %+v", got.BasePage)
	}
	if got.ContentType() != "blog.BlogPostPage" || got.Path == "" || got.URLPath == "" {
		t.Errorf("tree columns missing: %+v", got.BasePage)
	}
	if got.Depth != 2 { // root -> blog -> hello
		t.Errorf("depth = %d, want 2", got.Depth)
	}
}

func TestViewSupportsFiltersOnTypeColumns(t *testing.T) {
	store, _ := seedBlogPost(t)
	view := blogView()

	// A filter on the page type's own column, by its own name, with an index
	// behind it if the project adds one. This is what the JSON-column layout
	// would have given up.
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

	// The section is a different page type; its rows must not appear.
	var posts []BlogPostPage
	if err := store.DB().Table(blogView()).Find(&posts).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range posts {
		if p.Slug == "blog" {
			t.Fatal("the view returned a page of another type")
		}
	}

	// And the other type has its own view, with its own column.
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
	if err := store.SavePage(ctx, post); err != nil {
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

	// A view the application owns.
	if err := db.Exec("CREATE VIEW app_view AS SELECT 1 AS one").Error; err != nil {
		t.Fatal(err)
	}
	// Re-running must not fail (SQLite cannot replace a view in place) and
	// must leave the application's view alone.
	if err := page.CreateViews(db); err != nil {
		t.Fatalf("second CreateViews: %v", err)
	}

	count := func(name string) int64 {
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'view' AND name = ?", name).Scan(&n).Error; err != nil {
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

	// The rebuilt view still works.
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
