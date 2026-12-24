package media

import (
	"context"
	"errors"
	"html/template"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/streamfield"
)

// ImageRef is an image field: it stores the image's ID.
type ImageRef uint

// HTML is the image as an <img>, in any size: {{.Cover.HTML "fill-800x450|format-webp"}}.
func (r ImageRef) HTML(filter ...string) (template.HTML, error) {
	p, err := r.picture(filter)
	if p.URL == "" {
		return "", err
	}
	return p.HTML(), nil
}

// URL is the address alone: {{.Cover.URL "width-1200"}}.
func (r ImageRef) URL(filter ...string) (string, error) {
	p, err := r.picture(filter)
	return p.URL, err
}

// Get is the record, an empty one without an image: {{.Cover.Get.Credit}}.
func (r ImageRef) Get() (ImageModel, error) {
	s := defaultStore.Load()
	if s == nil {
		return NewImage(), nil
	}
	m, err := s.ImageByID(context.Background(), uint(r))
	if err == nil {
		return m, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return NewImage(), err
}

// picture fails only for a filter that is not one.
func (r ImageRef) picture(filter []string) (p streamfield.Picture, err error) {
	spec := strings.Join(filter, "|")
	if spec != "" {
		if _, err := ParseFilter(spec); err != nil {
			return p, err
		}
	}
	ctx := context.Background()
	if resolve := streamfield.ResolversFrom(ctx).Media; resolve != nil && r != 0 {
		if p, err = resolve(ctx, uint(r), spec); err != nil {
			return streamfield.Picture{}, nil
		}
	}
	return p, nil
}
