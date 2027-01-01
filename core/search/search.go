// Package search provides full-text search over content. SimpleBackend works on SQLite
// and PostgreSQL; PostgresFTSBackend needs PostgreSQL.
package search

import (
	"context"
	"strings"

	"gotail.org/core/page"
)

// SearchBackend stores the searchable text of content, and finds it.
type SearchBackend interface {
	// Index adds entries. One with the type and ID of another replaces it.
	Index(ctx context.Context, entries ...Entry) error
	Remove(ctx context.Context, contentType string, ids ...uint) error
	Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error)
	// Clear removes every entry, before all content is indexed again.
	Clear(ctx context.Context) error
}

// Entry is one searchable object: its text, and what the admin shows next to it.
type Entry struct {
	// Type keys the object: a page content type ("models.HomePage"), "snippet:authors",
	// "media:image", "media:document" or "setting:site_settings".
	Type  string
	ID    uint
	Title string
	// Body is the object's searchable text without its title.
	Body string
	// URL is the object's public URL, for the types that have one.
	URL string
	// Site is the ID of the site that a page belongs to, and 0 for what all sites share.
	Site uint
	// TypeLabel names the type for a reader, e.g. "Page".
	TypeLabel string
	// Page marks a page, the only type that can be live or a draft.
	Page bool
	// Live is a page's publish state.
	Live bool
	// state is that of the object, see ContentIndex.
	state int64
}

func (e Entry) isEmpty() bool {
	return strings.TrimSpace(e.Title) == "" && strings.TrimSpace(e.Body) == ""
}

// SearchOptions controls a search request.
type SearchOptions struct {
	ContentTypes []string // Filter by type
	Live         bool     // Only pages that are online
	// Site leaves out the pages of other sites: Site: request.Site().
	Site   page.SiteTree
	Limit  int
	Offset int
	Fuzzy  bool

	hidesTrash bool // the index has entries of pages that are in the trash bin
}

// SearchResult is one hit from the search backend.
type SearchResult struct {
	ContentType string
	ID          uint
	Title       string
	Snippet     string // excerpt of the body around the match
	Score       float64
	// URL is the object's public URL, for the types that have one.
	URL string
	// Site is where a page is. It is empty for what all sites share.
	Site page.SiteTree
	// TypeLabel names the content type for a reader: "Page", "Snippet: Authors".
	TypeLabel string
	// Page marks a page, the only type whose result says whether it is live.
	Page bool
	// Live is a page's publish state; meaningful only when Page is set.
	Live bool
}
