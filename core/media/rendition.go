package media

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"gotail.org/core/streamfield"
	"gotail.org/internal/together"
)

// Rendition is an image as a page shows it, in its original size or as a copy.
type Rendition = streamfield.Rendition

// StoredRendition is a copy that has been made.
type StoredRendition struct {
	ID         uint   `gorm:"primarykey"`
	ImageID    uint   `gorm:"uniqueIndex:idx_gotail_renditions_image_spec;not null"`
	FilterSpec string `gorm:"uniqueIndex:idx_gotail_renditions_image_spec;not null"` // see copyFor
	File       string `gorm:"not null"`
	Width      int
	Height     int
}

func (StoredRendition) TableName() string { return "gotail_renditions" }

var errNoStore = errors.New("media: gotail.New has to run first")

// Rendition is this image at a given size, made on first use. The spec is a filter chain (see
// ParseFilter): "fill-300x200|format-webp".
func (i *Image) Rendition(ctx context.Context, spec string) (Rendition, error) {
	sizes, err := i.Renditions(ctx, spec)
	if err != nil {
		return Rendition{}, err
	}
	return sizes[0], nil
}

// Renditions are several sizes in one call, in the order asked for.
//
//	sizes, err := img.Renditions(ctx, "width-400", "width-800", "width-1600")
func (i *Image) Renditions(ctx context.Context, specs ...string) ([]Rendition, error) {
	s := defaultStore.Load()
	if s == nil {
		return nil, errNoStore
	}

	wanted := make([]string, 0, len(specs))
	for _, spec := range specs {
		wanted = append(wanted, i.copyFor(spec))
	}
	var rows []StoredRendition
	if err := s.db.WithContext(ctx).
		Where("image_id = ? AND filter_spec IN ?", i.ID, wanted).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("media: reading renditions: %w", err)
	}
	stored := make(map[string]*StoredRendition, len(wanted))
	for n := range rows {
		stored[rows[n].FilterSpec] = &rows[n]
	}

	out := make([]Rendition, 0, len(specs))
	for n, spec := range specs {
		rd := stored[wanted[n]]
		if rd == nil {
			var err error
			if rd, err = s.MakeRendition(ctx, i.ID, spec); err != nil {
				return nil, fmt.Errorf("%s: %w", spec, err)
			}
			stored[wanted[n]] = rd
		}
		out = append(out, s.rendition(i, spec, rd))
	}
	return out, nil
}

func (s *Store) rendition(img *Image, spec string, rd *StoredRendition) Rendition {
	filters, _ := ParseFilter(spec)
	return Rendition{URL: s.FileURL(rd.File), Alt: img.AltText, Width: rd.Width, Height: rd.Height, Focus: img.focusIn(filters)}
}

// MakeRendition returns the stored copy for spec, making it on first use. Its File is a
// storage path; FileURL turns it into a URL.
func (s *Store) MakeRendition(ctx context.Context, imageID uint, spec string) (*StoredRendition, error) {
	filters, err := ParseFilter(spec)
	if err != nil {
		return nil, err
	}

	if rd, err := s.storedRendition(ctx, imageID, spec); rd != nil || err != nil {
		return rd, err
	}
	// Making one is slow, so requests that arrive meanwhile wait for the first.
	release, err := s.busy.wait(ctx, fmt.Sprintf("%d|%s", imageID, spec))
	if err != nil {
		return nil, err
	}
	defer release()
	if rd, err := s.storedRendition(ctx, imageID, spec); rd != nil || err != nil {
		return rd, err
	}
	// The photo of a phone takes a hundred megabytes here, so no more are at work than there are processors.
	select {
	case s.making <- struct{}{}:
		defer func() { <-s.making }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	img, err := s.GetImage(ctx, imageID)
	if err != nil {
		return nil, err
	}
	data, err := s.readFile(ctx, img.File)
	if err != nil {
		return nil, err
	}

	parsed, from, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	out, err := applyFilters(parsed, filters, img.FocalPointX, img.FocalPointY)
	if err != nil {
		return nil, err
	}

	var format string
	var quality int
	for _, f := range filters {
		if f.Format != "" {
			format = f.Format
		}
		if f.Quality > 0 {
			quality = f.Quality
		}
	}
	if format == "" {
		format = renditionFormat(img.MimeType)
	}
	encoded, err := encodeImage(out, format, quality, colorProfile(data, from))
	if err != nil {
		return nil, err
	}

	b, kept := out.Bounds(), img.copyFor(spec)
	path, releasePath, err := s.saveNew(ctx, renditionsDir, renditionFilename(img, kept, format), encoded, 0)
	if err != nil {
		return nil, err
	}
	defer releasePath()

	rd := StoredRendition{
		ImageID:    imageID,
		FilterSpec: kept,
		File:       path,
		Width:      b.Dx(),
		Height:     b.Dy(),
	}
	if err := s.db.WithContext(ctx).Create(&rd).Error; err != nil {
		s.deleteFile(ctx, renditionsDir, path)
		// Another process may have stored the same rendition first.
		var theirs []StoredRendition
		if s.db.WithContext(ctx).Where("image_id = ? AND filter_spec = ?", imageID, kept).Find(&theirs); len(theirs) > 0 {
			return &theirs[0], nil
		}
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// Rendition is an image for a page, as the copy that filter describes unless that is empty.
func (s *Store) Rendition(ctx context.Context, id uint, filter string) (Rendition, error) {
	m := NewImage()
	if err := together.First(s.db.WithContext(ctx), m, id); err != nil {
		return Rendition{}, err
	}
	img := m.Base()
	original := Rendition{URL: s.FileURL(img.File), Alt: img.AltText, Width: img.Width, Height: img.Height, Focus: img.focusIn(nil)}
	if filter == "" {
		return original, nil
	}
	others := func() []uint { return together.Listed(s.db, ImageTable(), id) }
	rd, ok, err := together.Find(s.db, ImageTable(), id, others, (StoredRendition{}).TableName(), filter, func(ids []uint) (map[uint]*StoredRendition, error) {
		return s.storedRenditions(ctx, ids, filter)
	})
	if !ok || err != nil || rd.FilterSpec != img.copyFor(filter) { // the point has just been moved
		rd, err = s.MakeRendition(ctx, id, filter)
	}
	if err != nil {
		s.logf("image %d stays in its original size, not %s: %v", id, filter, err)
		return original, nil
	}
	return s.rendition(img, filter, rd), nil
}

// storedRendition returns nil when the rendition has not been made yet.
func (s *Store) storedRendition(ctx context.Context, imageID uint, spec string) (*StoredRendition, error) {
	found, err := s.storedRenditions(ctx, []uint{imageID}, spec)
	return found[imageID], err
}

func (s *Store) storedRenditions(ctx context.Context, imageIDs []uint, spec string) (map[uint]*StoredRendition, error) {
	var rows []StoredRendition
	err := whereCopyFor(s.db.WithContext(ctx).Where("gotail_renditions.image_id IN ?", imageIDs), spec).Find(&rows).Error
	found := make(map[uint]*StoredRendition, len(rows))
	for i := range rows {
		found[rows[i].ImageID] = &rows[i]
	}
	return found, err
}

const thumbSpec = "max-400x400|format-webp"

// Thumbnail returns the small copy of an image that lists show, making it if needed.
func (s *Store) Thumbnail(ctx context.Context, imageID uint) (*StoredRendition, error) {
	return s.MakeRendition(ctx, imageID, thumbSpec)
}

// Thumbnails returns the stored thumbnails of several images, keyed by image id. An
// image without one is absent from the map.
func (s *Store) Thumbnails(ctx context.Context, imageIDs []uint) (map[uint]*StoredRendition, error) {
	if len(imageIDs) == 0 {
		return nil, nil
	}
	return s.storedRenditions(ctx, imageIDs, thumbSpec)
}

// renditionFilename joins the name of the stored file, what the copy is kept under and the extension:
// "roman-popov.fill-300x150.format-jpeg.quality-60.at-820-410.jpg".
func renditionFilename(img *Image, kept, format string) string {
	stem := cmp.Or(slug(withoutExt(baseName(img.File))), "file")
	end := "." + strings.NewReplacer(" ", "", "|", ".", "@", ".at-", ",", "-").Replace(kept) + formatExts[format]
	stem = stem[:max(1, min(len(stem), maxStoredName-len(end)))]
	return strings.Trim(stem, "-") + end
}

// renditionFormat is used when a spec names no format. One still GIF frame is best as a PNG.
func renditionFormat(mime string) string {
	if mime == "image/gif" {
		return "png"
	}
	return strings.TrimPrefix(mime, "image/")
}
