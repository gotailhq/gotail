// Package seo implements SEO field management: the fields
// embedded in every page, plus sitemap.xml and robots.txt generation.
package seo

// SEOFields is embedded in page.BasePage.
type SEOFields struct {
	MetaTitle       string `gorm:"size:255" json:"meta_title"`
	MetaDescription string `gorm:"type:text" json:"meta_description"`
	OGTitle         string `gorm:"size:255" json:"og_title"`
	OGDescription   string `gorm:"type:text" json:"og_description"`
	OGImageID       *uint  `json:"og_image_id"`
	CanonicalURL    string `gorm:"size:500" json:"canonical_url"`
	NoIndex         bool   `gorm:"default:false" json:"no_index"`
}

// EffectiveMetaTitle returns the meta title to use, falling back to fallback.
func (s SEOFields) EffectiveMetaTitle(fallback string) string {
	if s.MetaTitle != "" {
		return s.MetaTitle
	}
	return fallback
}

// EffectiveMetaDescription returns the meta description to use, falling back
// to fallback.
func (s SEOFields) EffectiveMetaDescription(fallback string) string {
	if s.MetaDescription != "" {
		return s.MetaDescription
	}
	return fallback
}
