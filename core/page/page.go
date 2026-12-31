// Package page implements the page tree: one table for all pages, with materialized paths, and
// the registry of page types.
package page

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/seo"
	"gotail.org/core/streamfield"
	"gotail.org/internal/inside"
)

// RootPath is the path of the synthetic root node.
const RootPath = "root"

// PageInterface must be implemented by all page types.
type PageInterface interface {
	// ContentType returns the unique identifier, e.g. "blog.BlogPage".
	ContentType() string
	// AllowedParentTypes lists the allowed parent content types. It is provided by BasePage: empty, which allows any.
	AllowedParentTypes() []string
	// AllowedChildTypes lists the allowed child content types. It is provided by BasePage: empty, which allows any. NoTypes allows none.
	AllowedChildTypes() []string
	// GetBasePage is provided by the embedded BasePage.
	GetBasePage() *BasePage
	// TemplatePath returns the page's HTML template file, or "" for an API-only type.
	TemplatePath() string
}

// NoTypes is the answer of a page type that takes no pages below it.
var NoTypes = []string{""}

// BasePage is embedded by every page type. Its fields are stored in one table for all;
// the type's own fields go in a second table per type.
type BasePage struct {
	ID          uint   `gorm:"primarykey" json:"id"`
	Path        Path   `gorm:"not null;uniqueIndex:idx_gotail_pages_path;index:idx_gotail_pages_level,priority:2" json:"path"`
	Depth       int    `gorm:"not null;default:0;index:idx_gotail_pages_level,priority:1" json:"depth"`
	NumChild    int    `gorm:"column:numchild;not null;default:0" json:"numchild"`
	Title       string `gorm:"not null" json:"title"`
	Slug        string `gorm:"not null" json:"slug"`
	ContentType string `gorm:"not null;index:idx_gotail_pages_published" json:"content_type"`
	// ParentID is the page above.
	ParentID uint `gorm:"not null;default:0;index" json:"parent_id"`

	// PublishedAt is since when the page is online, or when it goes online. A draft has none.
	PublishedAt *time.Time `gorm:"index:idx_gotail_pages_published" json:"published_at"`
	// Live tells whether visitors see the page.
	Live                  bool `gorm:"not null;default:false" json:"live"`
	HasUnpublishedChanges bool `gorm:"not null;default:false" json:"has_unpublished_changes"`
	// FirstPublishedAt stays when a page goes offline, and LastPublishedAt is when visitors got its last changes.
	FirstPublishedAt *time.Time `json:"first_published_at"`
	LastPublishedAt  *time.Time `json:"last_published_at"`
	LatestRevisionID *uint      `gorm:"index" json:"latest_revision_id"`

	seo.SEOFields

	SortOrder int `gorm:"not null;default:0" json:"sort_order"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// DeletedAt is set while the page is in the trash bin. Live then still says what it was before. The index has only such pages, or SQLite
	// would look for all others with it.
	DeletedAt gorm.DeletedAt `gorm:"index:idx_gotail_pages_deleted,where:deleted_at IS NOT NULL" json:"deleted_at,omitzero"`

	// Unexported, so they are not columns.
	urlBase     urlBase
	ctx         context.Context
	unscheduled *Schedule
}

func (BasePage) TableName() string { return "gotail_pages" }

// AllowedParentTypes and AllowedChildTypes are the answers of a page type that has no such methods itself: it may be anywhere.
func (BasePage) AllowedParentTypes() []string { return nil }
func (BasePage) AllowedChildTypes() []string  { return nil }

// GetBasePage returns the embedded BasePage itself, not a copy.
func (p *BasePage) GetBasePage() *BasePage { return p }

// In sets the context that blocks get, on p and on the pages that p leads to. These may be p
// again: the front page also shows {{.Home.Footer.HTML}}.
func (p *BasePage) In(ctx context.Context) {
	p.ctx = inside.LeavePage(ctx, p.ID)
}

// URL returns the page's public URL: its path on the site ("/" for the root page), or
// the whole address in a project with several sites. A page outside every site has none.
func (p BasePage) URL() string {
	from := p.urlSource()
	path := RelativeURL(from.site.RootPath, p.Path)
	if path == "" || !from.absolute {
		return path
	}
	return from.site.Origin + path
}

// AbsoluteURL returns the page's whole address, or URL when no base URL is set.
func (p BasePage) AbsoluteURL() string {
	site := p.Site()
	path := RelativeURL(site.RootPath, p.Path)
	if path == "" {
		return ""
	}
	return site.Origin + path
}

// OGImageURL is the whole address of the picture that is shown when somebody shares p, or "".
func (p BasePage) OGImageURL() string {
	ctx := context.Background()
	find := streamfield.ResolversFrom(ctx).Media
	if p.OGImageID == nil || find == nil {
		return ""
	}
	picture, err := find(ctx, *p.OGImageID, "fill-1200x630")
	if address, _, _ := strings.Cut(picture.URL, "?"); strings.HasSuffix(address, ".svg") {
		return "" // Facebook and the others do not show one
	}
	if err != nil || !strings.HasPrefix(picture.URL, "/") {
		return picture.URL
	}
	return p.Site().Origin + picture.URL
}

func (p BasePage) urlSource() urlBase {
	if p.urlBase.known {
		return p.urlBase
	}
	return defaultURLBase(p.Path)
}

// urlBase is what a page's public URL is measured from.
type urlBase struct {
	site  SiteTree
	known bool
	// absolute is set when there are several sites: a path would lead to the wrong one.
	absolute bool
}

// RootPageContentType is the content type of the abstract tree root.
const RootPageContentType = "root.RootPage"

// RootPage is the abstract page at the top of the tree. It is never served.
type RootPage struct {
	BasePage
}

func (RootPage) ContentType() string  { return RootPageContentType }
func (RootPage) TemplatePath() string { return "" }

func IsRoot(p *BasePage) bool { return p.Path == RootPath }

// OrphanPage stands in for a page whose type the project no longer has.
type OrphanPage struct{ BasePage }

func (p OrphanPage) ContentType() string { return p.BasePage.ContentType }
func (OrphanPage) TemplatePath() string  { return "" }
