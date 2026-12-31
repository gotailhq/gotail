package media

import (
	"context"
	"io"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/lookup"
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
	FocalPointX      *int      `json:"focal_point_x"` // In pixels. A crop keeps this point in view, or else the middle.
	FocalPointY      *int      `json:"focal_point_y"`
	UploadedBy       uint      `json:"uploaded_by"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`

	// Upload is a new file. Create and Save store it, and set the fields about the file. It is nil again then.
	Upload   io.Reader `gorm:"-" json:"-"`
	FileHook fileHook  `gorm:"-" json:"-"` // lets the file follow what GORM does with the row. It has to come before DeletedAt.

	DeletedAt gorm.DeletedAt `gorm:"index:,where:deleted_at IS NOT NULL" json:"deleted_at,omitzero"` // since when it is in the trash bin
}

func (Image) TableName() string { return "gotail_images" }

// Base returns the image record itself; a project's model gets it by embedding Image.
func (i *Image) Base() *Image { return i }

// openUpload reads a new image, and makes its thumbnail while the picture is in memory. The image is
// usable without a thumbnail, so a failure is only logged.
func (s *Store) openUpload(ctx context.Context, filename string, data []byte) (*original, *newCopy, error) {
	format, w, h, err := imageHeader(data)
	if err != nil {
		return nil, nil, err
	}
	if format == svgFormat {
		return &original{data: data, format: format, w: w, h: h}, nil, nil
	}
	leave, err := s.room(ctx, w, h)
	if err != nil {
		return nil, nil, err
	}
	defer leave()
	photo, err := decodeImage(data)
	if err != nil {
		return nil, nil, err
	}
	thumb, err := photo.copy(&Image{}, thumbSpec)
	if err != nil {
		s.logf("thumbnail for %q: %v", filename, err)
	}
	photo.picture = nil // hooks and storage may take long, and it is large
	return photo, thumb, nil
}

// ImagesPage returns one page of images, newest first, and how many match in total.
func (s *Store) ImagesPage(ctx context.Context, f LibraryFilter) ([]Image, int, error) {
	var out []Image
	total, err := f.find(s.db.WithContext(ctx).Model(NewImage()), &out, "title", "alt_text")
	return out, total, err
}

// ImageByID loads an image of the registered model, with a project's own fields.
func (s *Store) ImageByID(ctx context.Context, id uint) (ImageModel, error) {
	m := NewImage()
	if err := lookup.First(s.db.WithContext(ctx), m, id); err != nil {
		return nil, err
	}
	return m, nil
}

// GetImage loads an image record's base fields.
func (s *Store) GetImage(ctx context.Context, id uint) (*Image, error) {
	m, err := s.ImageByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.Base(), nil
}
