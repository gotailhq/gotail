package search

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

// Indexer keeps the content index in step with the content.
type Indexer struct {
	db         *gorm.DB
	backend    SearchBackend
	pageStore  *page.Store
	mediaStore *media.Store
}

// NewIndexer builds an indexer over db that feeds backend.
func NewIndexer(db *gorm.DB, backend SearchBackend) *Indexer {
	return &Indexer{
		db:         db,
		backend:    backend,
		pageStore:  page.NewStore(db),
		mediaStore: media.NewStore(db, media.NewLocalBackend("")),
	}
}

// DB returns the database.
func (x *Indexer) DB() *gorm.DB { return x.db }

// Backend returns the backend the indexer writes to.
func (x *Indexer) Backend() SearchBackend { return x.backend }

// Entry is one searchable object: its text, and what the admin shows next to it.
type Entry struct {
	// Type keys the object: a page content type ("models.HomePage"), "snippet:authors",
	// "media:image", "media:document" or "setting:site_settings".
	Type  string
	ID    uint
	Title string
	// Body is the object's searchable text without its title.
	Body string
	// Path is the object's public URL, for the types that have one.
	Path string
	// TypeLabel names the type for a reader, e.g. "Page".
	TypeLabel string
	// Page marks a page, the only type that can be live or a draft.
	Page bool
	// Live is a page's publish state.
	Live bool
	// HasLive says that Live is meaningful for this object.
	HasLive bool
}

// Index writes one object into the index. An entry with no text is skipped.
func (x *Indexer) Index(ctx context.Context, e Entry) error {
	if x.backend == nil {
		return nil
	}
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

// Remove drops an object from the index.
func (x *Indexer) Remove(ctx context.Context, contentType string, id uint) error {
	if x.backend == nil {
		return nil
	}
	return x.backend.Remove(ctx, contentType, id)
}

// Rebuild empties the content index and indexes the content again.
func (x *Indexer) Rebuild(ctx context.Context) error {
	if x.backend == nil {
		return nil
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
	// Goes last: PostgresFTSBackend copies from content_index.
	return x.backend.RebuildIndex(ctx)
}

// IndexPage indexes the stored page p, whose unpublished changes stay out of the index.
func (x *Indexer) IndexPage(ctx context.Context, p *page.BasePage) error {
	if p == nil || p.ID == 0 {
		return nil
	}
	base, err := x.pageStore.GetPage(ctx, p.ID)
	if errors.Is(err, page.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("search: reading page %d: %w", p.ID, err)
	}
	return x.indexPage(ctx, base)
}

func (x *Indexer) indexPage(ctx context.Context, base *page.BasePage) error {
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
		// The row may have been indexed before it was emptied.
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
			// The row may have been indexed before it was deleted.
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

// indexPages indexes the pages of every type that has fields of its own.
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
			if errors.Is(err, page.ErrNotFound) {
				continue // deleted between the listing and the read
			}
			if err != nil {
				return fmt.Errorf("reading page %d: %w", id, err)
			}
			if err := x.indexPage(ctx, base); err != nil {
				return err
			}
		}
	}
	return nil
}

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

func (x *Indexer) indexSettings(ctx context.Context) error {
	for _, reg := range setting.AllSettings() {
		if err := x.IndexSetting(ctx, reg.Proto.TableName()); err != nil {
			return err
		}
	}
	return nil
}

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

func (x *Indexer) viewIDs(ctx context.Context, view string) ([]uint, error) {
	var ids []uint
	sql := fmt.Sprintf("SELECT id FROM %s", quoteIdent(x.db, view))
	if err := x.db.WithContext(ctx).Raw(sql).Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("listing %s: %w", view, err)
	}
	return ids, nil
}

// quoteIdent quotes a name without escaping it: use registry names, never request data.
func quoteIdent(db *gorm.DB, name string) string {
	if db != nil && db.Dialector.Name() == "postgres" {
		return `"` + name + `"`
	}
	return "`" + name + "`"
}
