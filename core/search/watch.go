package search

import (
	"context"
	"errors"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/logs"
	"gotail.org/internal/sectionctx"
)

// Watch indexes pages, images and documents through their hooks until ctx ends, whichever code changes them. For snippets and settings there
// is RowsChanged. Raw SQL waits for Refresh.
func (x *Indexer) Watch(ctx context.Context) {
	do := func(what string, work func() error) error {
		if ctx.Err() != nil {
			return nil // the hooks are process-wide, and outlive the app
		}
		if err := work(); err != nil {
			logs.Default().Error("gotail: "+what, "error", err)
		}
		return nil
	}
	index := func(ctx context.Context, p *page.BasePage) error {
		var ids []uint
		for _, p := range sectionctx.Step(ctx, p) {
			ids = append(ids, p.ID)
		}
		return do("indexing pages for search", func() error {
			if sectionctx.IsBack(ctx) {
				return x.indexBack(ctx, ids)
			}
			return x.indexStored(ctx, ids)
		})
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	hooks.AfterUpdate(index)
	hooks.AfterUnpublish(index)
	hooks.AfterMove(func(ctx context.Context, p *page.BasePage, _, _ string) error {
		return do("indexing the pages below a moved page", func() error { return x.AddressesChanged(ctx, p) })
	})
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		return do("dropping pages from the search index", func() error {
			gone := map[string][]uint{}
			for _, p := range sectionctx.Step(ctx, p) {
				if !p.DeletedAt.Valid || x.beside() == nil { // in the trash bin it keeps its entry, for when it comes back
					gone[p.ContentType] = append(gone[p.ContentType], p.ID)
				}
			}
			return x.removeAll(ctx, gone)
		})
	})

	// Both read the row again. One that is deleted is not there any more, so it leaves the index.
	image := func(ctx context.Context, img *media.Image) error {
		return do("indexing an image for search", func() error {
			var ids []uint
			for _, img := range sectionctx.Step(ctx, img) {
				ids = append(ids, img.ID)
			}
			return x.indexRows(ctx, images(), ids...)
		})
	}
	document := func(ctx context.Context, doc *media.Document) error {
		return do("indexing a document for search", func() error {
			var ids []uint
			for _, doc := range sectionctx.Step(ctx, doc) {
				ids = append(ids, doc.ID)
			}
			return x.indexRows(ctx, documents(), ids...)
		})
	}
	hooks.AfterSave(image)
	hooks.AfterDelete(image)
	hooks.AfterSave(document)
	hooks.AfterDelete(document)
}

// Fill indexes all content, unless that was finished once with this backend.
func (x *Indexer) Fill(ctx context.Context) error {
	built, err := x.Built(ctx)
	if err != nil || built {
		return err
	}
	var n int64
	mark := x.mark()
	err = x.db.WithContext(ctx).Model(&mark).Where("content_type = ? AND type_label = ?", mark.ContentType, mark.TypeLabel).Count(&n).Error
	if err != nil {
		return err
	}
	if n == 0 || x.builtIn() == nil {
		return x.Rebuild(ctx)
	}
	err = x.Refresh(ctx) // which reads what was made with other rules, and visitors can search meanwhile
	if ctx.Err() != nil {
		return err
	}
	return errors.Join(err, x.db.WithContext(ctx).Model(&ContentIndex{}).Where("content_type = ?", builtKey).UpdateColumn("state", x.rules()[""]).Error)
}
