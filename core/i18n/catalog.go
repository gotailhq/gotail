// Package i18n provides message catalogs, locale negotiation and locale variants.
package i18n

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
)

// DefaultLocale is the preferred fallback locale of a catalog.
const DefaultLocale = "en"

// MessageCatalog holds messages per locale. Keys are stable identifiers like
// "admin.save".
type MessageCatalog struct {
	mu       sync.RWMutex
	default_ string
	locales  map[string]map[string]string
}

// NewMessageCatalog builds a catalog from data[locale][key] = message.
func NewMessageCatalog(data map[string]map[string]string) *MessageCatalog {
	locales := make(map[string]map[string]string, len(data))
	for loc, msgs := range data {
		cp := make(map[string]string, len(msgs))
		for k, v := range msgs {
			cp[k] = v
		}
		locales[loc] = cp
	}
	def := DefaultLocale
	if _, ok := locales[def]; !ok {
		for loc := range locales {
			def = loc
			break
		}
	}
	return &MessageCatalog{default_: def, locales: locales}
}

// LoadCatalogFromJSON loads a catalog file shaped as
// {"en": {"admin.save": "Save"}, "fr": {...}}.
func LoadCatalogFromJSON(path string) (*MessageCatalog, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("i18n: reading catalog: %w", err)
	}
	var data map[string]map[string]string
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("i18n: parsing catalog: %w", err)
	}
	return NewMessageCatalog(data), nil
}

// Translate returns the message for key in locale, falling back to the catalog's
// default locale, then to the key itself. args are applied with fmt.Sprintf.
func (c *MessageCatalog) Translate(locale, key string, args ...any) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	msg, ok := c.locales[locale][key]
	if !ok {
		msg, ok = c.locales[c.default_][key]
	}
	if !ok {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(msg, args...)
	}
	return msg
}

// Locales returns the sorted list of available locales.
func (c *MessageCatalog) Locales() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.locales))
	for loc := range c.locales {
		out = append(out, loc)
	}
	sort.Strings(out)
	return out
}

// HasLocale reports whether the catalog has the locale.
func (c *MessageCatalog) HasLocale(locale string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.locales[locale]
	return ok
}
