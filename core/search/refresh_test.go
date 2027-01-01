package search_test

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
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/migrate"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

type Times struct {
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt
}

// idxBook and idxShip say when they were changed, idxAuthor and idxRope do not.
type idxBook struct {
	ID uint
	*Times
	Title string
}

func (idxBook) TableName() string   { return "idx_books" }
func (idxBook) DisplayName() string { return "Books" }

type idxShip struct {
	ID    uint
	Name  string
	Times Times `gorm:"embedded"`
}

func (idxShip) TableName() string   { return "idx_ships" }
func (idxShip) DisplayName() string { return "Ships" }

type idxRope struct {
	ID        uint
	Name      string
	Uses      map[string]string `gorm:"serializer:json"`
	UpdatedAt time.Time         `gorm:"-"`
}

func (idxRope) TableName() string   { return "idx_ropes" }
func (idxRope) DisplayName() string { return "Ropes" }

type otherPage struct {
	page.BasePage `gorm:"embedded"`
	Motto         string `json:"motto"`
}

func (otherPage) ContentType() string          { return "idx.OtherPage" }
func (otherPage) AllowedParentTypes() []string { return nil }
func (otherPage) AllowedChildTypes() []string  { return nil }
func (otherPage) TemplatePath() string         { return "" }

// unheard is content that changes without a word to the search, as when the program is killed right after a change.
type unheard struct {
	*page.Store
	t       *testing.T
	db      *gorm.DB
	indexer *search.Indexer
	root    *page.BasePage
}

func newUnheard(t *testing.T) *unheard {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&idxPage{})
	page.RegisterPageType(&otherPage{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&idxAuthor{})
	snippet.RegisterSnippet(&idxBook{})
	snippet.RegisterSnippet(&idxShip{})
	snippet.RegisterSnippet(&idxRope{})
	setting.ResetSettings()
	setting.RegisterSetting(&idxSettings{})
	trash.UseDefault(true)
	t.Cleanup(func() { snippet.ResetSnippets(); setting.ResetSettings(); trash.UseDefault(false) })
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Document{}, &media.FormerFile{}, &search.ContentIndex{},
		&idxAuthor{}, &idxBook{}, &idxShip{}, &idxRope{}, &idxSettings{}, &trash.Entry{}, &versioning.Revision{})
	if err := errors.Join(page.MigrateExtras(db), db.Exec("CREATE TABLE gotail_redirects (page_id bigint)").Error); err != nil {
		t.Fatal(err)
	}
	u := &unheard{Store: page.NewStore(db), t: t, db: db}
	u.indexer = search.NewIndexer(u.Store, search.NewSimpleBackend(db))
	var err error
	if u.root, err = u.EnsureAbstractRoot(t.Context()); err != nil {
		t.Fatal(err)
	}
	return u
}

func (u *unheard) must(errs ...error) {
	u.t.Helper()
	if err := errors.Join(errs...); err != nil {
		u.t.Fatal(err)
	}
}

func (u *unheard) publish(below *page.BasePage, title string) *idxPage {
	u.t.Helper()
	p := &idxPage{Subtitle: "About " + title}
	p.Title, p.Slug = title, strings.ToLower(title)
	u.must(u.CreatePage(u.t.Context(), below, p), u.Publish(u.t.Context(), p))
	return p
}

// index is all that is in the index, such as "IndexedPage 3 Fog: About Fog, online", without what waits in the trash bin.
func (u *unheard) index() (rows []string) {
	u.t.Helper()
	var entries []search.ContentIndex
	trashed := u.db.Unscoped().Model(&page.BasePage{}).Select("id").Where("deleted_at IS NOT NULL")
	u.must(u.db.Where("content_type <> 'gotail:built' AND NOT (page AND object_id IN (?))", trashed).Order("content_type, object_id").Find(&entries).Error)
	for _, e := range entries {
		row := fmt.Sprintf("%s %d %s: %s", e.ContentType[strings.IndexAny(e.ContentType, ".:")+1:], e.ObjectID, e.Title, e.BodyText)
		if e.Live {
			row += ", online"
		}
		rows = append(rows, row)
	}
	return rows
}

// refresh expects that this is in the index afterwards, and nothing else, as after a rebuild.
func (u *unheard) refresh(want ...string) {
	u.t.Helper()
	u.must(u.indexer.Refresh(u.t.Context()))
	refreshed := u.index()
	u.must(u.indexer.Rebuild(u.t.Context()))
	if rebuilt := u.index(); !slices.Equal(refreshed, want) || !slices.Equal(rebuilt, want) {
		u.t.Errorf("the index has %q, and after a rebuild %q, want %q", refreshed, rebuilt, want)
	}
}

// later waits, because the clock of Windows moves in steps.
func later() { time.Sleep(20 * time.Millisecond) }

func TestTheIndexIsPutRightForPages(t *testing.T) {
	u := newUnheard(t)
	ctx := t.Context()
	news, sport := u.publish(u.root, "News"), u.publish(u.root, "Sport")
	fog := u.publish(&news.BasePage, "Fog")
	u.refresh("IndexedPage 2 News: About News, online", "IndexedPage 3 Sport: About Sport, online", "IndexedPage 4 Fog: About Fog, online")

	later()
	fog.Title, fog.Subtitle = "Storm", "Wind"
	u.must(u.Publish(ctx, fog))
	u.refresh("IndexedPage 2 News: About News, online", "IndexedPage 3 Sport: About Sport, online", "IndexedPage 4 Storm: Wind, online")

	u.must(u.Unpublish(ctx, fog))
	u.refresh("IndexedPage 2 News: About News, online", "IndexedPage 3 Sport: About Sport, online", "IndexedPage 4 Storm: Wind")

	u.must(u.DeletePage(ctx, &news.BasePage, true))
	u.refresh("IndexedPage 3 Sport: About Sport, online")

	var deleted trash.Entry
	u.must(u.db.Take(&deleted).Error)
	_, err := u.RestorePage(ctx, deleted.ID, nil, false)
	u.must(err)
	u.refresh("IndexedPage 2 News: About News", "IndexedPage 3 Sport: About Sport, online", "IndexedPage 4 Storm: Wind")

	u.must(u.db.Exec("INSERT INTO idx_other_page (base_id, motto) VALUES (?, 'Faster')", sport.ID).Error,
		u.db.Exec("UPDATE gotail_pages SET content_type = 'idx.OtherPage' WHERE id = ?", sport.ID).Error)
	u.refresh("IndexedPage 2 News: About News", "IndexedPage 4 Storm: Wind", "OtherPage 3 Sport: Faster, online")
}

func TestTheIndexIsPutRightForEverythingElse(t *testing.T) {
	u := newUnheard(t)
	db := u.db
	image, document := &media.Image{Title: "Quay", File: "quay.jpg"}, &media.Document{Title: "Menu", File: "menu.pdf"}
	author, book := &idxAuthor{Name: "Ada", Bio: strPtr("Likes boats")}, &idxBook{Title: "Tides"}
	settings := &idxSettings{Footer: "Since 1911"}
	u.must(db.Create(image).Error, db.Create(document).Error, db.Create(author).Error, db.Create(book).Error, db.Create(settings).Error)
	u.refresh("document 1 Menu: ", "image 1 Quay: ", "idx_settings 1 Site settings: Since 1911", "idx_authors 1 Ada: Likes boats", "idx_books 1 Tides: ")

	later()
	image.AltText, document.DownloadFilename, author.Bio, book.Title, settings.Footer = "At night", "menu.txt", strPtr("Likes trains"), "Winds", "Since 1912"
	u.must(db.Save(image).Error, db.Save(document).Error, db.Save(author).Error, db.Save(book).Error, db.Save(settings).Error)
	u.refresh("document 1 Menu: menu.txt", "image 1 Quay: At night", "idx_settings 1 Site settings: Since 1912", "idx_authors 1 Ada: Likes trains", "idx_books 1 Winds: ")

	author.Name, author.Bio, settings.Footer = "", nil, ""
	u.must(db.Save(author).Error, db.Save(settings).Error, db.Delete(book).Error) // which only sets its DeletedAt
	u.refresh("document 1 Menu: menu.txt", "image 1 Quay: At night")

	u.must(db.Delete(image).Error, db.Delete(document).Error)
	u.refresh()
}

// Of two changes at the same moment, the older one may be written into the index last.
func TestTheIndexIsPutRightAfterTwoChangesAtOnce(t *testing.T) {
	u := newUnheard(t)
	ctx := t.Context()
	fog, rain := u.publish(u.root, "Fog"), u.publish(u.root, "Rain")
	ada := &idxAuthor{Name: "Ada"}
	u.must(u.db.Create(ada).Error, u.indexer.Rebuild(ctx))
	var older []search.ContentIndex
	u.must(u.db.Where("content_type <> 'gotail:built'").Find(&older).Error)

	later()
	fog.Title, ada.Name = "Storm", "Grace"
	u.must(u.Publish(ctx, fog), u.DeletePage(ctx, &rain.BasePage, false), u.db.Save(ada).Error, u.indexer.Rebuild(ctx))

	u.must(u.db.Where("content_type <> 'gotail:built'").Delete(&search.ContentIndex{}).Error, u.db.Create(&older).Error)
	u.refresh("IndexedPage 2 Storm: About Fog, online", "idx_authors 1 Grace: ")
}

// The first versions of GoTail kept no states, and nobody knows whether their entries are right.
func TestTheIndexOfAnOlderVersionIsReadOnce(t *testing.T) {
	u := newUnheard(t)
	u.publish(u.root, "Fog")
	u.must(u.db.Create(&idxAuthor{Name: "Ada"}).Error)
	for _, backend := range backendsOf(t, u.db) {
		u.indexer = search.NewIndexer(u.Store, backend)
		u.must(u.indexer.Rebuild(t.Context()),
			u.db.Exec("UPDATE gotail_content_index SET state = NULL, title = 'Mist' WHERE content_type <> 'gotail:built'").Error)
		u.refresh("IndexedPage 2 Fog: About Fog, online", "idx_authors 1 Ada: ")
	}
}

// Otherwise a page would vanish from the search when somebody adds it while a refresh reads.
func TestAPageThatIsAddedDuringARefreshStays(t *testing.T) {
	u := newUnheard(t)
	isAdded := false
	u.must(u.db.Callback().Query().After("gorm:query").Register("add", func(*gorm.DB) {
		if !isAdded {
			isAdded = true
			u.must(u.indexer.IndexPage(t.Context(), &u.publish(u.root, "Fog").BasePage))
		}
	}))
	u.must(u.indexer.Refresh(t.Context()))
	if index := u.index(); len(index) != 1 {
		t.Errorf("the index has %q", index)
	}
}

// statementsOf returns the SQL of what do does.
func (u *unheard) statementsOf(do func() error) (statements []string) {
	u.t.Helper()
	note := func(tx *gorm.DB) { statements = append(statements, tx.Statement.SQL.String()) }
	on := u.db.Callback()
	u.must(on.Query().After("gorm:query").Register("note", note), on.Row().After("gorm:row").Register("note", note),
		on.Create().After("gorm:create").Register("note", note), on.Update().After("gorm:update").Register("note", note),
		on.Delete().After("gorm:delete").Register("note", note), on.Raw().After("gorm:raw").Register("note", note), do())
	u.must(on.Query().Remove("note"), on.Row().Remove("note"), on.Create().Remove("note"), on.Update().Remove("note"), on.Delete().Remove("note"), on.Raw().Remove("note"))
	return statements
}

func TestARefreshOfARightIndexReadsNoTextsAndWritesNothing(t *testing.T) {
	u := newUnheard(t)
	section := u.publish(u.root, "Section")
	for i := range 5 {
		u.publish(&section.BasePage, fmt.Sprint("Page-", i))
		u.must(u.db.Create(&media.Image{Title: fmt.Sprint("Picture ", i), File: "a.jpg"}).Error, u.db.Create(&idxBook{Title: fmt.Sprint("Book ", i)}).Error)
	}
	u.must(u.db.Create(&idxAuthor{Name: "Ada"}).Error, u.db.Create(&idxSettings{Footer: "Since 1911"}).Error)
	// Another program has made this page, and knew no time for it.
	u.must(u.db.Exec("UPDATE gotail_pages SET updated_at = '1970-01-01 00:00:00+00:00' WHERE id = ?", section.ID).Error, u.indexer.Rebuild(t.Context()))

	statements := u.statementsOf(func() error { return u.indexer.Refresh(t.Context()) })
	for _, sql := range statements {
		hasNoTime := strings.Contains(sql, "idx_authors") || strings.Contains(sql, "idx_settings") || strings.Contains(sql, "idx_ropes")
		if !strings.HasPrefix(sql, "SELECT") || strings.Contains(sql, "body_text") || strings.Contains(sql, "title") && !hasNoTime {
			t.Errorf("a refresh of a right index does this: %s", sql)
		}
	}
	if len(statements) != 9 { // the index, the pages, and one for each other type
		t.Fatalf("a refresh of a right index takes %d statements:\n%s", len(statements), strings.Join(statements, "\n"))
	}
	if u.db.Name() == "sqlite" { // which goes through a whole row to get to what is behind the text
		var plan struct{ Detail string }
		u.must(u.db.Raw("EXPLAIN QUERY PLAN " + statements[0]).Scan(&plan).Error)
		if !strings.Contains(plan.Detail, "COVERING INDEX") {
			t.Errorf("SQLite reads the texts: %s", plan.Detail)
		}
	}
}

// Whatever way a type has of saying when a row was changed, or none.
func TestWhatIsInTheIndexIsNotWrittenAgain(t *testing.T) {
	u := newUnheard(t)
	fog := u.publish(u.root, "Fog")
	rows := []any{&idxAuthor{Name: "Ada"}, &idxBook{Title: "Tides"}, &idxBook{Title: "Winds", Times: &Times{UpdatedAt: time.Now()}}, &idxShip{Name: "Berta"},
		&idxRope{Name: "Line", Uses: map[string]string{"a": "mooring", "b": "towing", "c": "climbing", "d": "hanging"}}}
	for _, row := range rows {
		u.must(u.db.Create(row).Error)
	}
	u.must(u.db.Exec("UPDATE idx_books SET updated_at = NULL WHERE id = 1").Error, u.indexer.Rebuild(t.Context()))

	later()
	fog.Title = "Storm"
	u.must(u.Publish(t.Context(), fog), u.indexer.IndexPage(t.Context(), &fog.BasePage))
	for _, table := range []string{"idx_authors", "idx_books", "idx_ships", "idx_ropes"} {
		u.must(u.db.Exec("UPDATE "+table+" SET id = id").Error, u.indexer.RowsChanged(t.Context(), table, []uint{1}))
	}
	for range 5 { // a map has another order now and then
		for _, sql := range u.statementsOf(func() error { return u.indexer.Refresh(t.Context()) }) {
			if !strings.HasPrefix(sql, "SELECT") {
				t.Errorf("a refresh of a right index does this: %s", sql)
			}
		}
	}
}

func TestARefreshTakesFewStatementsForWhatHasNoText(t *testing.T) {
	u, images := newUnheard(t), make([]media.Image, 150)
	for i := range images {
		images[i].File = fmt.Sprint("images/original/", i, ".jpg")
	}
	u.must(u.db.CreateInBatches(images, 50).Error, u.db.CreateInBatches(make([]idxBook, 150), 50).Error)
	if statements := u.statementsOf(func() error { return u.indexer.Refresh(t.Context()) }); len(statements) > 15 {
		t.Errorf("a refresh takes %d statements", len(statements))
	}
	if left := u.index(); len(left) != 0 {
		t.Errorf("the index has %q", left)
	}
}

func TestARefreshLeavesAloneWhatItDoesNotKnow(t *testing.T) {
	u := newUnheard(t)
	fog := u.publish(u.root, "Fog")
	u.must(u.indexer.Rebuild(t.Context()),
		u.indexer.Index(t.Context(), search.Entry{Type: "tickets", ID: 7, Title: "Of the project"}),
		u.db.Create(&search.ContentIndex{ContentType: "snippet:gone", ObjectID: 1, Title: "Of a type that is not registered"}).Error)

	before := u.index()
	page.ResetPageTypes() // another version of the program may still have the type of the page
	u.must(u.Unpublish(t.Context(), fog), u.indexer.Refresh(t.Context()))
	if now := u.index(); !slices.Equal(now, before) {
		t.Errorf("the index has %q, and had %q", now, before)
	}

	page.RegisterPageType(&idxPage{})
	u.must(u.indexer.Refresh(t.Context()))
	if now := u.index(); !slices.Contains(now, "IndexedPage 2 Fog: About Fog") || len(now) != len(before) {
		t.Errorf("when the type is back, the index has %q", now)
	}

	page.ResetPageTypes()
	u.must(u.DeletePage(t.Context(), &fog.BasePage, false), u.indexer.Refresh(t.Context()))
	if now := u.index(); len(now) != len(before)-1 {
		t.Errorf("after the page was deleted, the index has %q", now)
	}
}

// A section can have thousands of pages, and to read all their texts again takes long.
func TestPagesKeepTheirEntriesInTheTrashBin(t *testing.T) {
	u := newUnheard(t)
	hooks.Reset()
	defer hooks.Reset()
	ctx := t.Context()
	u.indexer.Watch(ctx)
	news := u.publish(u.root, "News")
	fog := u.publish(&news.BasePage, "Fog")
	u.publish(&news.BasePage, "Rain")
	finds := func(words string, isLive bool, want int) {
		u.t.Helper()
		found, err := u.indexer.Search(ctx, words, search.SearchOptions{Live: isLive})
		if err != nil || len(found) != want {
			t.Errorf("for %q the search finds %v, %v, and not %d", words, found, err, want)
		}
	}
	deletes := func() (entry uint) {
		u.t.Helper()
		now, err := u.GetPage(ctx, news.ID)
		u.must(err, u.DeletePage(ctx, now, true))
		var deleted trash.Entry
		u.must(u.db.Take(&deleted).Error)
		finds("about", false, 0)
		u.must(u.indexer.Refresh(ctx))
		finds("about", false, 0)
		return deleted.ID
	}
	finds("about", true, 3)

	entry := deletes()
	for _, sql := range u.statementsOf(func() error { _, err := u.RestorePage(ctx, entry, nil, true); return err }) {
		if strings.Contains(sql, "idx_indexed_page") || strings.Contains(sql, "body_text") {
			t.Errorf("a restore reads or writes texts: %s", sql)
		}
	}
	finds("about", true, 3)

	entry = deletes()
	later()
	u.must(u.db.Exec("UPDATE gotail_pages SET title = 'Mist', updated_at = ? WHERE id = ?", time.Now().UTC(), fog.ID).Error)
	_, err := u.RestorePage(ctx, entry, nil, false)
	u.must(err)
	finds("mist", false, 1)
	finds("about", false, 3)
	finds("about", true, 0)

	_, err = u.DeleteTrashed(ctx, []uint{deletes()})
	u.must(err)
	var left int64
	if err := u.db.Model(&search.ContentIndex{}).Where("page").Count(&left).Error; err != nil || left != 0 {
		t.Errorf("%d pages are in the index after they were deleted for good, %v", left, err)
	}
}

func TestTheIndexMayBeInAnotherDatabase(t *testing.T) {
	u := newUnheard(t)
	fog, other := u.publish(u.root, "Fog"), testutil.NewTestDB(t, &search.ContentIndex{})
	u.indexer = search.NewIndexer(u.Store, search.NewSimpleBackend(other))
	u.must(u.indexer.Refresh(t.Context()), u.DeletePage(t.Context(), &fog.BasePage, false), u.indexer.Refresh(t.Context()))
	var left int64
	if err := other.Model(&search.ContentIndex{}).Count(&left).Error; err != nil || left != 0 {
		t.Errorf("%d entries are left, %v", left, err)
	}
}

func TestABackendOfAProjectIsNotRefreshed(t *testing.T) {
	u := newUnheard(t)
	u.publish(u.root, "Fog")
	backend := &countingBackend{SearchBackend: search.NewSimpleBackend(u.db)}
	u.must(search.NewIndexer(u.Store, backend).Refresh(t.Context()))
	if backend.writes != 0 {
		t.Errorf("a backend that cannot say what it has gets %d writes", backend.writes)
	}
}

// Such a backend was away when a page was deleted, and has not heard of it.
func TestAPageThatIsNotThereIsNotFound(t *testing.T) {
	u := newUnheard(t)
	there, offline := u.publish(u.root, "Fog"), u.publish(u.root, "Foghorn")
	backend := search.NewSimpleBackend(u.db)
	for _, id := range []uint{there.ID, offline.ID, 999} {
		u.must(backend.Index(t.Context(), search.Entry{Type: there.ContentType(), ID: id, Title: "Fog", Page: true, Live: true}))
	}
	u.must(u.db.Exec("UPDATE gotail_pages SET live = false WHERE id = ?", offline.ID).Error)
	for live, want := range map[bool]int{true: 1, false: 2} {
		found, err := search.NewIndexer(u.Store, backend).Search(t.Context(), "fog", search.SearchOptions{Live: live})
		if err != nil || len(found) != want {
			t.Errorf("a search for live pages (%v) finds %+v, %v, want %d", live, found, err, want)
		}
	}
}

type brokenText string

func (b brokenText) Text() string {
	if b == "" {
		panic("no words")
	}
	return string(b)
}

type brokenPage struct {
	page.BasePage `gorm:"embedded"`
	Words         brokenText
}

func (brokenPage) ContentType() string          { return "idx.BrokenPage" }
func (brokenPage) AllowedParentTypes() []string { return nil }
func (brokenPage) AllowedChildTypes() []string  { return nil }
func (brokenPage) TemplatePath() string         { return "" }

// brokenTerm has no UpdatedAt, so a refresh has to read its texts.
type brokenTerm struct {
	ID    uint
	Name  string
	Words brokenText `json:"words" gorm:"type:text"`
}

func (brokenTerm) TableName() string   { return "broken_terms" }
func (brokenTerm) DisplayName() string { return "Terms" }

func TestAnEntryThatPanicsOnlyKeepsItselfOutOfTheIndex(t *testing.T) {
	u := newUnheard(t)
	snippet.RegisterSnippet(&brokenTerm{})
	u.must(migrate.Tables(u.db, &brokenTerm{}))
	for i, words := range []brokenText{"fog", "", "rain"} {
		u.must(u.db.Create(&brokenTerm{Name: fmt.Sprint("Term ", i), Words: words}).Error)
	}
	for name, build := range map[string]func(context.Context) error{"a refresh": u.indexer.Refresh, "the first time": u.indexer.Rebuild} {
		if err := build(t.Context()); err == nil || strings.Count(err.Error(), "no words") != 1 {
			t.Errorf("%s: the error is %v", name, err)
		}
		var indexed []string
		u.must(u.db.Model(&search.ContentIndex{}).Where("content_type = ?", "snippet:broken_terms").Order("title").Pluck("title", &indexed).Error)
		if !slices.Equal(indexed, []string{"Term 0", "Term 2"}) {
			t.Errorf("%s: the index has %q", name, indexed)
		}
	}
}

// The index is also built at the start of a program, which must not end because of one page.
func TestAPageThatPanicsOnlyKeepsItselfOutOfTheIndex(t *testing.T) {
	u := newUnheard(t)
	page.RegisterPageType(&brokenPage{})
	u.must(page.MigrateExtras(u.db))
	for i, words := range []brokenText{"fog", "", "rain"} {
		p := &brokenPage{Words: words}
		p.Title, p.Slug = fmt.Sprint("Page ", i), fmt.Sprint("page-", i)
		u.must(u.CreatePage(t.Context(), u.root, p))
	}
	for name, build := range map[string]func(context.Context) error{"a refresh": u.indexer.Refresh, "the first time": u.indexer.Rebuild} {
		if err := build(t.Context()); err == nil || strings.Count(err.Error(), "no words") != 1 {
			t.Errorf("%s: the error is %v", name, err)
		}
		var indexed []string
		u.must(u.db.Model(&search.ContentIndex{}).Where("content_type = ?", "idx.BrokenPage").Order("title").Pluck("title", &indexed).Error)
		if !slices.Equal(indexed, []string{"Page 0", "Page 2"}) {
			t.Errorf("%s: the index has %q", name, indexed)
		}
	}
}
