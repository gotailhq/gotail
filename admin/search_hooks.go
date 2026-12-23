package admin

import (
	"context"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/search"
)

// page.Store does this for pages. Snippets, settings, images and documents have no common
// save path, so their handlers call these. A failure is only logged, because the content is
// already saved.

func (s *Server) changed(ctx context.Context, fn func(*search.Indexer) error) {
	s.pages.ReloadSites(ctx) // visitors see it at once
	if s.search == nil {
		return
	}
	if err := fn(s.search); err != nil {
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

func (s *Server) searchSnippetRemoved(ctx context.Context, table string, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.SnippetKey(table), id) })
}

func (s *Server) searchSetting(ctx context.Context, table string) {
	s.changed(ctx, func(x *search.Indexer) error { return x.IndexSetting(ctx, table) })
}

func (s *Server) searchImage(ctx context.Context, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.IndexImage(ctx, id) })
}

func (s *Server) searchImageRemoved(ctx context.Context, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.MediaImageKey, id) })
}

func (s *Server) searchDocument(ctx context.Context, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.IndexDocument(ctx, id) })
}

func (s *Server) searchDocumentRemoved(ctx context.Context, id uint) {
	s.changed(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.MediaDocumentKey, id) })
}
