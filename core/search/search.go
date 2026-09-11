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

// SearchResult is one hit from the search backend.
type SearchResult struct {
	ContentType string
	ID          uint
	Title       string
	Snippet     string // Highlighted excerpt
	Score       float64
	URL         string
}
