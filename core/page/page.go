// Package page implements the page tree: one "pages" table with materialized paths, and
// the registry of page types.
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

// BasePage is embedded by every page type. Its fields are stored in the "pages" table;
// the type's own fields go in a second table per type.
type BasePage struct {
	ID          uint   `gorm:"primarykey" json:"id"`
	Path        Ltree  `gorm:"type:ltree;not null;uniqueIndex:idx_pages_live_path,where:deleted_at IS NULL" json:"path"`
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

	seo.SEOFields

	SortOrder int `gorm:"not null;default:0" json:"sort_order"`

	// Unused: pages are not locked.
	LockedBy *uint      `json:"locked_by"`
	LockedAt *time.Time `json:"locked_at"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-"`

	// Unexported, so it is not a column.
	urlBase urlBase
}

// urlBase is what a page's public URL is measured from.
type urlBase struct {
	root  Ltree  // path of the site's root page
	base  string // public base URL of the site, e.g. "https://example.com"
	known bool
	// absolute is set when there are several sites: a path would lead to the wrong one.
	absolute bool
}

// WithURLBase returns a copy of the page that builds its URLs from root and baseURL.
func (p BasePage) WithURLBase(root Ltree, baseURL string) BasePage {
	p.urlBase = urlBase{root: root, base: strings.TrimRight(baseURL, "/"), known: true}
	return p
}

// GetURL returns the page's public URL: its path on the site ("/" for the root page), or
// the whole address in a project with several sites. A page outside every site has none.
func (p BasePage) GetURL() string {
	from := p.urlSource()
	path := RelativeURL(from.root, p.Path)
	if path == "" || !from.absolute {
		return path
	}
	return from.base + path
}

// GetAbsoluteURL returns the page's whole address, or GetURL when no base URL is set.
func (p BasePage) GetAbsoluteURL() string {
	from := p.urlSource()
	path := RelativeURL(from.root, p.Path)
	if path == "" {
		return ""
	}
	return from.base + path
}

func (p BasePage) urlSource() urlBase {
	if p.urlBase.known {
		return p.urlBase
	}
	return defaultURLBase(p.Path)
}

// TableName is the single shared table for all page types.
func (BasePage) TableName() string { return "pages" }

// GetBasePage returns the embedded BasePage itself, not a copy.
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
	// AllowedParentTypes lists the allowed parent content types; empty allows any.
	AllowedParentTypes() []string
	// AllowedChildTypes lists the allowed child content types; empty allows any.
	AllowedChildTypes() []string
	// GetBasePage is provided by the embedded BasePage.
	GetBasePage() *BasePage
	// TemplatePath returns the page's HTML template file, or "" for an API-only type.
	TemplatePath() string
}

type pageTypeEntry struct {
	proto  PageInterface
	extras *extrasModel // derived 1:1 storage table; nil when no extra fields
}

var (
	typeMu            sync.RWMutex
	pageTypes         = map[string]pageTypeEntry{}
	typeOrder         []string // sorted content types
	registrationOrder []string
)

// RegisterPageType registers a page type under its ContentType.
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
	extras := deriveExtras(proto)
	for other, e := range pageTypes {
		if extras != nil && e.extras != nil && e.extras.table == extras.table {
			panic(fmt.Sprintf("page: content types %q and %q would share the table %s", other, ct, extras.table))
		}
	}
	pageTypes[ct] = pageTypeEntry{proto: proto, extras: extras}
	typeOrder = append(typeOrder, ct)
	sort.Strings(typeOrder)
	registrationOrder = append(registrationOrder, ct)
}

// HasTemplate reports whether contentType is registered and renders a public page.
func HasTemplate(contentType string) bool {
	proto, ok := LookupPageType(contentType)
	if !ok {
		return false
	}
	return HasPublicTemplate(proto)
}

// HasPublicTemplate reports whether p names a template.
func HasPublicTemplate(p PageInterface) bool {
	if p == nil {
		return false
	}
	return strings.TrimSpace(p.TemplatePath()) != ""
}

// AnyPublicTemplate reports whether any registered type has a template.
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

// PageTypesInRegistrationOrder returns content types in the order they were registered.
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

// MaterializePage loads base as its registered page type, with the type's own fields.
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

// URLFor returns path as a URL from the tree root: "root.home.blog" -> "/home/blog".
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
