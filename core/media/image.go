package media

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
	"gotail.org/internal/trash"
	"gotail.org/internal/unique"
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
}

func (Image) TableName() string { return "gotail_images" }

// Base returns the image record itself; a project's model gets it by embedding Image.
func (i *Image) Base() *Image { return i }

// UploadImage stores a new image with the title, alt text, uploader and file name of info.
func (s *Store) UploadImage(ctx context.Context, info Image, r io.Reader) (*Image, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
	}
	photo, thumb, err := s.openUpload(ctx, &info, data)
	if err != nil {
		return nil, err
	}
	info.Title, info.AltText = storable(info.Title), storable(info.AltText)
	filename := baseName(strings.TrimSpace(storable(info.OriginalFilename)))
	name := info.Title
	if imageExts[strings.ToLower(filepath.Ext(name))] {
		name = withoutExt(name)
	}
	path, release, err := s.saveNew(ctx, originalDir, firstSlug(name, withoutExt(filename))+formatExts[photo.format], data, 0)
	if err != nil {
		return nil, err
	}
	defer release()

	record := NewImage()
	img := record.Base()
	img.Title = info.Title
	img.AltText = info.AltText
	img.File = path
	img.Width = photo.w
	img.Height = photo.h
	img.FileSize = int64(len(data))
	img.MimeType = "image/" + photo.format
	img.UploadedBy = info.UploadedBy
	img.OriginalFilename = filename
	if err := s.SaveImage(ctx, record); err != nil {
		s.deleteFile(ctx, originalDir, path)
		return nil, err
	}
	if thumb != nil {
		if _, err := s.keepCopy(ctx, img, thumbSpec, thumb); err != nil {
			s.logf("thumbnail for image %d: %v", img.ID, err)
		}
	}
	return img, nil
}

// openUpload reads a new image, and makes its thumbnail while the picture is in memory. The image is
// usable without a thumbnail, so a failure is only logged.
func (s *Store) openUpload(ctx context.Context, img *Image, data []byte) (*original, *newCopy, error) {
	_, w, h, err := imageHeader(data)
	if err != nil {
		return nil, nil, err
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
	thumb, err := photo.copy(img, thumbSpec)
	if err != nil {
		s.logf("thumbnail for %q: %v", img.OriginalFilename, err)
	}
	photo.picture = nil // hooks and storage may take long, and it is large
	return photo, thumb, nil
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true}

func (s *Store) SaveImage(ctx context.Context, m ImageModel) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, m); err != nil {
		return err
	}
	if err := unique.Check(s.db.WithContext(ctx), m, "image"); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("media: saving image: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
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

// Delete puts the image into the trash bin, or deletes it right away when Config.DisableTrash is set.
func (s *Store) Delete(ctx context.Context, id uint) error {
	record, err := s.ImageByID(ctx, id)
	if err != nil {
		return err
	}
	var rds []StoredRendition
	e := trash.Entry{Kind: trash.Image, ObjectID: id, Title: record.Base().Title, File: record.Base().File}
	err = s.discard(ctx, NewImage(), originalDir, e, func(tx *gorm.DB) error {
		if err := tx.Where("image_id = ?", id).Find(&rds).Error; err != nil {
			return err
		}
		return tx.Delete(&StoredRendition{}, "image_id = ?", id).Error // they are made again when they are needed
	})
	if err != nil {
		return err
	}
	for _, rd := range rds {
		s.deleteFile(ctx, renditionsDir, rd.File)
	}
	hooks.Fire(ctx, hooks.HookAfterDelete, record)
	return nil
}
