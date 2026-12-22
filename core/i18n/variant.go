package i18n

import (
	"fmt"
	"strings"

	"golang.org/x/text/language"
)

// Variant describes a locale variant of a content page. The design keeps
// variants as first-class data so future phases can persist them without
// changing the core page model: a variant references its base object and
// carries its own locale and URL segment.
type Variant struct {
	BaseID  uint   // ID of the base (locale-neutral) object
	Locale  string // BCP-47 tag, e.g. "fr", "en-US"
	Segment string // Locale-specific slug/path segment
}

// NewVariant builds a variant, normalizing the locale tag.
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

// URLSegment returns the path fragment contributed by this variant. The
// default (base) locale contributes nothing; others contribute
// "/<locale>/<segment>".
func (v Variant) URLSegment() string {
	if v.Segment == "" {
		return "/" + v.Locale
	}
	return "/" + v.Locale + "/" + v.Segment
}

// IsBase reports whether the variant is the locale-neutral base version.
func (v Variant) IsBase() bool { return v.BaseID == 0 }
