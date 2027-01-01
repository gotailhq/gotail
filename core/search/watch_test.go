package search_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// countingBackend counts what is written to the index, which takes long for each time.
type countingBackend struct {
	search.SearchBackend
	writes int
}

func (b *countingBackend) Index(ctx context.Context, entries ...search.Entry) error {
	b.writes++
	return b.SearchBackend.Index(ctx, entries...)
}

func (b *countingBackend) Remove(ctx context.Context, contentType string, ids ...uint) error {
	b.writes++
	return b.SearchBackend.Remove(ctx, contentType, ids...)
}

func TestASectionLeavesTheIndexAndComesBackInOneStep(t *testing.T) {
	defer hooks.Reset()
	page.ResetPageTypes()
	page.RegisterPageType(&idxPage{})
	trash.UseDefault(true)
	defer trash.UseDefault(false)
	ctx, db := t.Context(), testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &search.ContentIndex{}, &trash.Entry{})
	if err := errors.Join(page.MigrateExtras(db), db.Exec("CREATE TABLE gotail_redirects (page_id bigint)").Error); err != nil {
		t.Fatal(err)
	}
	store := page.NewStore(db)
	backend := &countingBackend{SearchBackend: search.NewSimpleBackend(db)}
	indexer := search.NewIndexer(store, backend)
	indexer.Watch(ctx)

	root, err := store.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	create := func(parent *page.BasePage, slug string) *idxPage {
		t.Helper()
		p := &idxPage{Subtitle: "Harbour"}
		p.Title, p.Slug = slug, slug
		if err := store.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	section := create(root, "section")
	for i := range 4 {
		p := create(section.GetBasePage(), fmt.Sprint("page-", i))
		if i > 1 {
			if err := store.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	found := func(want ...string) {
		t.Helper()
		hits, err := indexer.Search(ctx, "harbour", search.SearchOptions{})
		titles := []string{}
		for _, hit := range hits {
			titles = append(titles, fmt.Sprint(hit.Title, " ", hit.Live))
		}
		slices.Sort(titles)
		if err != nil || !slices.Equal(titles, want) {
			t.Errorf("the search finds %q (%v), want %q", titles, err, want)
		}
	}
	found("page-0 false", "page-1 false", "page-2 true", "page-3 true", "section false")

	var signals []string
	hooks.AfterDelete(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	hooks.AfterSave(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	hooks.AfterPublish(func(ctx context.Context, p *idxPage) error {
		signals = append(signals, p.Slug)
		if p.Slug != "page-3" {
			return nil
		}
		p.Title = "changed by the signal"
		return store.Publish(ctx, p)
	})
	hooks.AfterUpdate(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	backend.writes = 0
	if err := store.DeletePage(ctx, section.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	found()
	if backend.writes != 1 {
		t.Errorf("deleting a section writes to the index %d times", backend.writes)
	}
	var e trash.Entry
	if err := db.Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	backend.writes = 0
	if _, err := store.RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	found("changed by the signal true", "page-0 false", "page-1 false", "page-2 true", "section false")
	if backend.writes != 2 { // with that of the signal
		t.Errorf("restoring a section writes to the index %d times", backend.writes)
	}
	pages := []string{"section", "page-0", "page-1", "page-2", "page-3"}
	if want := append(append(slices.Clone(pages), pages...), "page-3"); !slices.Equal(signals, want) {
		t.Errorf("the project gets the signals %q, want %q", signals, want)
	}
}

// idxPhoto and idxPaper are models of a project with tables of their own.
type (
	idxPhoto struct{ media.Image }
	idxPaper struct{ media.Document }
)

func (idxPhoto) TableName() string { return "idx_photos" }
func (idxPaper) TableName() string { return "idx_papers" }

const svg = `<svg xmlns="http://www.w3.org/2000/svg"/>`

func TestTheSearchHearsWhatCodeDoesWithPicturesAndDocuments(t *testing.T) {
	defer hooks.Reset()
	media.RegisterImageModel(&idxPhoto{})
	media.RegisterDocumentModel(&idxPaper{})
	trash.UseDefault(true)
	defer func() { media.RegisterImageModel(nil); media.RegisterDocumentModel(nil); trash.UseDefault(false) }()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// open is a program without pages.
	open := func(ctx context.Context) (*gorm.DB, func(when string, want ...string)) {
		db := testutil.NewTestDB(t, &page.BasePage{}, &idxPhoto{}, &idxPaper{}, &media.StoredRendition{}, &media.FormerFile{}, &search.ContentIndex{}, &trash.Entry{})
		media.NewStore(db, media.NewLocalBackend(t.TempDir()))
		backends := backendsOf(t, db)
		indexer := search.NewIndexer(page.NewStore(db), backends[len(backends)-1])
		indexer.Watch(ctx)
		return db, func(when string, want ...string) {
			t.Helper()
			hits, err := indexer.Search(t.Context(), "harbour", search.SearchOptions{})
			var titles []string
			for _, hit := range hits {
				titles = append(titles, hit.Title)
			}
			slices.Sort(titles)
			if err != nil || !slices.Equal(titles, want) {
				t.Errorf("%s the search finds %q (%v), want %q", when, titles, err, want)
			}
		}
	}
	ctx, end := context.WithCancel(t.Context())
	defer end()
	db, finds := open(ctx)
	another, anotherFinds := open(t.Context()) // in the same process, with the same IDs
	must(another.Create(&idxPhoto{media.Image{Title: "Harbour master", Upload: strings.NewReader(svg)}}).Error)
	must(another.Create(&idxPaper{media.Document{Title: "Harbour rules", Upload: strings.NewReader("No swimming")}}).Error)

	photo, paper := &idxPhoto{}, &idxPaper{}
	for _, thing := range []struct {
		row    any
		title  *string
		upload *io.Reader
		file   string
	}{{photo, &photo.Title, &photo.Upload, svg}, {paper, &paper.Title, &paper.Upload, "Fish"}} {
		save := func(db *gorm.DB, title string) error {
			*thing.title, *thing.upload = title, strings.NewReader(thing.file)
			return db.Save(thing.row).Error
		}
		must(save(db, "Harbour quay"))
		finds("when it is new,", "Harbour quay")
		must(save(db, "Harbour pier"))
		finds("with another file", "Harbour pier")
		must(db.Delete(thing.row).Error)
		finds("after it was deleted")
		must(db.Unscoped().Model(thing.row).Update("deleted_at", nil).Error)
		finds("when it is back,", "Harbour pier")

		must(db.Transaction(func(tx *gorm.DB) error { return save(tx, "Harbour fog") }))
		finds("after a transaction", "Harbour fog")
		for _, do := range []func(tx *gorm.DB) error{
			func(tx *gorm.DB) error { return save(tx, "Harbour rain") },
			func(tx *gorm.DB) error { return tx.Delete(thing.row).Error },
		} {
			changedMyMind := errors.New("changed my mind")
			if err := db.Transaction(func(tx *gorm.DB) error { return cmp.Or(do(tx), changedMyMind) }); err != changedMyMind {
				t.Fatal(err)
			}
			finds("after a transaction that was taken back", "Harbour fog")
		}
		must(db.Unscoped().Delete(thing.row).Error)
		finds("after it was deleted for good")
	}
	anotherFinds("in another program", "Harbour master", "Harbour rules")

	end()
	must(db.Create(&idxPhoto{media.Image{Title: "Harbour light", Upload: strings.NewReader(svg)}}).Error)
	finds("after its end")
}

// It can add an alt text with plain GORM, which sends no other signal, and to each one of a list.
func TestTheSearchReadsAPictureAfterTheSignalOfTheProject(t *testing.T) {
	defer hooks.Reset()
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &search.ContentIndex{})
	media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	hooks.AfterSave(func(_ context.Context, img *media.Image) error {
		return db.Model(img).Update("alt_text", "A lighthouse in the "+img.Title).Error
	})
	indexer := search.NewIndexer(page.NewStore(db), search.NewSimpleBackend(db))
	indexer.Watch(t.Context())
	pictures := []media.Image{{Title: "north", Upload: strings.NewReader(svg)}, {Title: "south", Upload: strings.NewReader(svg)}}
	if err := db.Create(&pictures).Error; err != nil {
		t.Fatal(err)
	}
	if hits, err := indexer.Search(t.Context(), "lighthouse", search.SearchOptions{}); err != nil || len(hits) != 2 {
		t.Errorf("the search finds %+v, %v", hits, err)
	}
}
