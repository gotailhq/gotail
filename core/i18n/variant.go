package i18n

import (
	"fmt"
	"strings"

	"golang.org/x/text/language"
)

// Variant describes a locale variant of a content page.
type Variant struct {
	BaseID  uint   // ID of the base (locale-neutral) object
	Locale  string // BCP-47 tag, e.g. "fr", "en-US"
	Segment string // Locale-specific slug/path segment
}

// NewVariant builds a variant and checks that the locale tag is valid.
func NewVariant(baseID uint, locale, segment string) (Variant, error) {
	tag := strings.TrimSpace(locale)
	if tag == "" {
		return Variant{}, fmt.Errorf("i18n: empty locale")
	}
	if _, err := language.Parse(tag); err != nil {
		return Variant{}, fmt.Errorf("i18n: invalid locale %q: %w", tag, err)
	}
	segment = strings.Trim(strings.TrimSpace(segment), "/")
	return Variant{BaseID: baseID, Locale: tag, Segment: segment}, nil
}

// URLSegment returns the variant's path, "/<locale>/<segment>".
func (v Variant) URLSegment() string {
	if v.Segment == "" {
		return "/" + v.Locale
	}
	return "/" + v.Locale + "/" + v.Segment
}

// IsBase reports whether the variant is the locale-neutral base version.
func (v Variant) IsBase() bool { return v.BaseID == 0 }
