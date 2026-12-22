package search

import (
	"reflect"
	"strings"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

// The keys objects are indexed under. A page uses its own content type instead.
const (
	// MediaImageKey and MediaDocumentKey are the image and document libraries.
	MediaImageKey    = "media:image"
	MediaDocumentKey = "media:document"
	// snippetPrefix matches the key the admin files snippet revisions under.
	snippetPrefix = "snippet:"
	settingPrefix = "setting:"
)

// PageEntry builds the index entry for a page, live or not: editors look for drafts too.
func PageEntry(base *page.BasePage, obj page.PageInterface) Entry {
	return Entry{
		Type:      base.ContentType,
		ID:        base.ID,
		Title:     base.Title,
		Body:      pageBodyText(base, obj),
		URL:       base.GetURL(),
		TypeLabel: "Page",
		Page:      true,
		Live:      base.Live,
	}
}

// pageBodyText is a page's searchable text minus its title.
func pageBodyText(base *page.BasePage, obj page.PageInterface) string {
	var parts []string
	// The meta title is left out: it only rewrites the title.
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

// SnippetEntry builds a snippet row's index entry, or false when it has no text.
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
		title = reg.DisplayName
	}
	return Entry{
		Type:      SnippetKey(table),
		ID:        rowID(inst),
		Title:     title,
		Body:      body,
		TypeLabel: "Snippet: " + reg.DisplayName,
	}, true
}

// SettingEntry builds a setting row's index entry, or false when it has no text.
func SettingEntry(reg *setting.Registration, inst any) (Entry, bool) {
	if reg == nil || inst == nil {
		return Entry{}, false
	}
	_, body := namedFields(inst)
	if body == "" {
		return Entry{}, false
	}
	return Entry{
		Type:      SettingKey(reg.Proto.TableName()),
		ID:        settingID,
		Title:     reg.Proto.DisplayName(),
		Body:      body,
		TypeLabel: "Setting",
	}, true
}

// ImageEntry builds the index entry for an image record.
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

// DocumentEntry builds the index entry for a document record; the file is not read.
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

// SnippetKey is the index key for a snippet table.
func SnippetKey(table string) string { return snippetPrefix + table }

func SettingKey(table string) string { return settingPrefix + table }

const settingID = 1 // a setting has one row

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
