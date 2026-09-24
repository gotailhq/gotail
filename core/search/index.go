package search

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

// The index behind Search: what goes into it, and what keeps it current.
//
// Search reads ContentIndex, so something has to write it, and the answer is
// "at save time, not at query time". Flattening a page into text means reading
// its extras row and turning a StreamField body — JSON — and rich text — HTML —
// into words; the same work either way, but paid once per edit here instead of
// once per keystroke. It also gives the Postgres backend something to rebuild
// itself from.
//
// Rebuild is the safety net: it runs once at startup, so a project that had
// content before search existed, or that changed a page type, or whose content
// was written by plain SQL, is corrected without anyone running a command.

// Indexer keeps the content index in step with the content. It is the writer
// half of the package: the backend reads, the indexer writes.
type Indexer struct {
	db         *gorm.DB
	backend    SearchBackend
	pageStore  *page.Store
	mediaStore *media.Store
}

// NewIndexer builds an indexer over db that feeds backend. The stores it needs
// are built here rather than taken from the caller, so the indexer works the
// same for the app's rebuild pass and for one admin save.
func NewIndexer(db *gorm.DB, backend SearchBackend) *Indexer {
	return &Indexer{
		db:         db,
		backend:    backend,
		pageStore:  page.NewStore(db),
		mediaStore: media.NewStore(db, media.NewLocalStorage("")),
	}
}

// DB exposes the database, for the admin's own queries next to the index.
func (x *Indexer) DB() *gorm.DB { return x.db }

// Backend exposes the reader half, so a caller holding the indexer can also
// query what it writes.
func (x *Indexer) Backend() SearchBackend { return x.backend }

// Entry is one searchable object: the text the index stores, plus the context
// the admin shows next to it.
type Entry struct {
	// Type keys the object: a page content type ("models.HomePage"),
	// "snippet:authors", "media:image", "media:document" or
	// "setting:site_settings". It is what a result is grouped and routed by.
	Type string
	// ID is the object's row id. A setting is a singleton, so its id is
	// whatever its row carries.
	ID    uint
	Title string
	// Body is the object's own text, flattened: every searchable field but the
	// title. See Text.
	Body string
	// Path is the object's public URL, for the types that have one. A result's
	// admin URL is not this; the admin builds that from Type and ID.
	Path string
	// TypeLabel names the type for a reader, e.g. "Page".
	TypeLabel string
	// Page marks that this is a page, which is the only type whose result
	// carries the published/draft distinction.
	Page bool
	// Live marks a published object. Only pages have the concept, and storing it
	// is what lets a result say "draft" without a second query — it is rewritten
	// on every save.
	Live bool
	// HasLive says that Live is meaningful for this object, so a reader can tell
	// an unpublished page from an image (whose Live is always false).
	HasLive bool
}

// Index writes one object into the index, replacing whatever was there for it.
// It is safe for an object that was never indexed, and safe to call twice.
func (x *Indexer) Index(ctx context.Context, e Entry) error {
	if x.backend == nil {
		return nil
	}
	// An entry with no words is not searchable; storing it would only make the
	// index bigger and every scan slower.
	if strings.TrimSpace(e.Title) == "" && strings.TrimSpace(e.Body) == "" {
		return nil
	}
	err := x.backend.Index(ctx, e.Type, e.ID, map[string]interface{}{
		"title":      e.Title,
		"body_text":  e.Body,
		"url":        e.Path,
		"type_label": e.TypeLabel,
		"page":       e.Page,
		"live":       e.HasLive && e.Live,
	})
	if err != nil {
		return fmt.Errorf("search: indexing %s/%d: %w", e.Type, e.ID, err)
	}
	return nil
}

// Remove drops an object from the index: a deleted row, or one that has stopped
// being searchable.
func (x *Indexer) Remove(ctx context.Context, contentType string, id uint) error {
	if x.backend == nil {
		return nil
	}
	return x.backend.Remove(ctx, contentType, id)
}

// Rebuild reindexes everything: every page of every registered type, every
// registered snippet and setting, and the media library. It is a full pass, not
// a diff, so it also drops what no longer exists — which is why it clears the
// table first.
func (x *Indexer) Rebuild(ctx context.Context) error {
	if x.backend == nil {
		return nil
	}
	// The backend's own rebuild goes first: the Postgres backend recreates its
	// full-text table from this one, so the index has to be whole when it runs.
	if err := x.backend.RebuildIndex(ctx); err != nil {
		return err
	}
	if err := x.db.WithContext(ctx).Where("1 = 1").Delete(&ContentIndex{}).Error; err != nil {
		return fmt.Errorf("search: clearing the index: %w", err)
	}

	for _, pass := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"pages", x.indexPages},
		{"snippets", x.indexSnippets},
		{"settings", x.indexSettings},
		{"media", x.indexMedia},
	} {
		if err := pass.run(ctx); err != nil {
			return fmt.Errorf("search: rebuilding %s: %w", pass.name, err)
		}
	}
	return nil
}

// IndexPage indexes one page, reading whatever it needs itself. It is the entry
// point for the page hooks and for code that has just saved a page.
func (x *Indexer) IndexPage(ctx context.Context, base *page.BasePage) error {
	if base == nil || base.ID == 0 {
		return nil
	}
	obj, err := page.MaterializePage(ctx, x.db, base)
	if err != nil {
		return fmt.Errorf("search: reading page %d: %w", base.ID, err)
	}
	return x.Index(ctx, PageEntry(base, obj))
}

// RemovePage drops a page from the index.
func (x *Indexer) RemovePage(ctx context.Context, contentType string, id uint) error {
	if contentType == "" {
		return nil
	}
	return x.Remove(ctx, contentType, id)
}

// IndexSnippet indexes one snippet row of a registered type.
func (x *Indexer) IndexSnippet(ctx context.Context, table string, id uint) error {
	reg, ok := snippet.LookupSnippet(table)
	if !ok || id == 0 {
		return nil
	}
	inst := reg.New()
	if err := x.db.WithContext(ctx).First(inst, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return x.Remove(ctx, snippetKey(table), id)
		}
		return fmt.Errorf("search: reading snippet %s/%d: %w", table, id, err)
	}
	entry, ok := SnippetEntry(reg, inst)
	if !ok {
		// The row has been emptied of every searchable field, so it should stop
		// matching rather than keep matching whatever it said before.
		return x.Remove(ctx, snippetKey(table), id)
	}
	return x.Index(ctx, entry)
}

// IndexSetting indexes the singleton row of a registered setting type.
func (x *Indexer) IndexSetting(ctx context.Context, table string) error {
	reg, ok := setting.LookupSetting(table)
	if !ok {
		return nil
	}
	inst := reg.New()
	if err := x.db.WithContext(ctx).First(inst).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			// A setting with no row has nothing to find; one that had a row
			// and lost it (a project clearing its settings) stops matching.
			return x.Remove(ctx, settingKey(table), 1)
		}
		return fmt.Errorf("search: reading setting %s: %w", table, err)
	}
	e, ok := SettingEntry(reg, inst)
	if !ok {
		return nil
	}
	return x.Index(ctx, e)
}

// IndexImage indexes one image record.
func (x *Indexer) IndexImage(ctx context.Context, id uint) error {
	m, err := x.mediaStore.ImageByID(ctx, id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return x.Remove(ctx, MediaImageKey, id)
		}
		return fmt.Errorf("search: reading image %d: %w", id, err)
	}
	return x.Index(ctx, ImageEntry(m))
}

// IndexDocument indexes one document record.
func (x *Indexer) IndexDocument(ctx context.Context, id uint) error {
	m, err := x.mediaStore.DocumentByID(ctx, id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return x.Remove(ctx, MediaDocumentKey, id)
		}
		return fmt.Errorf("search: reading document %d: %w", id, err)
	}
	return x.Index(ctx, DocumentEntry(m))
}

// indexPages indexes every page of every registered type that has extra fields
// of its own. A type without them is described entirely by its `pages` row and
// is reached through the view of whichever type does have them — every page row
// belongs to exactly one type, so every page is visited once.
func (x *Indexer) indexPages(ctx context.Context) error {
	for _, contentType := range page.AllPageTypes() {
		if contentType == page.RootPageContentType {
			continue
		}
		view := page.ViewName(contentType)
		if view == "" {
			continue
		}
		ids, err := x.viewIDs(ctx, view)
		if err != nil {
			return err
		}
		for _, id := range ids {
			base, err := x.pageStore.GetPage(ctx, id)
			if err != nil {
				continue // deleted between the listing and the read
			}
			if err := x.IndexPage(ctx, base); err != nil {
				return err
			}
		}
	}
	return nil
}

// indexSnippets indexes every row of every registered snippet type.
func (x *Indexer) indexSnippets(ctx context.Context) error {
	for _, reg := range snippet.AllSnippets() {
		var ids []uint
		err := x.db.WithContext(ctx).Model(reg.New()).Pluck("id", &ids).Error
		if err != nil {
			return fmt.Errorf("search: listing %s: %w", reg.Proto.TableName(), err)
		}
		for _, id := range ids {
			if err := x.IndexSnippet(ctx, reg.Proto.TableName(), id); err != nil {
				return err
			}
		}
	}
	return nil
}

// indexSettings indexes the row of every registered setting type, when it has
// one.
func (x *Indexer) indexSettings(ctx context.Context) error {
	for _, reg := range setting.AllSettings() {
		if err := x.IndexSetting(ctx, reg.Proto.TableName()); err != nil {
			return err
		}
	}
	return nil
}

// indexMedia indexes the image and document libraries: their titles, an image's
// alt text, and whatever fields a project added to its own models. Never a
// file's contents — this searches the records, not what the files hold.
func (x *Indexer) indexMedia(ctx context.Context) error {
	images, err := x.mediaStore.Images(ctx, "")
	if err != nil {
		return fmt.Errorf("reading images: %w", err)
	}
	for _, img := range images {
		if err := x.IndexImage(ctx, img.ID); err != nil {
			return err
		}
	}
	docs, err := x.mediaStore.Documents(ctx, "")
	if err != nil {
		return fmt.Errorf("reading documents: %w", err)
	}
	for _, doc := range docs {
		if err := x.IndexDocument(ctx, doc.ID); err != nil {
			return err
		}
	}
	return nil
}

// viewIDs lists the ids a page view holds.
func (x *Indexer) viewIDs(ctx context.Context, view string) ([]uint, error) {
	var ids []uint
	sql := fmt.Sprintf("SELECT id FROM %s", quoteIdent(x.db, view))
	if err := x.db.WithContext(ctx).Raw(sql).Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("listing %s: %w", view, err)
	}
	return ids, nil
}

// quoteIdent quotes a table or view name for the dialect in use. The names come
// from the page registry rather than from a request, but an unquoted identifier
// would still break on a name that happens to be a SQL keyword.
func quoteIdent(db *gorm.DB, name string) string {
	if db != nil && db.Dialector.Name() == "postgres" {
		return `"` + name + `"`
	}
	return "`" + name + "`"
}
