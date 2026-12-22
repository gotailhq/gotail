package media

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Image is an image in the media library. AltText becomes the alt attribute.
type Image struct {
	ID       uint   `gorm:"primarykey" json:"id"`
	Title    string `gorm:"not null" json:"title"`
	AltText  string `json:"alt_text"`
	File     string `gorm:"not null" json:"file"` // Storage path
	Width    int    `gorm:"not null" json:"width"`
	Height   int    `gorm:"not null" json:"height"`
	FileSize int64  `gorm:"not null" json:"file_size"`
	MimeType string `gorm:"not null" json:"mime_type"`

	OriginalFilename string    `json:"original_filename"`
	FocalPointX      *int      `json:"focal_point_x"`
	FocalPointY      *int      `json:"focal_point_y"`
	UploadedBy       uint      `json:"uploaded_by"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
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
	FilterSpec string `gorm:"uniqueIndex:idx_renditions_image_spec;not null"`
	File       string `gorm:"not null"`
	Width      int
	Height     int
}

// TableName pins the table name.
func (Rendition) TableName() string { return "renditions" }
