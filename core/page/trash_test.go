package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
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
	defer hooks.Reset()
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
	if err := db.Exec("INSERT INTO gotail_redirects (site_id, old_path, page_id) VALUES (1, '/old', ?)", post.ID).Error; err != nil { // there is no site
		t.Fatal(err)
	}
	before := everything(t, db)
	isThere := func() string {
		t.Helper()
		var bases []page.BasePage
		var posts []BlogPostPage
		all, total, err := s.PageList(ctx, page.PageQuery{})
		waiting, _, err2 := s.ReviewsFor(ctx, 4)
		below, err3 := s.GetDescendants(ctx, root)
		if err := errors.Join(err, err2, err3, db.Find(&bases).Error, db.Find(&posts).Error); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(len(all), total, len(below), len(bases), len(posts), len(waiting))
	}
	if was := isThere(); was != "4 4 4 5 1 1" {
		t.Errorf("before that there were %s", was)
	}

	e := deletePage(t, s, news)
	if e.Kind != trash.Page || e.ObjectID != news.ID || e.Title != "news" || e.Below != 1 || e.ParentID != root.ID || !e.Live {
		t.Errorf("the trash has %+v", e)
	}
	if left := isThere(); left != "2 2 2 3 0 0" {
		t.Errorf("this is left of a deleted section: %s", left)
	}
	for _, path := range []page.Path{"root.news", "root.news.ferry", "root.news.new-ferry"} {
		if _, err := s.GetPageByPath(ctx, path); !errors.Is(err, page.ErrNotFound) {
			t.Errorf("%s: %v", path, err)
		}
	}

	hooks.AfterPublish(func(_ context.Context, p *page.BasePage) error {
		if p.LastPublishedAt.Equal(*p.FirstPublishedAt) {
			t.Errorf("%s looks as if it went online for the first time", p.Title)
		}
		return nil
	})
	back, err := s.RestorePage(ctx, e.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if back.Page.ID != news.ID || !back.Page.Live || back.IsRenamed || back.Drafts != nil {
		t.Errorf("what came back is %+v", back)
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
		fmt.Sprintf(`INSERT INTO gotail_pages (path, depth, parent_id, title, slug, content_type)
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
			SELECT '%s.p' || i, 2, %d, 'Post ' || i, 'p' || i, 'blog.BlogPostPage' FROM n`, n, below.Path, below.ID),
		"INSERT INTO blog_blog_post_page (base_id, date, excerpt, author_id) SELECT id, '2026-05-01', 'Text of ' || slug, id" + posts,
		`INSERT INTO gotail_page_drafts (page_id, slug, data, updated_at) SELECT id, slug, '{"Title":"Draft of ' || slug || '"}', '2026-05-01'` + posts,
		"INSERT INTO gotail_redirects (site_id, old_path, page_id) SELECT 1, '/old/' || slug, id" + posts,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestASectionWithManyPagesGoesAndComesBack(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	news := mustCreate(t, s, root, "news")
	manyPosts(t, db, news.GetBasePage(), 450)
	before := everything(t, db)
	statements := 0
	count := func(*gorm.DB) { statements++ }
	if err := errors.Join(db.Callback().Query().After("*").Register("test:count", count), db.Callback().Update().After("*").Register("test:count", count),
		db.Callback().Delete().After("*").Register("test:count", count), db.Callback().Create().After("*").Register("test:count", count)); err != nil {
		t.Fatal(err)
	}
	e := deletePage(t, s, news)
	if e.Below != 450 || statements > 30 {
		t.Errorf("%d pages went along, with %d statements", e.Below, statements)
	}
	heard := map[string]int{}
	hooks.AfterSave(func(_ context.Context, p *BlogPostPage) error { heard[p.Excerpt]++; return nil })
	if statements = 0; true {
		if _, err := s.RestorePage(ctx, e.ID, nil, true); err != nil || statements > 40 {
			t.Fatalf("restoring took %d statements, %v", statements, err)
		}
	}
	if after := everything(t, db); after != before {
		t.Errorf("the tables were\n%.600s\nand are\n%.600s", before, after)
	}
	if len(heard) != 450 || heard["Text of p450"] != 1 {
		t.Errorf("AfterSave has heard of %d posts", len(heard))
	}

	other := mustCreate(t, s, root, "other")
	if err := errors.Join(s.DeletePage(ctx, news.GetBasePage(), true), s.DeletePage(ctx, other.GetBasePage(), true)); err != nil {
		t.Fatal(err)
	}
	deleteFor := func(title string, left int64) {
		t.Helper()
		n, err := emptyTrash(ctx, s, func(q *gorm.DB) *gorm.DB { return q.Where("title = ?", title) })
		if err != nil || n != 1 {
			t.Errorf("deleting %s for good: %d, %v", title, n, err)
		}
		var rows int64
		if err := db.Unscoped().Model(&page.BasePage{}).Count(&rows).Error; err != nil || rows != left {
			t.Errorf("%d pages are left without %s, want %d, %v", rows, title, left, err)
		}
	}
	deleteFor("other", 452)
	deleteFor("news", 1)
	if left := everything(t, db); strings.Contains(left, "p450") || strings.Contains(left, "news") {
		t.Errorf("this is left of what was deleted for good:\n%.600s", left)
	}
}

func emptyTrash(ctx context.Context, s *page.Store, which func(q *gorm.DB) *gorm.DB) (int64, error) {
	return trash.Empty(ctx, s.DB(), which, func(ctx context.Context, _ string, ids []uint) (int64, error) { return s.DeleteTrashed(ctx, ids) })
}

// What a project has about a page stays as it is, and the rules of its tables count when the page is gone for good.
func TestTheRowsOfAProjectStay(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	testutil.KeepForeignKeys(t, db)
	news := mustCreate(t, s, root, "news")
	post := &BlogPostPage{BasePage: page.BasePage{Title: "The ferry", Slug: "ferry"}, Date: time.Now()}
	if err := s.CreatePage(ctx, news.GetBasePage(), post); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE comments (id integer PRIMARY KEY, page_id bigint REFERENCES gotail_pages (id) ON DELETE CASCADE, answers integer REFERENCES comments (id) ON DELETE CASCADE)",
		"INSERT INTO comments (id, page_id, answers) VALUES (1, POST, NULL), (2, POST, 1)",
		"CREATE TABLE featured (id integer PRIMARY KEY, post_id bigint REFERENCES blog_blog_post_page (base_id) ON DELETE SET NULL)", "INSERT INTO featured (id, post_id) VALUES (1, POST)",
		"CREATE TABLE orders (id integer PRIMARY KEY, page_id bigint REFERENCES gotail_pages (id))", "INSERT INTO orders (id, page_id) VALUES (1, POST)",
	} {
		if err := db.Exec(strings.ReplaceAll(sql, "POST", fmt.Sprint(post.ID))).Error; err != nil {
			t.Fatal(sql, err)
		}
	}
	rows := func() (got string) {
		t.Helper()
		if err := db.Raw("SELECT (SELECT count(*) FROM comments) || ' ' || (SELECT count(post_id) FROM featured) || ' ' || (SELECT count(*) FROM orders)").Scan(&got).Error; err != nil {
			t.Fatal(err)
		}
		return got
	}
	e := deletePage(t, s, news)
	if got := rows(); got != "2 1 1" {
		t.Errorf("while the page is in the trash bin there are %s rows", got)
	}
	empty := func() (int64, error) {
		return emptyTrash(ctx, s, func(q *gorm.DB) *gorm.DB { return q })
	}
	if n, err := empty(); n != 0 || err == nil || !strings.Contains(err.Error(), "“news” stays in the trash bin") {
		t.Errorf("a page that somebody has ordered is gone: %d, %v", n, err)
	}
	if got := rows(); got != "2 1 1" || onlyTrashed(t, db).ID != e.ID {
		t.Errorf("after that there are %s rows", got)
	}
	if err := db.Exec("DELETE FROM orders").Error; err != nil {
		t.Fatal(err)
	}
	if n, err := empty(); n != 1 || err != nil || rows() != "0 0 0" {
		t.Errorf("%d page is gone (%v), and there are %s rows", n, err, rows())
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
	if err := s.DB().Unscoped().Delete(news).Error; err != nil {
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

// Who empties the trash bin gets what is still in there, and what somebody else restores meanwhile stays.
func TestSomebodyRestoresPagesWhileOthersEmptyTheTrashBin(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	var pages []*SectionPage
	for i := range 240 {
		p := newSection(fmt.Sprint("p", i))
		p.ParentID = root.ID
		pages = append(pages, p)
	}
	var entries []uint
	if err := errors.Join(db.Create(&pages).Error, db.Delete(&pages).Error, db.Model(&trash.Entry{}).Order("id").Pluck("id", &entries).Error); err != nil {
		t.Fatal(err)
	}
	var restored, deleted atomic.Int64
	var people sync.WaitGroup
	for i := range 3 {
		people.Go(func() {
			n, err := emptyTrash(ctx, s, func(q *gorm.DB) *gorm.DB { return q })
			if deleted.Add(n); err != nil {
				t.Errorf("emptying: %v", err)
			}
		})
		people.Go(func() {
			for at := len(entries) - 1 - i; at >= 0; at -= 3 {
				if _, err := s.RestorePage(ctx, entries[at], nil, true); err == nil {
					restored.Add(1)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Errorf("restoring: %v", err)
				}
			}
		})
	}
	people.Wait()
	var there, all, own, trashed int64
	err := errors.Join(db.Model(&page.BasePage{}).Where("id <> ?", root.ID).Count(&there).Error, db.Unscoped().Model(&page.BasePage{}).Where("id <> ?", root.ID).Count(&all).Error,
		db.Table("section_section_page").Count(&own).Error, db.Model(&trash.Entry{}).Count(&trashed).Error)
	top, errTop := s.GetPage(ctx, root.ID)
	if err := errors.Join(err, errTop); err != nil {
		t.Fatal(err)
	}
	if n := restored.Load(); n+deleted.Load() != 240 || there != n || all != n || own != n || int64(top.NumChild) != n || trashed != 0 {
		t.Errorf("%d are restored and %d gone. There are %d pages of %d with %d rows of their own, the top counts %d, and %d are in the trash bin",
			n, deleted.Load(), there, all, own, top.NumChild, trashed)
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
