package search

import (
	"context"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/internal/logs"
	"gotail.org/internal/sectionctx"
)

// Watch indexes pages through the page hooks until ctx ends, so a page saved by any code is
// indexed. The admin's handlers index the other content types themselves.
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
		return do("indexing pages for search", func() error { return x.indexStored(ctx, ids) })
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
				gone[p.ContentType] = append(gone[p.ContentType], p.ID)
			}
			return x.removeAll(ctx, gone)
		})
	})
}

// Fill indexes all content, unless that was finished once with this backend.
func (x *Indexer) Fill(ctx context.Context) error {
	built, err := x.Built(ctx)
	if err != nil || built {
		return err
	}
	return x.Rebuild(ctx)
}
