package media

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Image is an image in the media library. AltText becomes the alt attribute.
type Image struct {
	ID       uint   `gorm:"primarykey"`
	Title    string `gorm:"size:255;not null"`
	AltText  string `gorm:"size:500"`
	File     string `gorm:"size:500;not null"` // Storage path
	Width    int    `gorm:"not null"`
	Height   int    `gorm:"not null"`
	FileSize int64  `gorm:"not null"`
	MimeType string `gorm:"size:100;not null"`

	OriginalFilename string `gorm:"size:255"`
	FocalPointX      *int
	FocalPointY      *int
	UploadedBy       uint
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TableName pins the table name.
func (Image) TableName() string { return "images" }

// Base returns the image record itself; a project's model gets it by embedding Image.
func (i *Image) Base() *Image { return i }

// Rendition returns the public URL of this image at a given size, making the rendition on
// first use. The spec is a filter chain (see ParseFilter): "fill-300x200|format-webp".
// ctx must carry a store (see WithStore).
func (i *Image) Rendition(ctx context.Context, spec string) (string, error) {
	s := StoreFrom(ctx)
	if s == nil {
		return "", errors.New("media: no store in context (see media.WithStore)")
	}
	rd, err := s.Rendition(ctx, i.ID, spec)
	if err != nil {
		return "", err
	}
	return s.FileURL(rd.File), nil
}

// Renditions returns the public URLs for several sizes, in the order asked for.
//
//	urls, err := img.Renditions(ctx, "width-400", "width-800", "width-1600")
func (i *Image) Renditions(ctx context.Context, specs ...string) ([]string, error) {
	s := StoreFrom(ctx)
	if s == nil {
		return nil, errors.New("media: no store in context (see media.WithStore)")
	}

	wanted := make([]string, 0, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if !seen[spec] {
			seen[spec] = true
			wanted = append(wanted, spec)
		}
	}

	urls := make(map[string]string, len(wanted))
	var stored []Rendition
	if err := s.db.WithContext(ctx).
		Where("image_id = ? AND filter_spec IN ?", i.ID, wanted).
		Find(&stored).Error; err != nil {
		return nil, fmt.Errorf("media: reading renditions: %w", err)
	}
	for _, rd := range stored {
		urls[rd.FilterSpec] = s.FileURL(rd.File)
	}

	for _, spec := range wanted {
		if _, ok := urls[spec]; ok {
			continue
		}
		rd, err := s.Rendition(ctx, i.ID, spec)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec, err)
		}
		urls[spec] = s.FileURL(rd.File)
	}

	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, urls[spec])
	}
	return out, nil
}

// Rendition is a derived image variant for a filter spec.
type Rendition struct {
	ID         uint   `gorm:"primarykey"`
	ImageID    uint   `gorm:"uniqueIndex:idx_renditions_image_spec;not null"`
	FilterSpec string `gorm:"uniqueIndex:idx_renditions_image_spec;size:255;not null"`
	File       string `gorm:"size:500;not null"`
	Width      int
	Height     int
}

// TableName pins the table name.
func (Rendition) TableName() string { return "renditions" }
