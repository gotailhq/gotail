// Package page implements the page tree: one table for all pages, with materialized paths, and
// the registry of page types.
package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/seo"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/internal/formfield"
	"github.com/gotailhq/gotail/internal/together"
)

// RootPath is the path of the synthetic root node.
const RootPath = "root"

// BasePage is embedded by every page type. Its fields are stored in one table for all;
// the type's own fields go in a second table per type.
type BasePage struct {
	ID          uint   `gorm:"primarykey" json:"id"`
	Path        Path   `gorm:"not null;uniqueIndex:idx_gotail_pages_live_path,where:deleted_at IS NULL" json:"path"`
	Depth       int    `gorm:"not null;default:0" json:"depth"`
	NumChild    int    `gorm:"column:numchild;not null;default:0" json:"numchild"`
	Title       string `gorm:"not null" json:"title"`
	Slug        string `gorm:"not null" json:"slug"`
	ContentType string `gorm:"not null;index" json:"content_type"`

	Live                  bool       `gorm:"not null;default:false;index" json:"live"`
	HasUnpublishedChanges bool       `gorm:"not null;default:false" json:"has_unpublished_changes"`
	FirstPublishedAt      *time.Time `json:"first_published_at"`
	LastPublishedAt       *time.Time `json:"last_published_at"`
	LatestRevisionID      *uint      `json:"latest_revision_id"`

	seo.SEOFields

	SortOrder int `gorm:"not null;default:0" json:"sort_order"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-"`

	// Unexported, so they are not columns.
	urlBase urlBase
	ctx     context.Context
}

// In sets the context that blocks get, on p and on the pages that p leads to.
func (p *BasePage) In(ctx context.Context) { p.ctx = ctx }

// urlBase is what a page's public URL is measured from.
type urlBase struct {
	root  Path   // path of the site's root page
	base  string // public base URL of the site, e.g. "https://example.com"
	known bool
	// absolute is set when there are several sites: a path would lead to the wrong one.
	absolute bool
}

// URL returns the page's public URL: its path on the site ("/" for the root page), or
// the whole address in a project with several sites. A page outside every site has none.
func (p BasePage) URL() string {
	from := p.urlSource()
	path := RelativeURL(from.root, p.Path)
	if path == "" || !from.absolute {
		return path
	}
	return from.base + path
}

// AbsoluteURL returns the page's whole address, or URL when no base URL is set.
func (p BasePage) AbsoluteURL() string {
	from := p.urlSource()
	path := RelativeURL(from.root, p.Path)
	if path == "" {
		return ""
	}
	return from.base + path
}

// OGImageURL is the whole address of the picture that is shown when somebody shares p, or "".
func (p BasePage) OGImageURL() string {
	ctx := context.Background()
	find := streamfield.ResolversFrom(ctx).Media
	if p.OGImageID == nil || find == nil {
		return ""
	}
	picture, err := find(ctx, *p.OGImageID, "fill-1200x630")
	if err != nil || !strings.HasPrefix(picture.URL, "/") {
		return picture.URL
	}
	return p.urlSource().base + picture.URL
}

func (p BasePage) urlSource() urlBase {
	if p.urlBase.known {
		return p.urlBase
	}
	return defaultURLBase(p.Path)
}

func (BasePage) TableName() string { return "gotail_pages" }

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
	// AllowedChildTypes lists the allowed child content types; empty allows any, NoTypes none.
	AllowedChildTypes() []string
	// GetBasePage is provided by the embedded BasePage.
	GetBasePage() *BasePage
	// TemplatePath returns the page's HTML template file, or "" for an API-only type.
	TemplatePath() string
}

// NoTypes is the answer of a page type that takes no pages below it.
var NoTypes = []string{""}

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
	formfield.CheckEmbedded(reflect.TypeOf(proto).Elem())
	checkPanels(proto)
	extras := deriveExtras(proto)
	if extras != nil && extras.sharedColumn() != "" {
		panic(fmt.Sprintf("page: %s: every page has a column like that of the field %s, so it needs another name", ct, extras.sharedColumn()))
	}
	if extras != nil && len(viewPrefix+extras.table) > 63 {
		panic(fmt.Sprintf("page: the content type %q is too long: PostgreSQL keeps 63 bytes of the name %s", ct, viewPrefix+extras.table))
	}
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

func HasPublicTemplate(p PageInterface) bool {
	if p == nil {
		return false
	}
	_, answers := reflect.TypeOf(p).MethodByName("GetContext")
	return answers || strings.TrimSpace(p.TemplatePath()) != ""
}

func AnyPageType() bool {
	return slices.ContainsFunc(AllPageTypes(), func(ct string) bool { return ct != RootPageContentType })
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

func LookupPageType(contentType string) (PageInterface, bool) {
	typeMu.RLock()
	defer typeMu.RUnlock()
	e, ok := pageTypes[contentType]
	return e.proto, ok
}

// TypeLabel is the type's DisplayName, or else "Article page" for "blog.ArticlePage". Types
// that share a label get their package behind it: "Article page (blog)".
func TypeLabel(contentType string) string {
	label := ownLabel(contentType)
	pkg, _, _ := strings.Cut(contentType, ".")
	for _, other := range AllPageTypes() {
		if other != contentType && ownLabel(other) == label {
			return label + " (" + pkg + ")"
		}
	}
	return label
}

func ownLabel(contentType string) string {
	if proto, ok := LookupPageType(contentType); ok {
		if named, ok := proto.(interface{ DisplayName() string }); ok {
			return named.DisplayName()
		}
	}
	words := strings.Fields(formfield.Words(contentType[strings.LastIndexByte(contentType, '.')+1:]))
	for i, word := range words {
		if i > 0 && word != strings.ToUpper(word) {
			words[i] = strings.ToLower(word)
		}
	}
	return strings.Join(words, " ")
}

// ChildTypes returns the page types that fit under the type parent, as they were registered.
func ChildTypes(parent string) []string {
	var out []string
	for _, ct := range PageTypesInRegistrationOrder() {
		proto, ok := LookupPageType(ct)
		if ok && ct != RootPageContentType && parentAllowsChildType(parent, ct) && childAllowsParentType(proto, parent) {
			out = append(out, ct)
		}
	}
	return out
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

// ErrUnknownType is returned for a page whose type the project has not registered.
var ErrUnknownType = errors.New("page: unknown content type")

// NewPageInstance allocates a fresh concrete page of the given content type.
func NewPageInstance(contentType string) (PageInterface, error) {
	typeMu.RLock()
	e, ok := pageTypes[contentType]
	typeMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownType, contentType)
	}
	t := reflect.ValueOf(e.proto).Elem().Type()
	v := reflect.New(t)
	return v.Interface().(PageInterface), nil
}

// OrphanPage stands in for a page whose type the project no longer has.
type OrphanPage struct{ BasePage }

func (p OrphanPage) ContentType() string        { return p.BasePage.ContentType }
func (OrphanPage) AllowedParentTypes() []string { return nil }
func (OrphanPage) AllowedChildTypes() []string  { return nil }
func (OrphanPage) TemplatePath() string         { return "" }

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
	if _, ok := LookupPageType(base.ContentType); !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownType, base.ContentType)
	}
	full, err := MaterializePages(ctx, db, []BasePage{*base})
	if err != nil {
		return nil, err
	}
	return full[0], nil
}

// MaterializePages is MaterializePage for many pages, with one query per type. It leaves
// out pages of an unknown type.
func MaterializePages(ctx context.Context, db *gorm.DB, bases []BasePage) ([]PageInterface, error) {
	out := make([]PageInterface, 0, len(bases))
	byType := map[string][]PageInterface{}
	for i := range bases {
		p, err := NewPageInstance(bases[i].ContentType)
		if err != nil {
			continue
		}
		*p.GetBasePage() = bases[i]
		out = append(out, p)
		byType[bases[i].ContentType] = append(byType[bases[i].ContentType], p)
	}
	paths := make([]Path, len(out))
	for i, p := range out {
		paths[i] = p.GetBasePage().Path
	}
	together.Note(db, BasePage{}.TableName(), paths)
	for contentType, pages := range byType {
		if err := loadExtras(ctx, db, contentType, pages); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func IsRoot(p *BasePage) bool { return p.Path == RootPath }
