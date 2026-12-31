package admin

import (
	"context"

	"gotail.org/core/page"
	"gotail.org/core/search"
)

// The search hears of pages, images and documents through their hooks, see Indexer.Watch. GORM tells
// nobody about snippets and settings, so their handlers call these. A failure is only logged, because the
// content is already saved.

func (s *Server) changed(ctx context.Context, fn func(*search.Indexer) error) {
	s.Pages.ReloadSites(ctx) // visitors see it at once
	if s.Search == nil {
		return
	}
	if err := fn(s.Search); err != nil {
		s.logf("search: %v", err)
	}
}

func (s *Server) searchPages(ctx context.Context) {
	s.changed(ctx, func(x *search.Indexer) error {
		return x.AddressesChanged(ctx, &page.BasePage{Path: page.RootPath})
	})
}

func (s *Server) searchSnippet(ctx context.Context, table string, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.IndexSnippet(ctx, table, id) })
}

func (s *Server) searchSetting(ctx context.Context, table string) {
	s.changed(ctx, func(x *search.Indexer) error { return x.IndexSetting(ctx, table) })
}

func (s *Server) searchRemoved(ctx context.Context, key string, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.Remove(ctx, key, id) })
}
