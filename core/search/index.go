package search

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/internal/changes"
	"gotail.org/internal/logs"
	"gotail.org/internal/txctx"
)

// Indexer keeps a backend in step with the content, and searches it.
type Indexer struct {
	db        *gorm.DB
	backend   SearchBackend
	pageStore *page.Store
	isBeside  bool // the index is in the database of the content
	rules     func() map[string]int64

	catching sync.Mutex
	caughtUp int64 // the number of changes that the index knows of
}

// NewIndexer builds an indexer that reads the pages of store, and all else from the same
// database, and feeds backend.
func NewIndexer(store *page.Store, backend SearchBackend) *Indexer {
	x := &Indexer{db: store.DB(), backend: backend, pageStore: store, rules: sync.OnceValue(rulesOfProject)}
	if own := x.builtIn(); own != nil {
		content, err := x.db.DB()
		index, failed := own.db.DB()
		x.isBeside = err == nil && failed == nil && content == index
	}
	return x
}

// beside returns the backend if it is one of GoTail's with its table beside the content, so that one query can ask for both, or nil.
func (x *Indexer) beside() *SimpleBackend {
	if x.isBeside {
		return x.builtIn()
	}
	return nil
}

// Backend returns the backend the indexer writes to.
func (x *Indexer) Backend() SearchBackend { return x.backend }

// Search asks the backend, and adds the address and the site that each page has now.
func (x *Indexer) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	x.noticeOthers(ctx)
	opts.hidesTrash = x.isBeside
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
		if p, isThere := pages[found[i].ID]; found[i].Page && isThere {
			found[i].URL, found[i].Site, found[i].Live = p.URL(), p.Site(), p.Live
		}
	}
	return slices.DeleteFunc(found, func(r SearchResult) bool { // a backend of the project may not have heard of every change
		p, isThere := pages[r.ID]
		return r.Page && (!isThere || opts.Live && !p.Live)
	}), nil
}

// RowsChanged hears of rows of a snippet, a setting, an image or a document that are stored or gone.
func (x *Indexer) RowsChanged(ctx context.Context, tableName string, ids []uint) error {
	t, ok := tableOf(tableName)
	if !ok {
		return nil
	}
	if t.isSetting {
		ids = []uint{settingID}
	}
	return x.indexRows(ctx, t, ids...)
}

// noticeOthers brings the index in step when pages have changed. For what this program changes the signals have done that already, but
// they do not come from another one. Whoever searches while the index catches up does not wait for it.
func (x *Indexer) noticeOthers(ctx context.Context) {
	n, err := changes.Of(x.db.WithContext(ctx), changes.Pages)
	if err != nil || !x.catching.TryLock() {
		return
	}
	defer x.catching.Unlock()
	if n == x.caughtUp {
		return
	}
	if isBuilt, err := x.Built(ctx); err != nil || !isBuilt { // Fill is at work
		return
	}
	if err := x.Refresh(context.WithoutCancel(ctx)); err != nil { // one text that cannot be indexed must not end every search
		logs.Default().Error("gotail: bringing the search index in step", "error", err)
	}
	x.caughtUp = n
}

// Index writes objects into the index. It removes those without any text.
func (x *Indexer) Index(ctx context.Context, entries ...Entry) error {
	var failed []error
	for _, e := range entries {
		if e.isEmpty() {
			failed = append(failed, x.backend.Remove(ctx, e.Type, e.ID))
		}
	}
	entries = slices.DeleteFunc(slices.Clone(entries), Entry.isEmpty)
	for i := range entries {
		entries[i].state += x.rules()[entries[i].Type] // so that Refresh reads again what was made with others
	}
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
	return ContentIndex{ContentType: builtKey, ObjectID: 1, TypeLabel: fmt.Sprintf("%T", x.backend), State: x.rules()[""]}
}

// Built reports whether Rebuild has finished once with this backend, and with the same fields in the search as now.
func (x *Indexer) Built(ctx context.Context) (bool, error) {
	var n int64
	mark := x.mark()
	err := x.db.WithContext(ctx).Model(&mark).Where("content_type = ? AND type_label = ? AND COALESCE(state, 0) = ?", mark.ContentType, mark.TypeLabel, mark.State).Count(&n).Error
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
	err := x.catchUp(ctx, nil)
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
	return x.indexStored(ctx, []uint{p.ID})
}

func (x *Indexer) indexStored(ctx context.Context, ids []uint) error {
	store, db := x.pageStore, txctx.From(ctx, x.db)
	if txctx.Has(ctx) {
		store = page.NewStore(db)
	}
	return inPortions(ids, func(some []uint) error {
		found, err := store.GetPages(ctx, some)
		if err != nil {
			return unread{err}
		}
		var pages []page.BasePage
		for _, id := range some {
			if p, ok := found[id]; ok { // or somebody has deleted it since
				pages = append(pages, p)
			}
		}
		if len(pages) == 0 {
			return nil
		}
		return x.indexPages(ctx, db, pages)
	})
}

// indexBack is indexStored for pages that come out of the trash bin. They have kept their entries, so nobody has to read their texts again.
func (x *Indexer) indexBack(ctx context.Context, ids []uint) error {
	backend := x.beside()
	if backend == nil {
		return x.indexStored(ctx, ids)
	}
	var failed []error
	for some := range slices.Chunk(ids, 1000) { // a statement holds a limited number of values
		stored, err := storedPages(txctx.From(ctx, x.db).WithContext(ctx).Where("id IN ?", some))
		if err != nil {
			return err
		}
		var kept []ContentIndex
		if err := backend.conn(ctx).Select("content_type", "object_id", "live", "state").Where("page AND object_id IN ?", some).Find(&kept).Error; err != nil {
			return fmt.Errorf("search: reading the index: %w", err)
		}
		entries := make(map[uint]ContentIndex, len(kept))
		for _, e := range kept {
			entries[e.ObjectID] = e
		}
		var others []uint
		turned := map[bool][]uint{} // online before and not any more, or the other way round
		for _, p := range stored {
			switch e := entries[p.ObjectID]; {
			case e.ContentType != p.ContentType || e.State != p.State+x.rules()[p.ContentType]:
				others = append(others, p.ObjectID)
			case e.Live != p.Live:
				turned[p.Live] = append(turned[p.Live], p.ObjectID)
			}
		}
		for isLive, ids := range turned {
			failed = append(failed, backend.conn(ctx).Model(&ContentIndex{}).Where("page AND object_id IN ?", ids).UpdateColumn("live", isLive).Error)
		}
		failed = append(failed, x.indexStored(ctx, others))
	}
	return errors.Join(failed...)
}

// unread is an error of the database. What comes after it could not be read either.
type unread struct{ error }

func (e unread) Unwrap() error { return e.error }

// inPortions indexes some of the content at a time. When a type of the project panics, which nobody else would catch at the start or in
// a job, only the page or entry that does so stays out of the index. One of them is enough for the log.
func inPortions(ids []uint, index func(some []uint) error) error {
	var failed []error
	for some := range slices.Chunk(ids, 200) {
		err, isPanic := survive(func() error { return index(some) })
		if isPanic && len(some) > 1 {
			err = nil
			for _, id := range some {
				alone, _ := survive(func() error { return index([]uint{id}) })
				err = cmp.Or(err, alone)
			}
		}
		failed = append(failed, err)
		if errors.As(err, new(unread)) {
			break
		}
	}
	return errors.Join(failed...)
}

func survive(do func() error) (err error, isPanic bool) {
	defer func() {
		if v := recover(); v != nil {
			err, isPanic = fmt.Errorf("search: panic: %v\n%s", v, debug.Stack()), true
		}
	}()
	return do(), false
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
	if x.builtIn() != nil {
		return nil
	}
	return x.IndexPagesBelow(ctx, below)
}

// builtIn returns the backend if it is one of GoTail's, or nil.
func (x *Indexer) builtIn() *SimpleBackend {
	switch b := x.backend.(type) {
	case *SimpleBackend:
		return b
	case *PostgresFTSBackend:
		return &b.SimpleBackend
	}
	return nil
}

func (x *Indexer) IndexImage(ctx context.Context, id uint) error {
	return x.indexRows(ctx, images(), id)
}

func (x *Indexer) IndexDocument(ctx context.Context, id uint) error {
	return x.indexRows(ctx, documents(), id)
}
