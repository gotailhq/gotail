package search

import (
	"reflect"
	"strings"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

// Turning content into words.
//
// Everything here is reflection over a value the framework already has: the
// rows are loaded by their own stores, and the fields are read the way the
// admin's form builder reads them, so a field a project declares is searchable
// the moment it exists. Three shapes need more than a field walk — StreamField
// (stored as JSON), rich text (stored as HTML) and a reference to another
// object (an id, which is not a word) — and each is handled where it appears.

// The keys an indexed object is filed under. Pages use their own content type
// ("models.HomePage"); the rest use a prefix, so a result's key says which
// screen it came from.
const (
	// MediaImageKey and MediaDocumentKey are the image and document libraries.
	MediaImageKey    = "media:image"
	MediaDocumentKey = "media:document"
	// snippetPrefix matches the key the admin files revisions under, so a
	// snippet has one identity across both.
	snippetPrefix = "snippet:"
	// settingPrefix keys project settings.
	settingPrefix = "setting:"
)

// PageEntry builds the index entry for an already-materialized page. A page is
// indexed whether it is published or not: search is the editors' tool, and a
// draft they cannot find from the admin is the one they will go looking for. The
// publish state travels with the row so a result can say which it is.
func PageEntry(base *page.BasePage, obj page.PageInterface) Entry {
	return Entry{
		Type:      base.ContentType,
		ID:        base.ID,
		Title:     base.Title,
		Body:      pageBodyText(base, obj),
		Path:      base.GetURL(),
		TypeLabel: "Page",
		Page:      true,
		Live:      base.Live,
		HasLive:   true,
	}
}

// pageBodyText is a page's searchable text minus its title: its SEO fields, the
// type's own fields, and the blocks its StreamField bodies hold.
func pageBodyText(base *page.BasePage, obj page.PageInterface) string {
	var parts []string
	// The SEO description is prose a project wrote about the page, so it is
	// worth matching; the meta title is not, being a rewrite of the title.
	if s := strings.TrimSpace(base.MetaDescription); s != "" {
		parts = append(parts, s)
	}
	if obj != nil {
		if s := Text(obj); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// SnippetEntry builds the index entry for one snippet row. The second result is
// false when the row carries nothing to find.
func SnippetEntry(reg *snippet.Registration, inst any) (Entry, bool) {
	if reg == nil || inst == nil {
		return Entry{}, false
	}
	title, body := namedFields(inst)
	table := reg.Proto.TableName()
	if title == "" && body == "" {
		return Entry{}, false
	}
	if title == "" {
		// A snippet with no Title or Name field is still findable by its text,
		// and the result needs a heading: the type's name is the honest one.
		title = reg.DisplayName
	}
	return Entry{
		Type:      snippetKey(table),
		ID:        rowID(inst),
		Title:     title,
		Body:      body,
		TypeLabel: "Snippet: " + reg.DisplayName,
	}, true
}

// SettingEntry builds the index entry for a setting type's row. The second
// result is false when the row carries nothing to find.
func SettingEntry(reg *setting.Registration, inst any) (Entry, bool) {
	if reg == nil || inst == nil {
		return Entry{}, false
	}
	_, body := namedFields(inst)
	if body == "" {
		return Entry{}, false
	}
	return Entry{
		Type:      settingKey(reg.Proto.TableName()),
		ID:        rowID(inst),
		Title:     reg.Proto.DisplayName(),
		Body:      body,
		TypeLabel: "Setting",
	}, true
}

// ImageEntry builds the index entry for an image record: its title, its alt
// text — which the media library searches too, so the two agree — and whatever
// fields the project added to its own model.
func ImageEntry(m media.ImageModel) Entry {
	title, body := namedFields(m)
	return Entry{
		Type:      MediaImageKey,
		ID:        m.Base().ID,
		Title:     title,
		Body:      body,
		TypeLabel: "Image",
	}
}

// DocumentEntry builds the index entry for a document record. Its title is all
// there is: the file's contents are never read.
func DocumentEntry(m media.DocumentModel) Entry {
	title, body := namedFields(m)
	return Entry{
		Type:      MediaDocumentKey,
		ID:        m.Base().ID,
		Title:     title,
		Body:      body,
		TypeLabel: "Document",
	}
}

// SnippetKey is the index key for a snippet table. It is exported because
// removing a deleted snippet from the index needs the key without loading the
// row, and the key has to be the same one the indexer writes.
func SnippetKey(table string) string { return snippetKey(table) }

// SettingKey is the index key for a setting table, for the same reason.
func SettingKey(table string) string { return settingKey(table) }

// snippetKey is a snippet table's content type. It matches the key the admin
// files a snippet's revisions under, so a snippet has one identity throughout.
func snippetKey(table string) string { return snippetPrefix + table }

// settingKey is a setting table's content type.
func settingKey(table string) string { return settingPrefix + table }

// rowID reads a model's primary key through reflection, so a row of any
// registered type can be addressed without knowing its Go type.
func rowID(v any) uint {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return 0
	}
	if f := rv.FieldByName("ID"); f.IsValid() && f.CanUint() {
		return uint(f.Uint())
	}
	return 0
}
