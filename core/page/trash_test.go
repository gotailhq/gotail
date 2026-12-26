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

	_, err := s.RestorePage(ctx, e.ID, nil, true)
	var refused *refusal.Error
	if !errors.As(err, &refused) || !slices.Equal(refused.Fields, []string{"parent"}) {
		t.Errorf("without its parent: %v", err)
	}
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

// pageOfBefore is a page from when a deleted one was only marked.
type pageOfBefore struct {
	page.BasePage `gorm:"embedded"`
	DeletedAt     gorm.DeletedAt `gorm:"index"`
}

// oldDB has a page that is only marked as deleted, and another one at its path. more is SQL.
func oldDB(t *testing.T, more ...string) *gorm.DB {
	t.Helper()
	registerTestTypes(t)
	db := testutil.NewTestDB(t)
	if err := db.AutoMigrate(&pageOfBefore{}); err != nil {
		t.Fatal(err)
	}
	run := func(statements ...string) {
		for _, sql := range statements {
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	run("DROP INDEX idx_gotail_pages_path",
		"CREATE UNIQUE INDEX idx_gotail_pages_live_path ON gotail_pages (path) WHERE deleted_at IS NULL",
		"CREATE VIEW page_section_section_page AS SELECT p.id FROM gotail_pages p JOIN (SELECT id AS base_id FROM gotail_pages) x ON x.base_id = p.id WHERE p.deleted_at IS NULL")
	for _, p := range []pageOfBefore{
		{BasePage: page.BasePage{Path: "root", Title: "Root", Slug: "root", ContentType: "root.RootPage"}},
		{BasePage: page.BasePage{Path: "root.about", Title: "Gone", Slug: "about", ContentType: "section.SectionPage"}, DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true}},
		{BasePage: page.BasePage{Path: "root.about", Title: "About", Slug: "about", ContentType: "section.SectionPage"}},
	} {
		if err := db.Table("gotail_pages").Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	run(more...)
	return db
}

func TestPagesThatWereOnlyMarkedAsDeletedGo(t *testing.T) {
	db := oldDB(t)
	for range 2 { // a restart finds nothing to do
		if err := page.Migrate(db); err != nil {
			t.Fatal(err)
		}
		if db.Migrator().HasColumn(&page.BasePage{}, "deleted_at") {
			t.Error("the column is still there")
		}
		if err := page.MigrateExtras(db); err != nil {
			t.Fatal(err)
		}
	}
	var titles []string
	if err := db.Model(&page.BasePage{}).Order("id").Pluck("title", &titles).Error; err != nil || !slices.Equal(titles, []string{"Root", "About"}) {
		t.Errorf("the pages are %q, %v", titles, err)
	}
	if err := db.Create(&page.BasePage{Path: "root.about", Title: "Twice", Slug: "about", ContentType: "section.SectionPage"}).Error; err == nil {
		t.Error("two pages have the same path")
	}
}

func TestAViewOfTheProjectKeepsTheColumnThatItNeeds(t *testing.T) {
	db := oldDB(t, "CREATE VIEW latest AS SELECT title FROM gotail_pages WHERE deleted_at IS NULL")
	if err := page.Migrate(db); err != nil {
		t.Fatal(err)
	}
	var titles []string
	if err := db.Table("latest").Pluck("title", &titles).Error; err != nil || len(titles) != 2 {
		t.Errorf("the view has %q, %v", titles, err)
	}
	if err := errors.Join(db.Exec("DROP VIEW latest").Error, page.Migrate(db)); err != nil || db.Migrator().HasColumn(&page.BasePage{}, "deleted_at") {
		t.Errorf("without the view the column stays, %v", err)
	}
}

func TestAMarkedPageThatATableOfTheProjectNeedsStopsTheStart(t *testing.T) {
	db := oldDB(t, "CREATE TABLE bookings (page_id bigint REFERENCES gotail_pages (id))", "INSERT INTO bookings SELECT id FROM gotail_pages WHERE title = 'Gone'")
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite does not look at foreign keys")
	}
	if err := page.Migrate(db); err == nil || !strings.Contains(err.Error(), "your own tables must not refer") || !strings.Contains(err.Error(), "bookings") {
		t.Errorf("the error is %v", err)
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
