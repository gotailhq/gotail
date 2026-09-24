package admin

import (
	"context"

	"github.com/gotailhq/gotail/core/search"
)

// Keeping the search index current for the content the admin writes.
//
// Pages need nothing here: every page write goes through page.Store, which runs
// hooks, so the app registers one hook and every save is indexed — the admin's
// and a project's own. Snippets, settings, images and documents have no such
// common path (each handler writes its own table), so each handler that changes
// content calls one of these when it succeeds.
//
// All of them are best effort: a stale search index is a smaller problem than a
// save that reported failure after it had already committed, so a failure is
// logged and the request goes on succeeding.

func (s *Server) searchIndex(ctx context.Context, fn func(*search.Indexer) error) {
	if s.search == nil {
		return
	}
	if err := fn(s.search); err != nil {
		s.logf("search: %v", err)
	}
}

// searchSnippet re-indexes one snippet row after it was saved.
func (s *Server) searchSnippet(ctx context.Context, table string, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.IndexSnippet(ctx, table, id) })
}

// searchSnippetRemoved drops a deleted snippet from the index. It does not go
// through IndexSnippet: the row is gone, and reading it to find that out would
// be a query per delete.
func (s *Server) searchSnippetRemoved(ctx context.Context, table string, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.SnippetKey(table), id) })
}

// searchSetting re-indexes a setting type's row after it was saved.
func (s *Server) searchSetting(ctx context.Context, table string) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.IndexSetting(ctx, table) })
}

// searchImage re-indexes one image after it was saved.
func (s *Server) searchImage(ctx context.Context, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.IndexImage(ctx, id) })
}

// searchImageRemoved drops a deleted image from the index.
func (s *Server) searchImageRemoved(ctx context.Context, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.MediaImageKey, id) })
}

// searchDocument re-indexes one document after it was saved.
func (s *Server) searchDocument(ctx context.Context, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.IndexDocument(ctx, id) })
}

// searchDocumentRemoved drops a deleted document from the index.
func (s *Server) searchDocumentRemoved(ctx context.Context, id uint) {
	s.searchIndex(ctx, func(x *search.Indexer) error { return x.Remove(ctx, search.MediaDocumentKey, id) })
}
