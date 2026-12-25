package media

import (
	"cmp"
	"context"
	"errors"
	"html/template"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/streamfield"
	"gotail.org/internal/together"
)

// ImageRef is an image field: it stores the image's ID.
type ImageRef uint

// HTML is the image as an <img>, in any size: {{.Cover.HTML "fill-800x450|format-webp"}}.
func (r ImageRef) HTML(filter ...string) (template.HTML, error) {
	p, err := r.Rendition(filter...)
	if p.URL == "" {
		return "", err
	}
	return p.HTML(), nil
}

// URL is the address alone: {{.Cover.URL "width-1200"}}.
func (r ImageRef) URL(filter ...string) (string, error) {
	p, err := r.Rendition(filter...)
	return p.URL, err
}

// FocalPoint is what has to stay in view when a style sheet crops the image, or the copy that
// filter makes, once more. It is meant for object-position: {{.Cover.FocalPoint "width-1200"}}
// is "63% 40%", and "50% 50%" for an image without a focal point.
func (r ImageRef) FocalPoint(filter ...string) (string, error) {
	p, err := r.Rendition(filter...)
	return cmp.Or(p.Focus, "50% 50%"), err
}

// Get is the record, an empty one without an image: {{.Cover.Get.Credit}}.
func (r ImageRef) Get() (ImageModel, error) {
	m, s := NewImage(), defaultStore.Load()
	if s == nil || r == 0 {
		return m, nil
	}
	err := together.First(s.db, m, uint(r))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return m, err
}

// Rendition is the image for code of your own, in any size: its address, width, height and alt
// text. It is empty without an image, and fails only for a filter that is not one.
func (r ImageRef) Rendition(filter ...string) (p Rendition, err error) {
	spec := strings.Join(filter, "|")
	if spec != "" {
		if _, err := ParseFilter(spec); err != nil {
			return p, err
		}
	}
	ctx := context.Background()
	if resolve := streamfield.ResolversFrom(ctx).Media; resolve != nil && r != 0 {
		if p, err = resolve(ctx, uint(r), spec); err != nil {
			return Rendition{}, nil
		}
	}
	return p, nil
}
