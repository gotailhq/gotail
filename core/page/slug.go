package page

import (
	"fmt"
	"slices"

	"gorm.io/gorm"

	"gotail.org/internal/refusal"
)

// ErrInvalidSlug is returned for slugs that a path or URL cannot hold.
var ErrInvalidSlug = refusal.On("slug", "A slug may have only lowercase letters, digits, hyphens and underscores.")

// ErrSlugTaken is returned when another page under the same parent has the slug, or its draft.
var ErrSlugTaken = refusal.Taken("slug", "Another page here already uses this slug.")

const maxSlugLength = 255

// ValidateSlug checks that a slug has only a-z, 0-9, hyphens and underscores.
func ValidateSlug(slug string) error {
	if slug == "" {
		return fmt.Errorf("%w: slug must not be empty", ErrInvalidSlug)
	}
	if len(slug) > maxSlugLength {
		return fmt.Errorf("%w (%w)", refusal.On("slug", "The slug must be at most %d characters.", maxSlugLength), ErrInvalidSlug)
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
		}
	}
	return nil
}

func slugTaken(slug string) error { return fmt.Errorf("%w: %q", ErrSlugTaken, slug) }

// ownNames are what GoTail answers itself, right below the front page of a site.
var ownNames = []string{"admin", "media", "static"}

// checkPathFree refuses a path that a page other than id has, or gets when its draft is published.
func checkPathFree(tx *gorm.DB, path Path, id uint) error {
	var n int64
	if slices.Contains(ownNames, path.Slug()) {
		front := tx.Model(&BasePage{}).Select("id").Where("path = ?", string(parentPathOf(path)))
		if err := tx.Model(&Site{}).Where("root_page_id IN (?)", front).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%w)", refusal.On("slug", "GoTail itself is at /%s. Please choose another slug.", path.Slug()), ErrSlugTaken)
		}
	}
	if err := tx.Model(&BasePage{}).Where("path = ?", string(path)).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return slugTaken(path.Slug())
	}
	var waiting []BasePage
	drafts := tx.Model(&pageDraft{}).Select("page_id").Where("slug = ? AND page_id <> ?", path.Slug(), id)
	if err := childrenWhere(tx, parentPathOf(path)).Where("id IN (?)", drafts).Limit(1).Find(&waiting).Error; err != nil {
		return err
	}
	if len(waiting) > 0 {
		return fmt.Errorf("%w (%w)", refusal.Taken("slug", "The draft of “%s” already uses this slug.", waiting[0].Title), ErrSlugTaken)
	}
	return nil
}

// checkFront refuses a front page that is gone, and one below which a page is at such a name, or gets there with its draft.
func checkFront(tx *gorm.DB, id uint) error {
	front, err := readPage(tx, id)
	if err != nil {
		return err
	}
	var hidden []struct{ Title, Slug string }
	err = childrenWhere(tx.Model(&BasePage{}), front.Path).Select("title, own.slug").
		Joins("JOIN (SELECT id AS page_id, slug FROM gotail_pages UNION ALL SELECT page_id, slug FROM gotail_page_drafts) own ON own.page_id = gotail_pages.id AND own.slug IN ?", ownNames).
		Limit(1).Find(&hidden).Error
	if err != nil || len(hidden) == 0 {
		return err
	}
	return refusal.On("root_page", "The page %s would be at /%s, where GoTail itself is. Please give it another slug first.", hidden[0].Title, hidden[0].Slug)
}
