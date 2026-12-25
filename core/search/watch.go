package search

import (
	"context"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/internal/logs"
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
		return do("indexing a page for search", func() error { return x.IndexPage(ctx, p) })
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	hooks.AfterUnpublish(index)
	hooks.AfterMove(func(ctx context.Context, p *page.BasePage, _, _ string) error {
		return do("indexing the pages below a moved page", func() error { return x.AddressesChanged(ctx, p) })
	})
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		if p.ContentType == "" || p.ID == 0 {
			return nil
		}
		return do("dropping a page from the search index", func() error { return x.Remove(ctx, p.ContentType, p.ID) })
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
