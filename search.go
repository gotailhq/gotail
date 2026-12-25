package gotail

import (
	"context"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/search"
)

// Search finds content, for a search page of your own. Everything saved in the admin and
// every page is indexed already; index what else your own code saves with its Index.
func (a *App) Search() *search.Indexer { return a.search }

// watchContentForSearch indexes pages through the page hooks, so a page saved by any code
// is indexed. The admin's handlers index the other content types themselves.
func (a *App) watchContentForSearch() {
	do := func(what string, work func() error) error {
		if a.closed.Load() {
			return nil // the hooks are process-wide, and outlive the app
		}
		if err := work(); err != nil {
			a.logger.Error("gotail: "+what, "error", err)
		}
		return nil
	}
	index := func(ctx context.Context, p *page.BasePage) error {
		return do("indexing a page for search", func() error { return a.search.IndexPage(ctx, p) })
	}
	hooks.AfterSave(index)
	hooks.AfterPublish(index)
	hooks.AfterUnpublish(index)
	hooks.AfterMove(func(ctx context.Context, p *page.BasePage, _, _ string) error {
		return do("indexing the pages below a moved page", func() error { return a.search.AddressesChanged(ctx, p) })
	})
	hooks.AfterDelete(func(ctx context.Context, p *page.BasePage) error {
		if p.ContentType == "" || p.ID == 0 {
			return nil
		}
		return do("dropping a page from the search index", func() error { return a.search.Remove(ctx, p.ContentType, p.ID) })
	})
}

// rebuildSearchIndex indexes all content, unless that was finished once with this backend.
func (a *App) rebuildSearchIndex() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	built, err := a.search.Built(ctx)
	if err == nil && !built {
		err = a.search.Rebuild(ctx)
	}
	if err != nil {
		a.logger.Error("gotail: building the search index", "error", err)
	}
}
