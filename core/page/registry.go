package page

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"

	"gotail.org/internal/formfield"
	"gotail.org/internal/together"
)

// ErrUnknownType is returned for a page whose type the project has not registered.
var ErrUnknownType = errors.New("page: unknown content type")

type pageTypeEntry struct {
	proto  PageInterface
	extras *extrasModel // derived 1:1 storage table; nil when no extra fields
}

var (
	typeMu            sync.RWMutex
	pageTypes         = map[string]pageTypeEntry{}
	registrationOrder []string
)

// optional are the methods that a page type may have, and GetContext and Post.
type optional interface {
	Editable
	Promotable
	DisplayName() string
}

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
	if there, exists := pageTypes[ct]; exists {
		if own := defaultStore.Load(); (own == nil || own.isPlain) && protoType(there.proto) == protoType(proto) {
			return // GORM was faster, see usePlain
		}
		panic(fmt.Sprintf("page: content type %q already registered", ct))
	}
	formfield.CheckEmbedded(protoType(proto))
	formfield.CheckMethods(proto, reflect.TypeFor[optional]())
	checkAllowed(proto)
	var named []string
	content, promote := EditPanels(proto)
	for _, panel := range slices.Concat(content, promote) {
		named = append(named, panel.Fields...)
	}
	formfield.HideKeys(protoType(proto), named...)
	checkPanels(proto)
	extras := deriveExtras(proto)
	if extras != nil && extras.sharedColumn() != "" {
		panic(fmt.Sprintf("page: %s: every page has a column like that of the field %s, so it needs another name", ct, extras.sharedColumn()))
	}
	var taken []string
	for _, pair := range frameworkFormFields {
		taken = append(taken, pair[0])
	}
	formfield.CheckFields(protoType(proto), taken...)
	if extras != nil && len(viewPrefix+extras.table) > 63 {
		panic(fmt.Sprintf("page: the content type %q is too long: PostgreSQL keeps 63 bytes of the name %s", ct, viewPrefix+extras.table))
	}
	for other, e := range pageTypes {
		if extras != nil && e.extras != nil && e.extras.table == extras.table {
			panic(fmt.Sprintf("page: content types %q and %q would share the table %s", other, ct, extras.table))
		}
	}
	pageTypes[ct] = pageTypeEntry{proto: proto, extras: extras}
	registrationOrder = append(registrationOrder, ct)
}

// checkAllowed panics on a method such as AllowedChildType, which would do nothing.
func checkAllowed(proto PageInterface) {
	t := reflect.TypeOf(proto)
	for i := range t.NumMethod() {
		name := t.Method(i).Name
		isMeant := strings.HasPrefix(name, "Allowed") && (strings.Contains(name, "Parent") || strings.Contains(name, "Child"))
		if isMeant && name != "AllowedParentTypes" && name != "AllowedChildTypes" {
			panic(fmt.Sprintf("page: %T has the method %s, which nobody calls: it has to be AllowedParentTypes or AllowedChildTypes", proto, name))
		}
	}
}

// ResetPageTypes clears the registry. Intended for tests.
func ResetPageTypes() {
	typeMu.Lock()
	defer typeMu.Unlock()
	pageTypes = map[string]pageTypeEntry{}
	registrationOrder = nil
}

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
	return slices.Sorted(maps.Keys(pageTypes))
}

// PageTypesInRegistrationOrder returns content types in the order they were registered.
func PageTypesInRegistrationOrder() []string {
	typeMu.RLock()
	defer typeMu.RUnlock()
	return slices.Clone(registrationOrder)
}

func AnyPageType() bool {
	return slices.ContainsFunc(AllPageTypes(), func(ct string) bool { return ct != RootPageContentType })
}

// ChildTypes returns the page types that fit under the type parent, as they were registered.
func ChildTypes(parent string) []string {
	var out []string
	for _, ct := range PageTypesInRegistrationOrder() {
		proto, ok := LookupPageType(ct)
		if ok && ct != RootPageContentType && fits(proto, parent) {
			out = append(out, ct)
		}
	}
	return out
}

// HasTemplate reports whether contentType is registered and renders a public page.
func HasTemplate(contentType string) bool {
	proto, _ := LookupPageType(contentType)
	return HasPublicTemplate(proto)
}

func HasPublicTemplate(p PageInterface) bool {
	if p == nil {
		return false
	}
	_, answers := reflect.TypeOf(p).MethodByName("GetContext")
	return answers || strings.TrimSpace(p.TemplatePath()) != ""
}

// AnyPublicTemplate reports whether any registered type has a template.
func AnyPublicTemplate() bool { return slices.ContainsFunc(AllPageTypes(), HasTemplate) }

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

// NewPageInstance allocates a fresh concrete page of the given content type.
func NewPageInstance(contentType string) (PageInterface, error) {
	proto, ok := LookupPageType(contentType)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownType, contentType)
	}
	return reflect.New(protoType(proto)).Interface().(PageInterface), nil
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
	return materialize(ctx, db, bases, func(PageInterface) bool { return true })
}

// materialize is MaterializePages, but only the types that isWhole names get their own fields.
func materialize(ctx context.Context, db *gorm.DB, bases []BasePage, isWhole func(p PageInterface) bool) ([]PageInterface, error) {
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
		if !isWhole(pages[0]) {
			continue
		}
		if err := loadExtras(ctx, db, contentType, pages); err != nil {
			return nil, err
		}
	}
	return out, nil
}
