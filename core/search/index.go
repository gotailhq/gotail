package search

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/lookup"
	"gotail.org/internal/txctx"
)

// Indexer keeps a backend in step with the content, and searches it.
type Indexer struct {
	db        *gorm.DB
	backend   SearchBackend
	pageStore *page.Store
}

// NewIndexer builds an indexer that reads the pages of store, and all else from the same
// database, and feeds backend.
func NewIndexer(store *page.Store, backend SearchBackend) *Indexer {
	return &Indexer{db: store.DB(), backend: backend, pageStore: store}
}

// Backend returns the backend the indexer writes to.
func (x *Indexer) Backend() SearchBackend { return x.backend }

// Search asks the backend, and adds the address and the site that each page has now.
func (x *Indexer) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	found, err := x.backend.Search(ctx, query, opts)
	if err != nil {
		return nil, err
	}
	var ids []uint
	for _, r := range found {
		if r.Page {
			ids = append(ids, r.ID)
		}
	}
	pages, err := x.pageStore.Places(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for i := range found {
		if found[i].Page {
			p := pages[found[i].ID]
			found[i].URL, found[i].Site = p.URL(), p.Site()
		}
	}
	return found, nil
}

// Index writes objects into the index. It removes those without any text.
func (x *Indexer) Index(ctx context.Context, entries ...Entry) error {
	var failed []error
	empty := func(e Entry) bool { return strings.TrimSpace(e.Title) == "" && strings.TrimSpace(e.Body) == "" }
	for _, e := range entries {
		if empty(e) {
			failed = append(failed, x.backend.Remove(ctx, e.Type, e.ID))
		}
	}
	entries = slices.DeleteFunc(slices.Clone(entries), empty)
	err := x.backend.Index(ctx, entries...)
	if err != nil && len(entries) > 1 && ctx.Err() == nil {
		err = nil
		for _, e := range entries { // one of them is to blame
			failed = append(failed, x.backend.Index(ctx, e))
		}
	}
	return errors.Join(append(failed, err)...)
}

func (x *Indexer) Remove(ctx context.Context, contentType string, ids ...uint) error {
	return x.backend.Remove(ctx, contentType, ids...)
}

// builtKey marks a finished index in the table of the built-in backends, whichever is used.
const builtKey = "gotail:built"

func (x *Indexer) mark() ContentIndex {
	return ContentIndex{ContentType: builtKey, ObjectID: 1, TypeLabel: fmt.Sprintf("%T", x.backend)}
}

// Built reports whether Rebuild has finished once with this backend.
func (x *Indexer) Built(ctx context.Context) (bool, error) {
	var n int64
	mark := x.mark()
	err := x.db.WithContext(ctx).Model(&mark).Where("content_type = ? AND type_label = ?", mark.ContentType, mark.TypeLabel).Count(&n).Error
	return n > 0, err
}

// Rebuild empties the index and indexes all content again. An object that cannot be indexed
// is part of the error, but does not stop the rest.
func (x *Indexer) Rebuild(ctx context.Context) error {
	if err := x.db.WithContext(ctx).Where("content_type = ?", builtKey).Delete(&ContentIndex{}).Error; err != nil {
		return err
	}
	if err := x.backend.Clear(ctx); err != nil {
		return err
	}
	err := errors.Join(x.IndexPages(ctx), x.indexSnippets(ctx), x.indexSettings(ctx),
		x.indexRows(ctx, media.NewImage(), func(row any) (Entry, bool) { return ImageEntry(row.(media.ImageModel)), true }),
		x.indexRows(ctx, media.NewDocument(), func(row any) (Entry, bool) { return DocumentEntry(row.(media.DocumentModel)), true }))
	if ctx.Err() != nil {
		return err
	}
	mark := x.mark()
	return errors.Join(err, x.db.WithContext(ctx).Create(&mark).Error)
}

// IndexPage indexes the stored page p, whose unpublished changes stay out of the index.
func (x *Indexer) IndexPage(ctx context.Context, p *page.BasePage) error {
	if p == nil {
		return nil
	}
	return x.indexStored(ctx, []*page.BasePage{p})
}

func (x *Indexer) indexStored(ctx context.Context, pages []*page.BasePage) error {
	store, db := x.pageStore, txctx.From(ctx, x.db)
	if txctx.Has(ctx) {
		store = page.NewStore(db)
	}
	var failed []error
	for some := range slices.Chunk(pages, 200) {
		ids := make([]uint, len(some))
		for i, p := range some {
			ids[i] = p.ID
		}
		found, err := store.GetPages(ctx, ids)
		if err == nil && len(found) > 0 { // or somebody has deleted them since
			err = x.indexPages(ctx, db, slices.Collect(maps.Values(found)))
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

func (x *Indexer) indexPages(ctx context.Context, db *gorm.DB, bases []page.BasePage) error {
	full, err := page.MaterializePages(ctx, db, bases)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	entries := make([]Entry, len(full))
	for i, p := range full {
		entries[i] = PageEntry(p.GetBasePage(), p)
	}
	return x.Index(ctx, entries...)
}

func (x *Indexer) IndexPages(ctx context.Context) error {
	return x.IndexPagesBelow(ctx, &page.BasePage{Path: page.RootPath})
}

func (x *Indexer) IndexPagesBelow(ctx context.Context, p *page.BasePage) error {
	pages, err := x.pageStore.GetDescendants(ctx, p)
	if err != nil {
		return fmt.Errorf("search: listing pages: %w", err)
	}
	var failed []error
	for some := range slices.Chunk(pages, 200) {
		failed = append(failed, x.indexPages(ctx, x.db, some))
	}
	return errors.Join(failed...)
}

// AddressesChanged is for after a move or a change of the sites. The built-in backends need
// nothing then, because Search asks for the addresses; another one may show its own.
func (x *Indexer) AddressesChanged(ctx context.Context, below *page.BasePage) error {
	switch x.backend.(type) {
	case *SimpleBackend, *PostgresFTSBackend:
		return nil
	}
	return x.IndexPagesBelow(ctx, below)
}

func (x *Indexer) indexRows(ctx context.Context, model any, entry func(row any) (Entry, bool)) error {
	rows := reflect.New(reflect.SliceOf(reflect.TypeOf(model).Elem()))
	var failed []error
	err := x.db.WithContext(ctx).Model(model).FindInBatches(rows.Interface(), 200, func(*gorm.DB, int) error {
		var entries []Entry
		for i := range rows.Elem().Len() {
			if e, ok := entry(rows.Elem().Index(i).Addr().Interface()); ok {
				entries = append(entries, e)
			}
		}
		failed = append(failed, x.Index(ctx, entries...))
		return nil
	}).Error
	if err != nil {
		err = fmt.Errorf("search: reading %T: %w", model, err)
	}
	return errors.Join(append(failed, err)...)
}

func (x *Indexer) indexSnippets(ctx context.Context) error {
	var failed []error
	for _, reg := range snippet.AllSnippets() {
		failed = append(failed, x.indexRows(ctx, reg.New(), func(row any) (Entry, bool) { return SnippetEntry(reg, row) }))
	}
	return errors.Join(failed...)
}

func (x *Indexer) indexSettings(ctx context.Context) error {
	var failed []error
	for _, reg := range setting.AllSettings() {
		failed = append(failed, x.IndexSetting(ctx, reg.Proto.TableName()))
	}
	return errors.Join(failed...)
}

// indexOne indexes the row of model with this id, or removes it when it is gone or empty.
func (x *Indexer) indexOne(ctx context.Context, model any, key string, id uint, entry func() (Entry, bool)) error {
	err := lookup.First(x.db.WithContext(ctx), model, id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("search: reading %s/%d: %w", key, id, err)
	}
	if err == nil {
		if e, ok := entry(); ok {
			return x.Index(ctx, e)
		}
	}
	return x.Remove(ctx, key, id)
}

// IndexSnippet indexes one snippet row of a registered type.
func (x *Indexer) IndexSnippet(ctx context.Context, table string, id uint) error {
	reg, ok := snippet.LookupSnippet(table)
	if !ok || id == 0 {
		return nil
	}
	row := reg.New()
	return x.indexOne(ctx, row, SnippetKey(table), id, func() (Entry, bool) { return SnippetEntry(reg, row) })
}

// IndexSetting indexes the one row of a registered setting type.
func (x *Indexer) IndexSetting(ctx context.Context, table string) error {
	reg, ok := setting.LookupSetting(table)
	if !ok {
		return nil
	}
	row := reg.New()
	if err := lookup.First(x.db.WithContext(ctx), row); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("search: reading setting %s: %w", table, err)
	}
	if e, ok := SettingEntry(reg, row); ok {
		return x.Index(ctx, e)
	}
	return x.Remove(ctx, SettingKey(table), settingID)
}

func (x *Indexer) IndexImage(ctx context.Context, id uint) error {
	row := media.NewImage()
	return x.indexOne(ctx, row, MediaImageKey, id, func() (Entry, bool) { return ImageEntry(row), true })
}

func (x *Indexer) IndexDocument(ctx context.Context, id uint) error {
	row := media.NewDocument()
	return x.indexOne(ctx, row, MediaDocumentKey, id, func() (Entry, bool) { return DocumentEntry(row), true })
}
