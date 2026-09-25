// Package page implements a materialized-path page tree:
// a tree stored in a single "pages" table, with explicit
// registration of page types and pure-Go path arithmetic so that all tree
// logic is unit-testable without PostgreSQL.
package page

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/seo"
)

// RootPath is the path of the synthetic root node.
const RootPath = "root"

// BasePage is embedded by all user-defined page types. It is stored in a
// single `pages` table; type-specific fields live in per-type extras tables
// (1:1 with pages, registered via RegisterExtras) so they are real columns.
type BasePage struct {
	ID          uint   `gorm:"primarykey" json:"id"`
	Path        Ltree  `gorm:"type:ltree;index;not null;uniqueIndex" json:"path"`
	Depth       int    `gorm:"not null;default:0" json:"depth"`
	NumChild    int    `gorm:"column:numchild;not null;default:0" json:"numchild"`
	Title       string `gorm:"size:255;not null" json:"title"`
	Slug        string `gorm:"size:255;not null" json:"slug"`
	ContentType string `gorm:"size:100;not null;index" json:"content_type"`
	URLPath     Ltree  `gorm:"type:ltree;index" json:"url_path"`

	Live                  bool       `gorm:"not null;default:false;index" json:"live"`
	HasUnpublishedChanges bool       `gorm:"not null;default:false" json:"has_unpublished_changes"`
	FirstPublishedAt      *time.Time `json:"first_published_at"`
	LastPublishedAt       *time.Time `json:"last_published_at"`
	LatestRevisionID      *uint      `json:"latest_revision_id"`

	// SEO (embedded struct)
	seo.SEOFields

	// Ordering within siblings
	SortOrder int `gorm:"not null;default:0" json:"sort_order"`

	// Locking (prevent concurrent edits)
	LockedBy *uint      `json:"locked_by"`
	LockedAt *time.Time `json:"locked_at"`

	// Timestamps
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`

	// urlBase is where GetURL measures from. Store fills it in as it reads
	// pages, so a plain BasePage value — in a template, a loop, anywhere —
	// knows its public URL without the caller resolving the site. Unexported,
	// so it is not a column and never persisted.
	urlBase urlBase
}

// urlBase is where a page's public URL is measured from: the site root the
// page belongs to, and the configured public base URL.
type urlBase struct {
	root  Ltree  // path of the site's root page
	base  string // configured public base URL, e.g. "https://example.com"
	known bool
}

// WithURLBase returns a copy of the page whose GetURL/GetAbsoluteURL resolve
// against the given site root and public base URL. The Store applies it to
// every page it reads; application code needs it only for a BasePage built by
// hand.
func (p BasePage) WithURLBase(root Ltree, baseURL string) BasePage {
	p.urlBase = urlBase{root: root, base: strings.TrimRight(baseURL, "/"), known: true}
	return p
}

// GetURL returns the page's public URL: its path relative to the site root it
// was loaded under ("/" for that root).
//
// A page read through a Store already knows its root, so this is string work
// only. A page read with plain GORM, or built by hand, falls back to the
// process-wide default — one query the first time, cached afterwards (see
// defaults.go). It returns "" only when there is no site to measure from at
// all, so a caller can tell "no URL" from "/".
//
//	children, _ := store.GetLiveChildren(ctx, home)
//	for _, c := range children {
//	    fmt.Println(c.Title, c.GetURL())
//	}
//
//	var article models.ArticlePage
//	db.Table("page_article_pages").First(&article)
//	article.GetURL()
func (p BasePage) GetURL() string {
	if p.urlBase.known {
		return RelativeURL(p.urlBase.root, p.Path)
	}
	root, err := defaultRootPath(context.Background(), nil)
	if err != nil {
		return ""
	}
	return RelativeURL(root, p.Path)
}

// GetAbsoluteURL returns GetURL with the configured public base URL prefixed,
// or the relative URL when no base URL is configured.
func (p BasePage) GetAbsoluteURL() string {
	rel := p.GetURL()
	if rel == "" {
		return ""
	}
	base := p.urlBase.base
	if !p.urlBase.known {
		base = baseURLDefault()
	}
	if base == "" {
		return rel
	}
	return base + rel
}

// TableName is the single shared table for all page types.
func (BasePage) TableName() string { return "pages" }

// GetBasePage returns the page's shared BasePage — the embedded one, not a
// copy. A page type does not implement it: it inherits it from the BasePage it
// embeds, which is how the framework reaches the base fields through
// PageInterface without the application writing an accessor.
//
// It is a pointer-receiver method, so it is promoted to *HomePage and never to
// the HomePage value: page types are used through pointers (that is what
// registration, loading and editing hand around), and a value would return a
// copy whose changes go nowhere. That is also the reason a page type's own
// methods take pointer receivers.
//
// A type that cannot embed BasePage (it stores one elsewhere) may define
// GetBasePage itself; the framework calls whatever the type provides.
func (b *BasePage) GetBasePage() *BasePage {
	if b == nil {
		return nil
	}
	return b
}

// PageInterface must be implemented by all page types.
type PageInterface interface {
	// ContentType returns the unique identifier, e.g. "blog.BlogPage".
	ContentType() string
	// AllowedParentTypes returns content types that can be parents of this
	// page. An empty slice means any parent is allowed.
	AllowedParentTypes() []string
	// AllowedChildTypes returns content types that can be children of this
	// page. An empty slice means any child is allowed.
	AllowedChildTypes() []string
	// GetBasePage returns the embedded BasePage. Embedding BasePage provides
	// it, so a page type does not declare it (see BasePage.GetBasePage).
	GetBasePage() *BasePage
	// TemplatePath returns the path of the HTML template file used for
	// public rendering. The site serves it as an html/template with the page
	// as data, so templates can use {{ }} actions such as {{.Title}}.
	TemplatePath() string
}

// ---------------------------------------------------------------------------
// Page type registry (explicit registration, no auto-discovery)
// ---------------------------------------------------------------------------

type pageTypeEntry struct {
	proto  PageInterface
	extras *extrasModel // derived 1:1 storage table; nil when no extra fields
}

var (
	typeMu            sync.RWMutex
	pageTypes         = map[string]pageTypeEntry{}
	typeOrder         []string // sorted content types
	registrationOrder []string // content types in registration order
)

// RegisterPageType registers a page type prototype under its ContentType.
// The prototype is used to derive the concrete type, the interface metadata,
// and the 1:1 storage table for the type's extra fields (multi-table
// inheritance).
func RegisterPageType(proto PageInterface) {
	if proto == nil {
		panic("page: cannot register nil page type")
	}
	ct := proto.ContentType()
	if ct == "" {
		panic("page: page type has empty ContentType")
	}
	typeMu.Lock()
	defer typeMu.Unlock()
	if _, exists := pageTypes[ct]; exists {
		panic(fmt.Sprintf("page: content type %q already registered", ct))
	}
	checkPanels(proto)
	pageTypes[ct] = pageTypeEntry{proto: proto, extras: deriveExtras(proto)}
	typeOrder = append(typeOrder, ct)
	sort.Strings(typeOrder)
	registrationOrder = append(registrationOrder, ct)
}

// HasTemplate reports whether a registered type renders a public page: its
// TemplatePath names the HTML template the site executes with the page as
// data. A type that answers with nothing but whitespace is API-only — the
// admin edits it and the project's own code reads it, but no URL serves it —
// which is what an application that renders its content through its own JSON
// API wants.
//
// It is asked about registered types, so an unregistered contentType or an
// empty one answers false.
func HasTemplate(contentType string) bool {
	proto, ok := LookupPageType(contentType)
	if !ok {
		return false
	}
	return HasPublicTemplate(proto)
}

// HasPublicTemplate reports whether this type's own TemplatePath names a
// template.
func HasPublicTemplate(p PageInterface) bool {
	if p == nil {
		return false
	}
	return strings.TrimSpace(p.TemplatePath()) != ""
}

// AnyPublicTemplate reports whether any registered type renders a public page
// — whether the process has a public site at all. The abstract root is left
// out: it is a container and never served, and its own TemplatePath is empty
// for that reason rather than as a statement about the project.
//
// It is what gotail.App.Setup asks to decide between mounting the public site
// and leaving the process to the project's own routes (an API-only project).
func AnyPublicTemplate() bool {
	typeMu.RLock()
	defer typeMu.RUnlock()
	for ct, e := range pageTypes {
		if ct == RootPageContentType {
			continue
		}
		if HasPublicTemplate(e.proto) {
			return true
		}
	}
	return false
}

// LookupPageType returns the registered prototype for contentType.
func LookupPageType(contentType string) (PageInterface, bool) {
	typeMu.RLock()
	defer typeMu.RUnlock()
	e, ok := pageTypes[contentType]
	return e.proto, ok
}

// AllPageTypes returns all registered content type identifiers, sorted.
func AllPageTypes() []string {
	typeMu.RLock()
	defer typeMu.RUnlock()
	out := make([]string, len(typeOrder))
	copy(out, typeOrder)
	return out
}

// PageTypesInRegistrationOrder returns content type identifiers in the order
// they were registered (unlike AllPageTypes, which sorts them).
func PageTypesInRegistrationOrder() []string {
	typeMu.RLock()
	defer typeMu.RUnlock()
	out := make([]string, len(registrationOrder))
	copy(out, registrationOrder)
	return out
}

// NewPageInstance allocates a fresh concrete page of the given content type.
func NewPageInstance(contentType string) (PageInterface, error) {
	typeMu.RLock()
	e, ok := pageTypes[contentType]
	typeMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("page: unknown content type %q", contentType)
	}
	t := reflect.ValueOf(e.proto).Elem().Type()
	v := reflect.New(t)
	return v.Interface().(PageInterface), nil
}

// ResetPageTypes clears the registry. Intended for tests.
func ResetPageTypes() {
	typeMu.Lock()
	defer typeMu.Unlock()
	pageTypes = map[string]pageTypeEntry{}
	typeOrder = nil
	registrationOrder = nil
}

// MaterializePage builds the concrete page value for base from the registry,
// copying the BasePage and loading its extras row.
func MaterializePage(ctx context.Context, db *gorm.DB, base *BasePage) (PageInterface, error) {
	p, err := NewPageInstance(base.ContentType)
	if err != nil {
		return nil, err
	}
	v := reflect.ValueOf(p).Elem()
	baseField := v.FieldByName("BasePage")
	if !baseField.IsValid() {
		return nil, fmt.Errorf("page: %s does not embed page.BasePage", base.ContentType)
	}
	baseField.Set(reflect.ValueOf(*base))
	if err := loadExtras(ctx, db, base, p); err != nil {
		return nil, err
	}
	return p, nil
}

// ---------------------------------------------------------------------------
// Tree helpers
// ---------------------------------------------------------------------------

// URLFor converts a page path into its public URL: "root.home.blog" -> "/home/blog".
func URLFor(path Ltree) string {
	segs := path.Segments()
	if len(segs) <= 1 {
		return "/"
	}
	out := ""
	for _, s := range segs[1:] {
		out += "/" + s
	}
	return out
}

// SlugFromURLPath derives the page slug from a public URL path.
func SlugFromURLPath(url string) string {
	s := url
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	if i := lastIndexByte(s, '/'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// IsRoot reports whether p is the root node.
func IsRoot(p *BasePage) bool { return p.Path == RootPath }
