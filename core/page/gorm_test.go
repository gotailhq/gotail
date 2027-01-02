package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/versioning"
	"gotail.org/internal/plain"
	"gotail.org/internal/trash"
	"gotail.org/internal/txctx"
)

type article struct {
	page.BasePage `gorm:"embedded"`
	Excerpt       string `json:"excerpt"`
}

func (article) ContentType() string          { return "tests.Article" }
func (article) TemplatePath() string         { return "" }
func (article) AllowedParentTypes() []string { return nil }
func (article) AllowedChildTypes() []string  { return nil }

// plainEnv is a database with a site, and the signals that come, in their order.
type plainEnv struct {
	t       *testing.T
	s       *page.Store
	db      *gorm.DB
	home    *page.BasePage
	signals []string
}

func newPlain(t *testing.T) *plainEnv {
	t.Helper()
	s, root := newTestStore(t)
	page.RegisterPageType(&article{})
	if err := errors.Join(page.MigrateExtras(s.DB()), page.ReadTypes(s.DB())); err != nil {
		t.Fatal(err)
	}
	home := newArticle("Home", nil)
	home.Slug = "home"
	ctx := context.Background()
	if err := errors.Join(s.CreatePage(ctx, root, home), s.Publish(ctx, home), s.EnsureDefaultSite(ctx, "localhost", home.GetBasePage().ID)); err != nil {
		t.Fatal(err)
	}
	e := &plainEnv{t: t, s: s, db: s.DB(), home: home.GetBasePage()}
	page.UseDefaultStore(s)
	t.Cleanup(func() { hooks.Reset(); page.UseDefaultStore(nil) })
	hear := func(event string) func(ctx context.Context, p *page.BasePage) error {
		return func(ctx context.Context, p *page.BasePage) error {
			// What a signal tells of is there, for whoever asks with ctx.
			var n int64
			if err := txctx.From(ctx, e.db).Model(&page.BasePage{}).Where("id = ? AND title = ?", p.ID, p.Title).Count(&n).Error; err != nil || n == 0 && event != "deleted" {
				event += " too early"
			}
			e.signals = append(e.signals, event+" "+p.Slug)
			return nil
		}
	}
	hooks.AfterSave(hear("saved"))
	hooks.AfterPublish(hear("published"))
	hooks.AfterUpdate(hear("updated"))
	hooks.AfterUnpublish(hear("unpublished"))
	hooks.AfterDelete(hear("deleted"))
	hooks.AfterMove(func(_ context.Context, p *page.BasePage, from, to string) error {
		e.signals = append(e.signals, "moved "+from+" "+to)
		return nil
	})
	return e
}

func (e *plainEnv) heard(want ...string) {
	e.t.Helper()
	if !slices.Equal(e.signals, want) {
		e.t.Errorf("the signals are %q, want %q", e.signals, want)
	}
	e.signals = nil
}

func (e *plainEnv) must(r *gorm.DB) *gorm.DB {
	e.t.Helper()
	if r.Error != nil {
		e.t.Fatal(r.Error)
	}
	return r
}

func (e *plainEnv) refuses(r *gorm.DB, want string) {
	e.t.Helper()
	if r.Error == nil || !strings.Contains(r.Error.Error(), want) {
		e.t.Errorf("the error is %v, want one with %q", r.Error, want)
	}
}

func (e *plainEnv) read(id uint) *article {
	e.t.Helper()
	var p article
	e.must(e.db.First(&p, id))
	return &p
}

func newArticle(title string, at *time.Time) *article {
	return &article{BasePage: page.BasePage{Title: title, PublishedAt: at}, Excerpt: "About " + title}
}

func TestCreateWithGORM(t *testing.T) {
	e := newPlain(t)
	p := newArticle("Stürm & Drang", new(time.Now()))
	e.must(e.db.Create(p))
	e.heard("published sturm-drang")
	if got := e.read(p.ID); !got.Live || got.PublishedAt == nil || got.ParentID != e.home.ID || got.Excerpt != "About Stürm & Drang" || got.URL() != "/sturm-drang" || p.URL() != "/sturm-drang" {
		t.Errorf("it is %+v at %q", got, p.URL())
	}
	below := newArticle("Below", nil)
	below.ParentID = p.ID
	e.must(e.db.Create(below))
	e.heard("saved below")
	if got := e.read(below.ID); got.Live || got.PublishedAt != nil || got.URL() != "/sturm-drang/below" {
		t.Errorf("the draft is %+v", got)
	}
	tomorrow := time.Now().Add(24 * time.Hour)
	planned := newArticle("Planned", &tomorrow)
	e.must(e.db.Create(planned))
	due, err := e.s.NextSchedules(t.Context(), 5)
	if got := e.read(planned.ID); err != nil || got.Live || got.PublishedAt.Sub(tomorrow).Abs() > time.Second || len(due) != 1 || due[0].PageID != planned.ID {
		t.Errorf("the planned page is %+v, and its schedule %+v, %v", got, due, err)
	}
	old := time.Date(2020, 5, 1, 8, 0, 0, 0, time.UTC)
	imported := newArticle("Imported", &old)
	e.must(e.db.Create(imported))
	if got := e.read(imported.ID); !got.Live || !got.PublishedAt.Equal(old) {
		t.Errorf("an imported page is online since %v, want %v", got.PublishedAt, old)
	}
	list := []*article{newArticle("One", new(time.Now())), newArticle("Two", nil)}
	if n := e.must(e.db.Create(&list)).RowsAffected; n != 2 || list[0].ID == 0 || list[1].ID == list[0].ID || !e.read(list[0].ID).Live || e.read(list[1].ID).Live {
		t.Errorf("a list: %d, %+v", n, list)
	}

	e.signals = nil
	again := newArticle("Below", nil)
	again.ParentID = p.ID
	e.refuses(e.db.Create(again), `Another page here already uses the "below" slug.`)
	if again.ID != 0 {
		t.Errorf("a page that is not there has the ID %d", again.ID)
	}
	e.refuses(e.db.Create(&article{BasePage: page.BasePage{ID: p.ID, Title: "Other"}}), "")
	if got := e.read(p.ID); got.Title != "Stürm & Drang" {
		t.Errorf("Create has changed a page to %q", got.Title)
	}
	e.refuses(e.db.Create(&article{BasePage: page.BasePage{Title: "Live", Live: true}}), "PublishedAt puts it online")
	e.refuses(e.db.Create(&article{BasePage: page.BasePage{Title: "Lost", ParentID: 4711}}), "there is no page 4711")
	e.refuses(e.db.Create(newArticle("", nil)), "A title is required")
	e.heard()
	if n := int64(0); e.must(e.db.Model(&article{}).Count(&n)).Error != nil || n != 7 {
		t.Errorf("there are %d pages, want 7", n)
	}
}

func TestSaveWithGORM(t *testing.T) {
	e := newPlain(t)
	e.must(e.db.Create(newArticle("Harbour", nil)))
	e.signals = nil
	var p article
	step := func(what string, live bool, signals ...string) {
		t.Helper()
		e.must(e.db.Save(&p))
		e.heard(signals...)
		got := e.read(p.ID)
		if got.Live != live || p.Live != live || (got.PublishedAt == nil) != (p.PublishedAt == nil) || got.Excerpt != p.Excerpt || got.Title != p.Title {
			t.Errorf("%s: it is %+v, and in hand %+v", what, got, p)
		}
	}
	e.must(e.db.First(&p, "title = ?", "Harbour"))
	p.Excerpt = "Boats"
	step("a draft", false, "saved harbour")
	p.PublishedAt = new(time.Now())
	step("online", true, "published harbour")
	p.Excerpt = "Ships"
	step("changed", true, "updated harbour")
	old := time.Date(2020, 5, 1, 8, 0, 0, 0, time.UTC)
	p.PublishedAt = &old
	step("with another date", true, "updated harbour")
	if got := e.read(p.ID); !got.PublishedAt.Equal(old) {
		t.Errorf("it is online since %v", got.PublishedAt)
	}
	p.Slug = "port"
	step("with another address", true, "moved /harbour /port", "updated port")
	p.PublishedAt = nil
	step("offline", false, "unpublished port")
	p.PublishedAt = new(time.Now().Add(time.Hour))
	step("planned", false, "saved port")
	p.Excerpt = "Ships and boats"
	step("changed while it is planned", false, "saved port")
	if due, err := e.s.NextSchedules(t.Context(), 5); err != nil || len(due) != 1 {
		t.Errorf("the plan is gone: %v, %v", due, err)
	}
	p.PublishedAt = nil
	step("not planned any more", false, "saved port")
	if due, err := e.s.NextSchedules(t.Context(), 5); err != nil || len(due) != 0 {
		t.Errorf("the plan is still there: %v, %v", due, err)
	}
	p.Live = true
	e.refuses(e.db.Save(&p), "PublishedAt puts it online")
	p.Live, p.PublishedAt = false, new(time.Now())
	step("online again", true, "published port")
	p.Live = false
	e.refuses(e.db.Save(&p), "takes it offline when it is nil")
	p.Live = true
	p.Title = " "
	e.refuses(e.db.Save(&p), "A title is required")
	e.heard()

	// After an error the page in hand still has what it was meant to get.
	draft := newArticle("Other", nil)
	e.must(e.db.Create(draft))
	draft.Slug, draft.PublishedAt = p.Slug, new(time.Now())
	e.refuses(e.db.Save(draft), `Another page here already uses the "port" slug.`)
	draft.Slug = "free"
	e.must(e.db.Save(draft))
	if !draft.Live || !e.read(draft.ID).Live || draft.URL() != "/free" {
		t.Errorf("the second try leaves it as %+v", draft)
	}
}

// An editor may do something between the moment when code reads a page and the one when it saves it.
func TestSaveKeepsWhatAnEditorHasDoneSince(t *testing.T) {
	e := newPlain(t)
	ctx := t.Context()
	news, archive := newArticle("News", new(time.Now())), newArticle("Archive", new(time.Now()))
	e.must(e.db.Create([]*article{news, archive}))
	for what, tc := range map[string]struct {
		at     *time.Time
		editor func(p *article) error
		live   bool
		url    string
	}{
		"taken offline": {new(time.Now()), func(p *article) error { return e.s.Unpublish(ctx, p) }, false, "/news/page"},
		"put online":    {nil, func(p *article) error { return e.s.Publish(ctx, p) }, true, "/news/page"},
		"moved":         {new(time.Now()), func(p *article) error { return e.s.MovePage(ctx, &p.BasePage, &archive.BasePage) }, true, "/archive/page"},
	} {
		p := newArticle("Page", tc.at)
		p.ParentID = news.ID
		e.must(e.db.Create(p))
		inHand := e.read(p.ID)
		if err := tc.editor(e.read(p.ID)); err != nil {
			t.Fatal(what, err)
		}
		inHand.Excerpt = "Changed by code"
		e.must(e.db.Save(inHand))
		if got := e.read(p.ID); got.Live != tc.live || got.URL() != tc.url || got.Excerpt != "Changed by code" {
			t.Errorf("%s: now it is live %v at %s with %q, want %v at %s", what, got.Live, got.URL(), got.Excerpt, tc.live, tc.url)
		}
		e.must(e.db.Delete(p))
	}

	// A draft gets the changes of the code, and keeps its own.
	p := newArticle("Page", new(time.Now()))
	e.must(e.db.Create(p))
	inHand, draft := e.read(p.ID), e.read(p.ID)
	draft.Title = "Title of the editor"
	if err := errors.Join(e.s.SavePage(ctx, draft), e.s.Submit(ctx, draft, 7, "")); err != nil {
		t.Fatal(err)
	}
	inHand.Excerpt = "Excerpt of the code"
	e.must(e.db.Save(inHand))
	got, err := e.s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	reviews, err := e.s.OpenReviews(ctx, []uint{p.ID})
	if d := got.(*article); d.Title != "Title of the editor" || d.Excerpt != "Excerpt of the code" || !d.HasUnpublishedChanges || err != nil || len(reviews) != 1 {
		t.Errorf("the draft is %q, %q, %v, and its reviews are %v, %v", d.Title, d.Excerpt, d.HasUnpublishedChanges, reviews, err)
	}
	if now := e.read(p.ID); now.Title != "Page" || now.Excerpt != "Excerpt of the code" {
		t.Errorf("visitors see %q, %q", now.Title, now.Excerpt)
	}
	inHand.PublishedAt = nil
	e.must(e.db.Save(inHand))
	if now := e.read(p.ID); now.Live || now.HasUnpublishedChanges || now.Title != "Title of the editor" {
		t.Errorf("offline it is %+v", now)
	}
	e.s.DeletePage(ctx, &inHand.BasePage, false)
	e.refuses(e.db.Save(inHand), "record not found")
}

func TestMoveWithGORM(t *testing.T) {
	e := newPlain(t)
	news, archive := newArticle("News", new(time.Now())), newArticle("Archive", new(time.Now()))
	e.must(e.db.Create([]*article{news, archive}))
	p := newArticle("Ferry", new(time.Now()))
	p.ParentID = news.ID
	e.must(e.db.Create(p))
	deep := newArticle("Deep", new(time.Now()))
	deep.ParentID = p.ID
	e.must(e.db.Create(deep))
	e.signals = nil

	p.ParentID = archive.ID
	e.must(e.db.Save(p))
	e.heard("moved /news/ferry /archive/ferry", "updated ferry")
	if p.URL() != "/archive/ferry" || e.read(deep.ID).URL() != "/archive/ferry/deep" {
		t.Errorf("they are at %s and %s", p.URL(), e.read(deep.ID).URL())
	}
	e.must(e.db.Model(p).Update("parent_id", news.ID))
	if got := e.read(p.ID); got.URL() != "/news/ferry" || p.URL() != "/news/ferry" || got.ParentID != news.ID {
		t.Errorf("Update leaves it at %s, and in hand at %s", got.URL(), p.URL())
	}
	e.must(e.db.Model(&article{}).Where("id = ?", p.ID).Updates(article{BasePage: page.BasePage{ParentID: archive.ID}}))
	if got := e.read(p.ID); got.URL() != "/archive/ferry" {
		t.Errorf("Updates leaves it at %s", got.URL())
	}
	e.refuses(e.db.Model(p).Update("parent_id", deep.ID), "which is one of its own pages")
	e.refuses(e.db.Model(p).Update("parent_id", 4711), "there is no page 4711")

	first := newArticle("First", new(time.Now()))
	first.ParentID = archive.ID
	e.must(e.db.Create(first))
	e.must(e.db.Model(first).Update("sort_order", 0))
	var names []string
	e.must(e.db.Model(&article{}).Where("parent_id = ?", archive.ID).Order("sort_order").Pluck("title", &names))
	if fmt.Sprint(names) != "[First Ferry]" {
		t.Errorf("below the archive are %v", names)
	}
}

func TestUpdateAndDeleteWithGORM(t *testing.T) {
	e := newPlain(t)
	var list []*article
	for i := range 5 {
		at := new(time.Now())
		if i > 2 {
			at = nil
		}
		list = append(list, newArticle(fmt.Sprint("Page ", i), at))
	}
	e.must(e.db.Create(&list))
	e.signals = nil
	if n := e.must(e.db.Model(&article{}).Where("live AND parent_id = ?", e.home.ID).Update("excerpt", "Changed")).RowsAffected; n != 3 {
		t.Errorf("Update has changed %d pages, want 3", n)
	}
	e.heard("updated page-0", "updated page-1", "updated page-2")
	e.must(e.db.Model(list[0]).Updates(map[string]any{"title": "New", "Excerpt": "By name"}))
	if got := e.read(list[0].ID); got.Title != "New" || got.Excerpt != "By name" || list[0].Title != "New" || got.Slug != "page-0" {
		t.Errorf("it is %+v", got)
	}
	e.must(e.db.Model(list[0]).Updates(article{Excerpt: "By struct"}))
	if got := e.read(list[0].ID); got.Title != "New" || got.Excerpt != "By struct" || !got.Live {
		t.Errorf("it is %+v", got)
	}
	inHand := e.read(list[1].ID)
	inHand.Title, inHand.Excerpt = "Not this", "But this"
	e.must(e.db.Select("excerpt").Save(inHand))
	if got := e.read(inHand.ID); got.Title != "Page 1" || got.Excerpt != "But this" {
		t.Errorf("Select: it is %+v", got)
	}
	inHand.Title, inHand.Excerpt = "Now this", ""
	e.must(e.db.Omit("excerpt").Save(inHand))
	if got := e.read(inHand.ID); got.Title != "Now this" || got.Excerpt != "But this" {
		t.Errorf("Omit: it is %+v", got)
	}
	e.must(e.db.Model(&article{}).Where("title = ?", "Page 3").Update("published_at", time.Now()))
	if !e.read(list[3].ID).Live {
		t.Error("published_at does not put it online")
	}
	for column, want := range map[string]string{
		"live": "change published_at", "path": "change parent_id or slug", "content_type": "GoTail sets", "nothing": `has no field "nothing"`,
	} {
		e.refuses(e.db.Model(list[0]).Update(column, true), want)
	}
	e.refuses(e.db.Model(list[0]).Update("title", gorm.Expr("title || '!'")), "needs a value")
	e.refuses(e.db.Model(&article{}).Update("title", "All"), "WHERE conditions required")
	e.refuses(e.db.Delete(&article{}), "WHERE conditions required")

	below := newArticle("Below", nil)
	below.ParentID = list[2].ID
	e.must(e.db.Create(below))
	e.refuses(e.db.Delete(list[2]), "has pages below it. Delete those first, or take them along")
	e.signals = nil
	if n := e.must(e.db.Delete(&article{}, []uint{below.ID, list[2].ID})).RowsAffected; n != 2 {
		t.Errorf("Delete says %d", n)
	}
	e.heard("deleted below", "deleted page-2")
	e.must(e.db.Delete(list[4]))
	e.must(e.db.Where("title LIKE 'P%'").Delete(&article{}))
	var left []string
	e.must(e.db.Model(&article{}).Where("parent_id = ?", e.home.ID).Order("id").Pluck("title", &left))
	var inTrash int64
	e.must(e.db.Model(&trash.Entry{}).Where("kind = ?", trash.Page).Count(&inTrash))
	if fmt.Sprint(left) != "[New Now this]" || inTrash != 4 {
		t.Errorf("%v are left, and %d are in the trash bin", left, inTrash)
	}
}

// Live is false in such a struct, because nobody has read it.
func TestUpdatesWithoutTheWholePage(t *testing.T) {
	e := newPlain(t)
	p := newArticle("One", new(time.Now()))
	e.must(e.db.Create(p))
	var part article
	e.must(e.db.Select("id", "title").First(&part, p.ID))
	part.Title = "Read in part"
	for title, update := range map[string]func() *gorm.DB{
		"By its ID":    func() *gorm.DB { return e.db.Updates(&article{BasePage: page.BasePage{ID: p.ID, Title: "By its ID"}}) },
		"As any type":  func() *gorm.DB { return e.db.Updates(&page.BasePage{ID: p.ID, Title: "As any type"}) },
		"Read in part": func() *gorm.DB { return e.db.Select("title").Updates(&part) },
	} {
		e.must(update())
		if got := e.read(p.ID); got.Title != title || got.Excerpt != "About One" || !got.Live {
			t.Errorf("%s: it is %+v", title, got)
		}
	}
}

// Code counts or reads some pages first, and goes on with the same handle.
func TestAHandleThatHasReadChangesThePagesToo(t *testing.T) {
	e := newPlain(t)
	e.must(e.db.Create(newArticle("New", nil)))
	var n int64
	var one article
	var some []article
	for what, do := range map[string]func(q *gorm.DB) *gorm.DB{
		"Count, Delete": func(q *gorm.DB) *gorm.DB { q.Model(&article{}).Count(&n); return q.Delete(&article{}) },
		"Count, Update": func(q *gorm.DB) *gorm.DB { q.Model(&article{}).Count(&n); return q.Update("title", "Gone") },
		"Find, Delete":  func(q *gorm.DB) *gorm.DB { return q.Find(&some).Delete(&some) },
		"First, Delete": func(q *gorm.DB) *gorm.DB { return q.First(&one).Delete(&one) },
		"Rows, Delete": func(q *gorm.DB) *gorm.DB {
			rows, _ := q.Model(&article{}).Rows()
			_ = rows.Close()
			return q.Delete(&article{})
		},
		"Count, for good": func(q *gorm.DB) *gorm.DB { q.Model(&article{}).Count(&n); return q.Unscoped().Delete(&article{}) },
	} {
		for _, db := range []*gorm.DB{e.db, e.db.Session(&gorm.Session{SkipDefaultTransaction: true})} {
			one, some = article{}, nil
			e.must(e.db.Create(newArticle("Old", nil)))
			if done := do(db.Where("title LIKE ?", "Old%")); done.Error != nil || done.RowsAffected != 1 {
				t.Errorf("%s: %d rows, %v", what, done.RowsAffected, done.Error)
			}
			if left := e.titles(e.db.Where("title <> 'Home'")); !slices.Contains([]string{"[New]", "[Gone New]"}, fmt.Sprint(left)) {
				t.Errorf("%s: there are %q", what, left)
			}
			e.must(e.db.Unscoped().Where("title IN ?", []string{"Old", "Gone"}).Delete(&article{}))
		}
	}
	all := e.db.Model(&article{})
	all.Count(&n)
	if e.refuses(all.Delete(&article{}), "WHERE conditions required"); n != 2 || len(e.titles(e.db)) != 2 {
		t.Errorf("of %d pages %q are left without a condition", n, e.titles(e.db))
	}
}

// A program with nothing but gorm.Open has no callbacks of GoTail, and can go on with a handle all the same.
func TestAHandleIsUsedAgainWithoutTheApp(t *testing.T) {
	e := newPlain(t)
	for i := range 5 {
		e.must(e.db.Create(newArticle(fmt.Sprint("Page ", i), nil)))
	}
	db, err := gorm.Open(e.db.Dialector, &gorm.Config{Logger: e.db.Logger})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if pool, err := db.DB(); err == nil {
			_ = pool.Close()
		}
	}()
	page.UseDefaultStore(nil)
	plain.Forget()
	t.Cleanup(plain.Forget)
	var first, second []article
	var n int64
	q := db.Where("title LIKE ?", "Page%").Order("title DESC")
	e.must(q.Limit(2).Find(&first))
	e.must(q.Offset(2).Find(&second))
	e.must(q.Limit(-1).Offset(-1).Model(&article{}).Count(&n))
	if len(first) != 2 || len(second) != 2 || second[0].Title != "Page 2" || n != 5 {
		t.Errorf("%d pages, then %+v, of %d", len(first), second, n)
	}
	if done := e.must(q.Delete(&article{})); done.RowsAffected != 5 {
		t.Errorf("%d pages are deleted", done.RowsAffected)
	}
}

func TestATransactionWithPages(t *testing.T) {
	e := newPlain(t)
	fails := errors.New("changed my mind")
	p := newArticle("Page", new(time.Now()))
	err := e.db.Transaction(func(tx *gorm.DB) error {
		return cmpOr(tx.Create(p).Error, fails)
	})
	var n int64
	if e.must(e.db.Model(&article{}).Count(&n)); n != 1 || !errors.Is(err, fails) {
		t.Errorf("%d pages are left of it, %v", n, err)
	}
	e.signals = nil
	p = newArticle("Page", new(time.Now()))
	err = e.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		if err := tx.SavePoint("here").Create(newArticle("Page", nil)).Error; err == nil {
			t.Error("two pages have one address")
		}
		return tx.RollbackTo("here").Model(p).Update("excerpt", "Second").Error
	})
	if got := e.read(p.ID); err != nil || got.Excerpt != "Second" {
		t.Errorf("it is %+v, %v", got, err)
	}
	e.heard("published page", "updated page")
}

func TestEveryWayOfGORM(t *testing.T) {
	e := newPlain(t)
	ctx := t.Context()
	titles := func() (all []string) {
		t.Helper()
		e.must(e.db.Model(&article{}).Where("parent_id = ?", e.home.ID).Order("id").Pluck("title", &all))
		e.must(e.db.Where("parent_id = ?", e.home.ID).Delete(&article{}))
		return all
	}
	for what, do := range map[string]func() error{
		"generics": func() error {
			if err := gorm.G[article](e.db).Create(ctx, newArticle("A", nil)); err != nil {
				return err
			}
			n, err := gorm.G[article](e.db).Where("title = ?", "A").Update(ctx, "excerpt", "G")
			if n != 1 {
				err = cmpOr(err, fmt.Errorf("%d are updated", n))
			}
			return cmpOr(err, gorm.G[article](e.db).Create(ctx, newArticle("B", nil)))
		},
		"batches": func() error {
			r := e.db.CreateInBatches([]*article{newArticle("A", nil), newArticle("B", nil)}, 1)
			if r.RowsAffected != 2 {
				return fmt.Errorf("%d are created", r.RowsAffected)
			}
			return r.Error
		},
		"FirstOrCreate": func() error {
			var a, again article
			for _, p := range []*article{&a, &again} {
				if err := e.db.Where("title = ?", "A").Attrs(article{BasePage: page.BasePage{Title: "A"}}).FirstOrCreate(p).Error; err != nil {
					return err
				}
			}
			if a.ID != again.ID {
				return errors.New("there are two of them")
			}
			return e.db.Create(newArticle("B", nil)).Error
		},
		"Save with a list": func() error {
			a := newArticle("Z", nil)
			if err := e.db.Create(a).Error; err != nil {
				return err
			}
			a.Title = "A"
			return e.db.Save([]*article{a, newArticle("B", nil)}).Error
		},
		"Save of a new one, and a chain": func() error {
			return e.db.Save(newArticle("A", nil)).Create(newArticle("B", nil)).Error
		},
		"nothing on a conflict": func() error {
			free := e.db.Clauses(clause.OnConflict{DoNothing: true})
			a, taken := newArticle("A", nil), newArticle("A", nil)
			if r := free.Create(a); r.Error != nil || r.RowsAffected != 1 {
				return fmt.Errorf("the first one: %d, %w", r.RowsAffected, r.Error)
			}
			if r := free.Create(taken); r.Error != nil || r.RowsAffected != 0 || taken.ID != 0 {
				return fmt.Errorf("the second one: %d, ID %d, %w", r.RowsAffected, taken.ID, r.Error)
			}
			list := []*article{newArticle("A", nil), newArticle("B", nil), newArticle("A", nil)}
			err := free.Create(&list).Error
			if list[0].ID != 0 || list[1].ID == 0 || list[2].ID != 0 {
				return fmt.Errorf("a list has the IDs %d, %d and %d", list[0].ID, list[1].ID, list[2].ID)
			}
			return err
		},
		"no transaction by GORM": func() error {
			db := e.db.Session(&gorm.Session{SkipDefaultTransaction: true})
			return cmpOr(db.Create(newArticle("A", new(time.Now()))).Error, db.Create(newArticle("B", nil)).Error)
		},
		"prepared statements": func() error {
			db := e.db.Session(&gorm.Session{PrepareStmt: true})
			return cmpOr(db.Create(newArticle("A", nil)).Error, db.Create(newArticle("B", nil)).Error)
		},
		"no nested transactions": func() error {
			return e.db.Session(&gorm.Session{DisableNestedTransaction: true}).Transaction(func(tx *gorm.DB) error {
				return cmpOr(tx.Create(newArticle("A", nil)).Error, tx.Create(newArticle("B", nil)).Error)
			})
		},
		"what does nothing": func() error {
			e.db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Create(newArticle("SQL", nil)) })
			e.db.Session(&gorm.Session{DryRun: true}).Create(newArticle("Dry", nil))
			return e.db.Create([]*article{newArticle("A", nil), newArticle("B", nil)}).Error
		},
		"UpdateColumn": func() error {
			err := e.db.Create([]*article{newArticle("Z", nil), newArticle("B", nil)}).Error
			return cmpOr(err, e.db.Model(&article{}).Where("title = ?", "Z").UpdateColumn("title", "A").Error)
		},
	} {
		if err := do(); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if got := fmt.Sprint(titles()); got != "[A B]" {
			t.Errorf("%s: there are %v, want A and B", what, got)
		}
	}
}

// Many pages go another way than one page does, and end up the same.
func TestManyPagesAreLikeOneAfterTheOther(t *testing.T) {
	tomorrow, old := time.Now().Add(24*time.Hour), time.Date(2020, 5, 1, 8, 0, 0, 0, time.UTC)
	dates := []*time.Time{new(time.Now()), nil, &tomorrow, &old, nil}
	const n = 23
	var states [2][]string
	for way := range states {
		e := newPlain(t)
		if err := e.db.AutoMigrate(&versioning.Revision{}); err != nil {
			t.Fatal(err)
		}
		note := func(what string) {
			t.Helper()
			slices.Sort(e.signals)
			states[way] = append(states[way], what, strings.Join(e.signals, ","), stateOf(t, e.db))
			e.signals = nil
		}
		each := func(pages []*article, do func(all any) *gorm.DB) {
			t.Helper()
			if way == 0 {
				e.must(do(&pages))
				return
			}
			for _, p := range pages {
				e.must(do(p))
			}
		}
		var pages []*article
		for i := range n {
			p := newArticle(fmt.Sprintf("Page %02d", i), dates[i%len(dates)])
			p.MetaTitle = strings.Repeat("m", i%3)
			pages = append(pages, p)
		}
		each(pages, func(all any) *gorm.DB { return e.db.Create(all) })
		note("created")
		editor := e.read(pages[0].ID)
		editor.Excerpt = "By an editor"
		if err := e.s.SavePage(t.Context(), editor); err != nil {
			t.Fatal(err)
		}
		e.signals = nil
		for i, p := range pages {
			switch i % 6 {
			case 1, 0:
				p.Excerpt = "Changed"
			case 2:
				p.Title = "New " + p.Title
			case 3:
				p.PublishedAt = new(old.AddDate(0, 0, i))
			case 4:
				p.PublishedAt, p.OGTitle = nil, "Shared"
			}
		}
		pages[7].ParentID, pages[8].Slug = pages[10].ID, "eight"
		each(pages, func(all any) *gorm.DB { return e.db.Save(all) })
		note("saved")
		if way == 0 {
			e.must(e.db.Model(&article{}).Where("parent_id = ? AND title LIKE 'Page%'", e.home.ID).Updates(map[string]any{"excerpt": "", "no_index": true}))
		} else {
			for _, p := range pages {
				if got := e.read(p.ID); strings.HasPrefix(got.Title, "Page") && got.ParentID == e.home.ID {
					e.must(e.db.Model(got).Updates(map[string]any{"excerpt": "", "no_index": true}))
				}
			}
		}
		note("updated")
		var gone []*article
		for i, p := range pages {
			if i != 7 && i != 10 {
				gone = append(gone, p)
			}
		}
		if way == 0 {
			slices.SortFunc(gone, func(a, b *article) int { return int(b.ID) - int(a.ID) })
		}
		each(gone, func(all any) *gorm.DB { return e.db.Delete(all) })
		note("deleted")
		var entries []trash.Entry
		e.must(e.db.Where("kind = ?", trash.Page).Order("object_id").Find(&entries))
		for _, entry := range entries {
			if _, err := e.s.RestorePage(t.Context(), entry.ID, nil, true); err != nil {
				t.Fatal(err)
			}
		}
		e.signals = nil
		note("restored")

		// Meanwhile somebody else gets two of the addresses, one of them with a draft. A plan waits for its time, and another one has missed it.
		each(gone, func(all any) *gorm.DB { return e.db.Delete(all) })
		e.must(e.db.Create(newArticle("Page 05", nil)))
		if _, err := e.s.GetDraft(t.Context(), pages[7].ID); err != nil {
			t.Fatal(err)
		}
		online := e.read(pages[7].ID)
		online.PublishedAt = new(time.Now())
		e.must(e.db.Save(online))
		online.Slug = "page-13"
		if err := e.s.SavePage(t.Context(), online); err != nil {
			t.Fatal(err)
		}
		e.must(e.db.Model(&page.Schedule{}).Where("page_id = ?", pages[12].ID).Update("at", old.UTC()))
		note("deleted again")
		if way == 0 {
			e.must(e.db.Unscoped().Model(&article{}).Where("deleted_at IS NOT NULL").Update("deleted_at", nil))
		} else {
			for _, p := range gone {
				e.must(e.db.Unscoped().Model(&article{}).Where("id = ?", p.ID).Update("deleted_at", nil))
			}
		}
		note("restored with GORM")
		each(gone, func(all any) *gorm.DB { return e.db.Unscoped().Delete(all) })
		note("deleted for good")
	}
	for i := range states[0] {
		if states[0][i] != states[1][i] {
			t.Errorf("after %q together there are\n%s\nand one after the other\n%s", states[0][i/3*3], states[0][i], states[1][i])
		}
	}
}

func TestManyPagesTakeFewQuestions(t *testing.T) {
	e := newPlain(t)
	hooks.Reset()
	asked, questions := 0, 0
	hooks.BeforeSave(func(_ context.Context, p *article) error { asked++; return nil })
	count := func(*gorm.DB) { questions++ }
	on := e.db.Callback()
	if err := errors.Join(on.Query().After("*").Register("count", count), on.Create().After("*").Register("count", count), on.Row().After("*").Register("count", count),
		on.Update().After("*").Register("count", count), on.Delete().After("*").Register("count", count), on.Raw().After("*").Register("count", count)); err != nil {
		t.Fatal(err)
	}
	var pages []*article
	for i := range 500 {
		pages = append(pages, newArticle(fmt.Sprint("Page ", i), new(time.Now())))
	}
	step := func(what string, asks int, do func() *gorm.DB) {
		t.Helper()
		asked, questions = 0, 0
		if r := e.must(do()); r.RowsAffected != 500 || asked != asks || questions > 120 {
			t.Errorf("%s: %d pages with %d questions, and BeforeSave was asked %d times", what, r.RowsAffected, questions, asked)
		}
	}
	step("Create", 500, func() *gorm.DB { return e.db.Create(&pages) })
	for _, p := range pages {
		p.Excerpt, p.Title = "Saved", "New "+p.Title
	}
	step("Save", 500, func() *gorm.DB { return e.db.Save(&pages) })
	step("Update", 500, func() *gorm.DB {
		return e.db.Model(&article{}).Where("excerpt = 'Saved'").Update("excerpt", "Updated")
	})
	step("Delete", 0, func() *gorm.DB { return e.db.Where("excerpt = 'Updated'").Delete(&article{}) })
}

type withDefaults struct {
	page.BasePage `gorm:"embedded"`
	Comments      bool `gorm:"default:true" json:"comments"`
	Stars         int  `gorm:"default:3" json:"stars"`
}

func (withDefaults) ContentType() string          { return "tests.WithDefaults" }
func (withDefaults) TemplatePath() string         { return "" }
func (withDefaults) AllowedParentTypes() []string { return nil }
func (withDefaults) AllowedChildTypes() []string  { return nil }

// An INSERT writes the default of a column where a new page has nothing, but an empty value of a page that is there is one.
func TestManyPagesWithDefaults(t *testing.T) {
	e := newPlain(t)
	page.RegisterPageType(&withDefaults{})
	if err := page.MigrateExtras(e.db); err != nil {
		t.Fatal(err)
	}
	var pages []*withDefaults
	for i := range 3 {
		pages = append(pages, &withDefaults{BasePage: page.BasePage{Title: fmt.Sprint("Page ", i)}})
	}
	e.must(e.db.Create(&pages))
	if p := pages[2]; !p.Comments || p.Stars != 3 {
		t.Errorf("a new page has %+v", p)
	}
	for _, p := range pages {
		p.Comments, p.Stars = false, 0
	}
	e.must(e.db.Save(&pages))
	var n int64
	e.must(e.db.Model(&withDefaults{}).Where("comments = ? AND stars = 0", false).Count(&n))
	if n != 3 {
		t.Errorf("%d of 3 pages have what was saved", n)
	}
}

// stateOf is what is stored about pages, without the times at which it was.
func stateOf(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT id, path, depth, numchild, title, slug, parent_id, live, has_unpublished_changes, sort_order, meta_title, og_title, no_index,
			published_at IS NULL AS a, published_at < '2021-01-01' AS b, first_published_at IS NULL AS c, last_published_at IS NULL AS d FROM gotail_pages ORDER BY id`,
		"SELECT * FROM tests_article ORDER BY base_id",
		"SELECT page_id, slug, data FROM gotail_page_drafts ORDER BY page_id",
		"SELECT page_id, set_by, failure FROM gotail_page_schedules ORDER BY page_id",
		"SELECT kind, object_id, title, type, below, parent_id, live FROM gotail_trash ORDER BY object_id",
	} {
		var rows []map[string]any
		if err := db.Raw(q).Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			fmt.Fprintln(&b, row)
		}
	}
	return b.String()
}

func TestPagesFromManySidesAtOnce(t *testing.T) {
	e := newPlain(t)
	hooks.Reset()
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			p := newArticle(fmt.Sprint("Page ", i), new(time.Now()))
			for _, do := range []func() error{
				func() error { return e.db.Create(p).Error },
				func() error { p.Excerpt = "Changed"; return e.db.Save(p).Error },
				func() error { return e.db.Model(p).Update("title", fmt.Sprint("New ", i)).Error },
			} {
				if err := do(); err != nil {
					t.Error(i, err)
				}
			}
		})
	}
	all.Wait()
	var n int64
	e.must(e.db.Model(&article{}).Where("live AND excerpt = 'Changed' AND title LIKE 'New%'").Count(&n))
	home, err := e.s.GetPage(t.Context(), e.home.ID)
	if n != 20 || err != nil || home.NumChild != 20 {
		t.Errorf("%d pages are right, and the front page counts %d, %v", n, home.NumChild, err)
	}
}

func cmpOr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
