package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// trashed are the pages that the admin lists in the trash bin, with how many went along.
func (e *plainEnv) trashed(want ...string) {
	e.t.Helper()
	var entries []trash.Entry
	e.must(e.db.Order("id").Find(&entries))
	var got []string
	for _, entry := range entries {
		got = append(got, fmt.Sprint(entry.Title, " ", entry.Below))
	}
	if !slices.Equal(got, want) {
		e.t.Errorf("the trash bin has %q, want %q", got, want)
	}
}

func (e *plainEnv) titles(q *gorm.DB) (titles []string) {
	e.t.Helper()
	var found []article
	e.must(q.Order("title").Find(&found))
	for _, p := range found {
		titles = append(titles, p.Title)
	}
	return titles
}

func TestTheTrashBinWithGORM(t *testing.T) {
	e := newPlain(t)
	quay, ferry := newArticle("Quay", new(time.Now())), newArticle("Ferry", nil)
	e.must(e.db.Create(&[]*article{quay, ferry}))
	e.must(e.db.Create(&redirect.Redirect{SiteID: 1, OldPath: "/pier", PageID: &quay.ID}))
	if _, err := versioning.NewStore(e.db).CreateRevision(t.Context(), quay.ContentType(), quay.ID, map[string]string{"title": "Quay"}, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	e.signals = nil

	e.must(e.db.Delete(quay))
	e.heard("deleted quay")
	e.trashed("Quay 0")
	if !quay.DeletedAt.Valid || time.Since(quay.DeletedAt.Time).Abs() > time.Minute {
		t.Errorf("GORM fills in DeletedAt, and here it is %v", quay.DeletedAt)
	}
	e.refuses(e.db.First(&article{}, quay.ID), gorm.ErrRecordNotFound.Error())
	var n int64
	if e.must(e.db.Model(&article{}).Count(&n)); n != 2 || !slices.Equal(e.titles(e.db.Limit(5)), []string{"Ferry", "Home"}) {
		t.Errorf("%d pages, and these: %q", n, e.titles(e.db.Limit(5)))
	}
	if all := e.titles(e.db.Unscoped().Limit(5)); !slices.Equal(all, []string{"Ferry", "Home", "Quay"}) {
		t.Errorf("Unscoped finds %q", all)
	}
	var got article
	e.must(e.db.Unscoped().Where("deleted_at IS NOT NULL").First(&got))
	if got.ID != quay.ID || got.Excerpt != "About Quay" || !got.Live || got.ParentID != e.home.ID || got.URL() != "" || !got.DeletedAt.Valid {
		t.Errorf("in the trash bin it is %+v at %q", got, got.URL())
	}
	e.must(e.db.Delete(&article{}, quay.ID))
	e.heard() // it is there already

	e.must(e.db.Unscoped().Model(quay).Update("deleted_at", nil))
	e.heard("published quay")
	e.trashed()
	if quay.DeletedAt.Valid || quay.URL() != "/quay" {
		t.Errorf("GORM empties DeletedAt, and here it is %v at %q", quay.DeletedAt, quay.URL())
	}
	if got := e.read(quay.ID); !got.Live || got.Excerpt != "About Quay" || got.URL() != "/quay" || got.DeletedAt.Valid {
		t.Errorf("it came back as %+v at %q", got, got.URL())
	}

	e.must(e.db.Delete(quay))
	e.heard("deleted quay")
	e.must(e.db.Unscoped().Delete(quay))
	e.heard() // the signal has come before
	e.trashed()
	for _, table := range []string{"gotail_pages WHERE id = ?", page.ExtrasTableName("tests.Article") + " WHERE base_id = ?", "gotail_revisions WHERE object_id = ?", "gotail_redirects WHERE page_id = ?"} {
		if e.must(e.db.Raw("SELECT count(*) FROM "+table, quay.ID).Scan(&n)); n != 0 {
			t.Errorf("%d rows are left of it in %s", n, table)
		}
	}
	e.must(e.db.Unscoped().Delete(ferry)) // which was not in the trash bin
	e.heard("deleted ferry")
	e.trashed()
	if e.must(e.db.Unscoped().Model(&article{}).Count(&n)); n != 1 {
		t.Errorf("%d pages are left, want the front page", n)
	}
	if home := e.read(e.home.ID); home.NumChild != 0 {
		t.Errorf("the front page counts %d pages below it", home.NumChild)
	}
}

func TestAPageComesBackWithSave(t *testing.T) {
	e := newPlain(t)
	quay, boats := newArticle("Quay", new(time.Now())), newArticle("Boats", new(time.Now()))
	e.must(e.db.Create(&[]*article{quay, boats}))
	e.must(e.db.Delete(quay))
	e.signals = nil

	var got article
	e.must(e.db.Unscoped().First(&got, quay.ID))
	got.Title = "The quay"
	e.refuses(e.db.Unscoped().Save(&got), "“The quay” is in the trash bin: set deleted_at to nil to bring it back")
	e.refuses(e.db.Save(&got), gorm.ErrRecordNotFound.Error())
	e.must(e.db.Create(&article{BasePage: page.BasePage{Title: "Another", Slug: "quay"}}))
	e.signals = nil
	got.DeletedAt = gorm.DeletedAt{}
	e.must(e.db.Unscoped().Save(&got))
	e.heard("published quay-2")
	if now := e.read(quay.ID); now.Title != "The quay" || !now.Live || now.URL() != "/quay-2" || got.URL() != "/quay-2" || now.PublishedAt.Sub(*quay.PublishedAt).Abs() > time.Millisecond {
		t.Errorf("it came back as %+v at %q, and in hand it is at %q", now, now.URL(), got.URL())
	}

	e.must(e.db.Delete(&got))
	got.DeletedAt, got.ParentID = gorm.DeletedAt{}, boats.ID
	e.must(e.db.Unscoped().Save(&got))
	if now := e.read(quay.ID); now.URL() != "/boats/quay-2" {
		t.Errorf("below another page it is at %q", now.URL())
	}
	e.trashed()

	// Its time is over by then, and nobody looks at it any more. It does not go online because of that.
	planned := newArticle("Planned", new(time.Now().Add(time.Hour)))
	e.must(e.db.Create(planned))
	e.must(e.db.Delete(planned))
	e.must(e.db.Model(&page.Schedule{}).Where("page_id = ?", planned.ID).Update("at", time.Now().UTC().Add(-time.Hour)))
	e.must(e.db.Unscoped().First(planned, planned.ID))
	planned.DeletedAt = gorm.DeletedAt{}
	e.must(e.db.Unscoped().Save(planned))
	if now := e.read(planned.ID); now.Live || now.PublishedAt != nil {
		t.Errorf("a page whose time was over went online: %+v", now)
	}
}

func TestPagesComeBackBelowOthers(t *testing.T) {
	e := newPlain(t)
	boats, news := newArticle("Boats", nil), newArticle("News", nil)
	e.must(e.db.Create(&[]*article{boats, news}))
	ferry := newArticle("Ferry", nil)
	ferry.ParentID = boats.ID
	e.must(e.db.Create(ferry))
	engine := newArticle("Engine", nil)
	engine.ParentID = ferry.ID
	e.must(e.db.Create(engine))

	e.must(e.db.Delete(&[]article{*engine, *ferry})) // in any order
	e.must(e.db.Delete(boats))
	e.trashed("Engine 0", "Ferry 0", "Boats 0")
	e.refuses(e.db.Unscoped().Model(engine).Update("deleted_at", nil), "The page above it, “Ferry”, is in the trash bin as well.")
	e.signals = nil
	if n := e.must(e.db.Unscoped().Model(&article{}).Where("deleted_at IS NOT NULL").Update("deleted_at", nil)).RowsAffected; n != 3 {
		t.Errorf("%d pages came back", n)
	}
	e.heard("saved boats", "saved ferry", "saved engine")
	if now := e.read(engine.ID); now.URL() != "/boats/ferry/engine" {
		t.Errorf("the engine is at %q", now.URL())
	}

	// A section goes as a whole in the admin, and one page of it comes back alone.
	if err := e.s.DeletePage(t.Context(), boats.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	e.trashed("Boats 2")
	e.refuses(e.db.Unscoped().Model(ferry).Update("deleted_at", nil), "The page above it, “Boats”, is in the trash bin as well.")
	e.must(e.db.Unscoped().Model(ferry).Updates(map[string]any{"deleted_at": nil, "parent_id": news.ID}))
	e.trashed("Boats 0")
	if ferry.URL() != "/news/ferry" || ferry.ParentID != news.ID || e.read(engine.ID).URL() != "/news/ferry/engine" {
		t.Errorf("it is at %q, with %q", ferry.URL(), e.read(engine.ID).URL())
	}
	e.must(e.db.Unscoped().Model(boats).Update("deleted_at", nil))
	if now := e.read(boats.ID); now.NumChild != 0 || e.read(news.ID).NumChild != 1 {
		t.Errorf("%d pages are below boats, and %d below news", now.NumChild, e.read(news.ID).NumChild)
	}

	// A page that is gone for good leaves its section in the trash bin.
	if err := e.s.DeletePage(t.Context(), news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	e.must(e.db.Unscoped().Delete(engine))
	e.trashed("News 1")
	e.must(e.db.Unscoped().Model(news).Update("deleted_at", nil))
	if e.read(ferry.ID).NumChild != 0 {
		t.Error("the ferry still counts its engine")
	}
	if err := e.s.DeletePage(t.Context(), news.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	e.must(e.db.Unscoped().Delete(news))
	e.trashed()
	if left := e.titles(e.db.Unscoped()); !slices.Equal(left, []string{"Boats", "Home"}) {
		t.Errorf("%q are left", left)
	}
}

func TestWhatUnscopedRefuses(t *testing.T) {
	e := newPlain(t)
	quay := newArticle("Quay", nil)
	e.must(e.db.Create(quay))
	e.refuses(e.db.Model(quay).Update("deleted_at", nil), "Unscoped with nil")
	e.refuses(e.db.Model(quay).Update("deleted_at", time.Now()), "call Delete")
	e.refuses(e.db.Unscoped().Model(quay).Update("deleted_at", time.Now()), "call Delete")
	e.must(e.db.Unscoped().Model(quay).Update("title", "The quay")) // it is not in the trash bin
	e.must(e.db.Unscoped().Model(quay).Update("deleted_at", nil))
	e.must(e.db.Delete(quay))
	e.refuses(e.db.Unscoped().Model(quay).Update("title", "Old quay"), "is in the trash bin")
	e.must(e.db.Unscoped().Model(quay).Updates(map[string]any{"DeletedAt": gorm.DeletedAt{}, "title": "New quay"}))
	if got := e.read(quay.ID); got.Title != "New quay" || quay.Title != "New quay" {
		t.Errorf("it is %q, and in hand %q", got.Title, quay.Title)
	}
	e.must(e.db.Unscoped().Create(newArticle("Pier", nil)))
	if got := e.titles(e.db.Where("parent_id = ?", e.home.ID)); !slices.Equal(got, []string{"New quay", "Pier"}) {
		t.Errorf("Create with Unscoped: %q", got)
	}
}

func TestTheTrashBinInATransaction(t *testing.T) {
	e := newPlain(t)
	quay := newArticle("Quay", new(time.Now()))
	e.must(e.db.Create(quay))
	e.signals = nil
	fails := errors.New("changed my mind")
	if err := e.db.Transaction(func(tx *gorm.DB) error { return errors.Join(tx.Delete(&article{}, quay.ID).Error, fails) }); !errors.Is(err, fails) {
		t.Fatal(err)
	}
	e.trashed()
	e.read(quay.ID)
	e.signals = nil
	if err := e.db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Delete(quay).Error, tx.Unscoped().Model(quay).Update("deleted_at", nil).Error, tx.First(&article{}, quay.ID).Error)
	}); err != nil {
		t.Fatal(err)
	}
	e.trashed()
}

// More than one statement can hold, so they go in portions.
func TestManyPagesGoAndComeBack(t *testing.T) {
	e := newPlain(t)
	var list []*article
	for i := range 1100 {
		list = append(list, newArticle(fmt.Sprintf("Page %04d", i), nil))
	}
	e.must(e.db.Create(&list))
	e.signals = nil
	if n := e.must(e.db.Where("title LIKE 'Page%'").Delete(&article{})).RowsAffected; n != 1100 || len(e.signals) != 1100 {
		t.Errorf("%d pages were deleted, with %d signals", n, len(e.signals))
	}
	var n int64
	if e.must(e.db.Model(&trash.Entry{}).Count(&n)); n != 1100 || e.read(e.home.ID).NumChild != 0 {
		t.Errorf("%d are in the trash bin, and %d below the front page", n, e.read(e.home.ID).NumChild)
	}
	if n := e.must(e.db.Unscoped().Model(&article{}).Where("deleted_at IS NOT NULL").Update("deleted_at", nil)).RowsAffected; n != 1100 {
		t.Errorf("%d pages came back", n)
	}
	e.trashed()
	if home, last := e.read(e.home.ID), e.read(list[1099].ID); home.NumChild != 1100 || last.URL() != "/page-1099" || last.SortOrder != list[1099].SortOrder {
		t.Errorf("%d are below the front page, and the last one is %+v", home.NumChild, last)
	}
	e.must(e.db.Where("title < ?", "Page 0600").Where("title LIKE 'Page%'").Delete(&article{}))
	e.must(e.db.Unscoped().Where("title LIKE 'Page%'").Delete(&article{})) // whether they are in the trash bin or not
	e.trashed()
	if e.must(e.db.Unscoped().Model(&page.BasePage{}).Count(&n)); n != 2 || e.read(e.home.ID).NumChild != 0 {
		t.Errorf("%d pages are left, and %d below the front page", n, e.read(e.home.ID).NumChild)
	}
}

// The button in the admin and the daily job take many at once. The signals have come when the pages went into the trash bin.
func TestManyPagesLeaveTheTrashBinAtOnce(t *testing.T) {
	e := newPlain(t)
	var list []*article
	for i := range 250 {
		list = append(list, newArticle(fmt.Sprint("Page ", i), nil))
	}
	e.must(e.db.Create(&list))
	boats, ferry := newArticle("Boats", nil), newArticle("Ferry", nil)
	e.must(e.db.Create(boats))
	ferry.ParentID = boats.ID
	e.must(e.db.Create(ferry))
	e.must(e.db.Delete(&list))
	if err := e.s.DeletePage(t.Context(), boats.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	about := map[string]string{ // the columns with the page, and a row for each page
		page.ExtrasTableName("tests.Article") + ".base_id": "",
		"gotail_page_drafts.page_id":                       "(slug, data, page_id) SELECT slug, '{}'",
		"gotail_page_reviews.page_id":                      "(status, submitted_by, submitted_at, page_id) SELECT 'approved', 1, '2026-05-01'",
		"gotail_page_schedules.page_id":                    "(at, set_by, set_at, failure, page_id) SELECT '2126-05-01', 1, '2026-05-01', ''",
		"gotail_page_previews.page_id":                     "(token, account_id, data, changed_at, page_id) SELECT 'token ' || id, 1, '{}', '2026-05-01'",
		"gotail_redirects.page_id":                         "(site_id, old_path, page_id) SELECT 1, '/old/' || id",
		"gotail_revisions.object_id":                       "(content_type, data, created_by, created_at, object_id) SELECT content_type, '{}', 1, '2026-05-01'",
	}
	for column, row := range about {
		if table, _, _ := strings.Cut(column, "."); row != "" {
			e.must(e.db.Exec("INSERT INTO " + table + " " + row + ", id FROM gotail_pages"))
		}
	}
	e.signals = nil

	statements := 0
	count := func(*gorm.DB) { statements++ }
	on := e.db.Callback()
	if err := errors.Join(on.Query().After("*").Register("test:count", count), on.Update().After("*").Register("test:count", count), on.Delete().After("*").Register("test:count", count)); err != nil {
		t.Fatal(err)
	}
	if n, err := emptyTrash(t.Context(), e.s, func(q *gorm.DB) *gorm.DB { return q }); err != nil || n != 251 || statements > 60 {
		t.Errorf("%d things are gone with %d statements, %v", n, statements, err)
	}
	e.heard()
	e.trashed()
	if left := e.titles(e.db.Unscoped()); !slices.Equal(left, []string{"Home"}) {
		t.Errorf("%q are left", left)
	}
	for column := range about {
		table, _, _ := strings.Cut(column, ".")
		var all, lost int64
		e.must(e.db.Raw("SELECT count(*) FROM " + table).Scan(&all))
		if e.must(e.db.Raw("SELECT count(*) FROM " + table + " WHERE " + column + " NOT IN (SELECT id FROM gotail_pages)").Scan(&lost)); all == 0 || lost > 0 {
			t.Errorf("%s has %d rows, and %d of them are about pages that are gone", table, all, lost)
		}
	}
}

// A table of the project refers to one of the pages, and does not let it go.
func TestAPageThatStaysInTheTrashBinKeepsNoOtherThere(t *testing.T) {
	e := newPlain(t)
	testutil.KeepForeignKeys(t, e.db)
	list := []*article{newArticle("Quay", nil), newArticle("Ferry", new(time.Now())), newArticle("Mole", nil)}
	e.must(e.db.Create(&list))
	ferry := list[1]
	ferry.Title = "The new ferry"
	if err := e.s.SavePage(t.Context(), ferry); err != nil {
		t.Fatal(err)
	}
	e.must(e.db.Exec("CREATE TABLE tickets (page_id bigint REFERENCES gotail_pages (id))"))
	e.must(e.db.Exec("INSERT INTO tickets VALUES (?)", ferry.ID))
	e.must(e.db.Delete(&list))
	n, err := emptyTrash(t.Context(), e.s, func(q *gorm.DB) *gorm.DB { return q })
	if n != 2 || err == nil || !strings.HasPrefix(err.Error(), "“Ferry” stays in the trash bin: ") || strings.Contains(err.Error(), "Quay") || strings.Contains(err.Error(), "Mole") {
		t.Errorf("%d are gone, %v", n, err)
	}
	e.trashed("Ferry 0")
	e.must(e.db.Unscoped().Model(ferry).Update("deleted_at", nil))
	draft, err := e.s.GetDraft(t.Context(), ferry.ID)
	if now := e.read(ferry.ID); err != nil || !now.Live || now.Excerpt != "About Ferry" || draft.GetBasePage().Title != "The new ferry" {
		t.Errorf("it came back as %+v with the draft %+v, %v", now, draft, err)
	}
}

type plainPage struct{ page.BasePage }

func (plainPage) ContentType() string  { return "tests.Plain" }
func (plainPage) TemplatePath() string { return "" }

type visit struct {
	ID        uint
	ArticleID uint
	Article   *article `gorm:"foreignKey:ArticleID;constraint:false"`
	PlainID   uint
	Plain     *plainPage `gorm:"foreignKey:PlainID;constraint:false"`
}

func TestWhatRefersToAPageInTheTrashBin(t *testing.T) {
	e := newPlain(t)
	page.RegisterPageType(&plainPage{})
	quay, about := newArticle("Quay", nil), &plainPage{page.BasePage{Title: "About"}}
	e.must(e.db.Create(quay))
	e.must(e.db.Create(about))
	if err := e.db.AutoMigrate(&visit{}); err != nil {
		t.Fatal(err)
	}
	e.must(e.db.Create(&visit{ArticleID: quay.ID, PlainID: about.ID}))
	e.must(e.db.Delete(quay))
	e.must(e.db.Delete(about))
	var got visit
	if e.must(e.db.Preload("Article").Preload("Plain").First(&got)); got.Article != nil || got.Plain != nil {
		t.Errorf("Preload finds what was deleted: %+v, %+v", got.Article, got.Plain)
	}
	if e.must(e.db.Unscoped().Preload("Article").Preload("Plain").First(&got)); got.Article == nil || got.Article.Excerpt != "About Quay" || got.Plain == nil {
		t.Errorf("Unscoped does not reach what Preload reads: %+v, %+v", got.Article, got.Plain)
	}
	var plain []plainPage
	if e.must(e.db.Order("id").Limit(3).Find(&plain)); len(plain) != 0 {
		t.Errorf("a type without own fields still has %d pages", len(plain))
	}
	e.must(e.db.Unscoped().Model(about).Update("deleted_at", nil))
	if e.must(e.db.Order("id").Limit(3).Find(&plain)); len(plain) != 1 || plain[0].URL() != "/about" {
		t.Errorf("it came back as %+v", plain)
	}
}

// A signal can tell whether a page can still come back.
func TestASignalKnowsWhetherAPageIsInTheTrashBin(t *testing.T) {
	e := newPlain(t)
	var kept []bool
	hooks.AfterDelete(func(_ context.Context, p *article) error { kept = append(kept, p.DeletedAt.Valid); return nil })
	for range 2 {
		list := []*article{newArticle("One", nil), newArticle("Two", nil), newArticle("Three", nil)}
		e.must(e.db.Create(&list))
		e.must(e.db.Delete(list[0]))
		e.must(e.db.Delete(list[1:]))
		trash.UseDefault(false)
	}
	trash.UseDefault(true)
	if want := []bool{true, true, true, false, false, false}; !slices.Equal(kept, want) {
		t.Errorf("DeletedAt was set: %v, want %v", kept, want)
	}
}

// Nobody can see in the page tree who has the number.
func TestAValueOfAPageInTheTrashBinStaysTaken(t *testing.T) {
	s, root := newTestStore(t)
	ctx := t.Context()
	page.RegisterPageType(&numberedPage{})
	if err := page.MigrateExtras(s.DB()); err != nil {
		t.Fatal(err)
	}
	create := func(title, number string) (*numberedPage, error) {
		p := &numberedPage{Number: &number, BasePage: page.BasePage{Title: title, Slug: strings.ToLower(title)}}
		return p, s.CreatePage(ctx, root, p)
	}
	knife, err := create("Knife", "SKU-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := create("Bread", "SKU-1"); err == nil || err.Error() != "Number is already taken by another page." {
		t.Errorf("while it is there: %v", err)
	}
	e := deletePage(t, s, knife)
	if _, err := create("Bread", "SKU-1"); err == nil || err.Error() != "Number is already taken by “Knife”, which is in the trash bin." {
		t.Errorf("while it is in the trash bin: %v", err)
	}
	if _, err := s.DeleteTrashed(ctx, []uint{e.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := create("Bread", "SKU-1"); err != nil {
		t.Errorf("when it is gone: %v", err)
	}
}

// A signal gets a BasePage, and so does whoever asks for the pages below another one. What belongs to such a page is found by its type.
func TestABasePageIsChangedAsAWhole(t *testing.T) {
	e := newPlain(t)
	defer hooks.Reset()
	quay, pier, mole := newArticle("Quay", new(time.Now())), newArticle("Pier", new(time.Now())), newArticle("Mole", nil)
	e.must(e.db.Create(&[]*article{quay, pier, mole}))
	box := newArticle("Box", nil)
	box.ParentID = pier.ID
	e.must(e.db.Create(box))
	read := func(id uint) *article {
		t.Helper()
		var p article
		e.must(e.db.Unscoped().First(&p, id))
		return &p
	}
	e.refuses(e.db.Create(&page.BasePage{Title: "Nothing", ParentID: e.home.ID}), "needs the type of a new page")
	e.refuses(e.db.Model(quay.GetBasePage()).Update("live", false), "GoTail sets \"live\" itself")

	var seen []string
	hooks.AfterUnpublish(func(_ context.Context, p *article) error { seen = append(seen, p.Title+": "+p.Excerpt); return nil })
	var base page.BasePage
	e.must(e.db.First(&base, quay.ID))
	e.must(e.db.Model(&base).Update("published_at", nil))
	if now := read(quay.ID); now.Live || base.Live || !slices.Equal(seen, []string{"Quay: About Quay"}) {
		t.Errorf("taken offline: %v, the signals got %q", now.Live, seen)
	}
	base.Title, base.Slug, base.ParentID = "Old quay", "old-quay", mole.ID
	e.must(e.db.Save(&base))
	if now := read(quay.ID); now.Title != "Old quay" || now.Path != read(mole.ID).Path+".old-quay" || base.Path != now.Path || now.Excerpt != "About Quay" {
		t.Errorf("saved: %q at %s, and the page in hand is at %s", now.Title, now.Path, base.Path)
	}

	e.refuses(e.db.Save(&page.BasePage{ID: 999, Title: "Gone"}), gorm.ErrRecordNotFound.Error())
	e.refuses(e.db.Delete(&page.BasePage{}, pier.ID), "“Pier” has pages below it.")
	e.must(e.db.Delete(&page.BasePage{}, quay.ID))
	e.must(e.db.Select("Children").Delete(pier.GetBasePage()))
	e.trashed("Old quay 0", "Pier 1")
	if !pier.DeletedAt.Valid || !read(box.ID).DeletedAt.Valid {
		t.Errorf("the page in hand was deleted at %v, and the one below it at %v", pier.DeletedAt, read(box.ID).DeletedAt)
	}
	e.must(e.db.Unscoped().Model(pier.GetBasePage()).Update("deleted_at", nil))
	if now := read(box.ID); now.DeletedAt.Valid || pier.DeletedAt.Valid || now.Path != read(pier.ID).Path+".box" {
		t.Errorf("brought back: %+v below %+v", now.BasePage, pier.BasePage)
	}
	e.must(e.db.Unscoped().Delete(&page.BasePage{}, quay.ID))
	var left int64
	e.must(e.db.Unscoped().Model(&page.BasePage{}).Where("id = ?", quay.ID).Count(&left))
	if e.trashed(); left != 0 {
		t.Error("it is not gone for good")
	}
}

func TestDeletingPagesWithThoseBelowThem(t *testing.T) {
	for name, isForGood := range map[string]bool{"into the trash bin": false, "for good": true} {
		t.Run(name, func(t *testing.T) {
			e := newPlain(t)
			below := func(parent uint, title string) *article {
				p := newArticle(title, new(time.Now()))
				p.ParentID = parent
				e.must(e.db.Create(p))
				return p
			}
			news, other := below(e.home.ID, "News"), below(e.home.ID, "Newsroom")
			ferry := below(news.ID, "Ferry")
			timetable := below(ferry.ID, "Timetable")
			offline := newArticle("Offline", nil)
			offline.ParentID = news.ID
			e.must(e.db.Create(offline))

			titles := func(q *gorm.DB) (all []string) {
				t.Helper()
				e.must(q.Order("title").Pluck("title", &all))
				return all
			}
			if got := titles(e.db.Model(&article{}).Scopes(news.Below)); !slices.Equal(got, []string{"Ferry", "Offline", "Timetable"}) {
				t.Errorf("below the news are %q", got)
			}
			if got := titles(e.db.Model(&page.BasePage{}).Scopes(news.Below).Where("live")); !slices.Equal(got, []string{"Ferry", "Timetable"}) {
				t.Errorf("online below the news are %q", got)
			}
			if got := titles(e.db.Model(&page.BasePage{}).Scopes(timetable.Below)); len(got) != 0 {
				t.Errorf("below the timetable are %q", got)
			}
			if got := titles(e.db.Model(&page.BasePage{}).Scopes((&article{}).Below)); len(got) != 0 {
				t.Errorf("below a page that is not stored are %q", got)
			}

			db := e.db
			if isForGood {
				db = db.Unscoped().Session(&gorm.Session{})
			}
			e.refuses(db.Delete(news), "has pages below it")
			done := db.Select("Children").Where("title IN ?", []string{"News", "Ferry"}).Delete(&article{})
			if e.must(done); done.RowsAffected != 2 {
				t.Errorf("%d rows", done.RowsAffected)
			}
			if got := titles(e.db.Model(&article{}).Scopes(e.home.Below)); !slices.Equal(got, []string{other.Title}) {
				t.Errorf("%q are left", got)
			}
			if isForGood {
				e.trashed()
			} else {
				e.trashed("News 3")
			}
		})
	}
}
