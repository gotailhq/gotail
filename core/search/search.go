// Package search provides full-text search over content.
// The portable backend works on any GORM dialector (SQLite in tests); the
// Postgres FTS backend is isolated for production use.
package search

import "context"

// SearchBackend indexes and queries searchable content.
type SearchBackend interface {
	Index(ctx context.Context, contentType string, id uint, data map[string]interface{}) error
	Remove(ctx context.Context, contentType string, id uint) error
	Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error)
	RebuildIndex(ctx context.Context) error
}

// SearchOptions controls a search request.
type SearchOptions struct {
	ContentTypes []string // Filter by type
	Limit        int
	Offset       int
	Fuzzy        bool
}

// SearchResult is one hit from the search backend. It carries what a result
// list shows and what a click needs, and nothing else: the caller resolves the
// object itself when it needs more.
type SearchResult struct {
	ContentType string
	ID          uint
	Title       string
	Snippet     string // excerpt of the body around the match
	Score       float64
	// URL is the object's public URL, for the types that have one. It is not
	// the admin's own link to the object; the admin builds that from the type
	// and the id.
	URL string
	// TypeLabel names the content type for a reader: "Page", "Snippet: Authors".
	TypeLabel string
	// Page marks a page, the only type whose result says whether it is live.
	Page bool
	// Live is a page's publish state; meaningful only when Page is set.
	Live bool
}
