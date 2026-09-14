package media

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"image"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/chai2010/webp"
	"gorm.io/gorm"
)

// Store is the media library: uploads, rendition generation with caching,
// and deletion.
type Store struct {
	db      *gorm.DB
	storage StorageBackend
}

// NewStore builds a media store over db with the given storage backend.
func NewStore(db *gorm.DB, storage StorageBackend) *Store {
	return &Store{db: db, storage: storage}
}

var sniffDecoders = []struct {
	mime  string
	decode func([]byte) (image.Image, error)
}{
	{"image/jpeg", jpegDecode},
	{"image/png", pngDecode},
	{"image/gif", gifDecode},
	{"image/webp", webpDecodeHeader},
}

// sniffImage determines MIME type and dimensions from raw bytes.
func sniffImage(data []byte) (string, int, int, error) {
	for _, d := range sniffDecoders {
		img, err := d.decode(data)
		if err != nil {
			continue
		}
		b := img.Bounds()
		return d.mime, b.Dx(), b.Dy(), nil
	}
	return "", 0, 0, fmt.Errorf("media: unsupported image format")
}

func webpDecodeHeader(data []byte) (image.Image, error) {
	img, err := webp.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return img, nil
}

// Upload stores a new image and records it in the media library. The file is
// stored under media/<yyyy>/<mm>/<hash>.<ext>.
func (s *Store) Upload(ctx context.Context, title string, r io.Reader, uploadedBy uint) (*Image, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("media: reading upload: %w", err)
	}
	mime, w, h, err := sniffImage(data)
	if err != nil {
		return nil, err
	}
	ext := extForMime(mime)
	sum := md5.Sum(data)
	now := time.Now()
	path := fmt.Sprintf("media/%04d/%02d/%x%s", now.Year(), int(now.Month()), sum, ext)

	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		return nil, err
	}

	img := &Image{
		Title:      title,
		File:       path,
		Width:      w,
		Height:     h,
		FileSize:   int64(len(data)),
		MimeType:   mime,
		UploadedBy: uploadedBy,
	}
	if err := s.db.WithContext(ctx).Create(img).Error; err != nil {
		_ = s.storage.Delete(ctx, path) // roll back the file
		return nil, fmt.Errorf("media: recording image: %w", err)
	}
	return img, nil
}

// GetImage loads an image record.
func (s *Store) GetImage(ctx context.Context, id uint) (*Image, error) {
	var img Image
	if err := s.db.WithContext(ctx).First(&img, id).Error; err != nil {
		return nil, err
	}
	return &img, nil
}

// UpdateImage updates an image record's title and alt text.
func (s *Store) UpdateImage(ctx context.Context, id uint, title, altText string) error {
	return s.db.WithContext(ctx).Model(&Image{}).Where("id = ?", id).Updates(map[string]any{
		"title":    title,
		"alt_text": altText,
	}).Error
}

// Rendition returns the rendition for spec, generating and caching it on
// first use. The returned rendition's File is a storage path; use
// Store.FileURL to get its public URL.
func (s *Store) Rendition(ctx context.Context, imageID uint, spec string) (*Rendition, error) {
	filters, err := ParseFilter(spec)
	if err != nil {
		return nil, err
	}

	var rd Rendition
	err = s.db.WithContext(ctx).Where("image_id = ? AND filter_spec = ?", imageID, spec).First(&rd).Error
	if err == nil {
		return &rd, nil
	}

	img, err := s.GetImage(ctx, imageID)
	if err != nil {
		return nil, err
	}
	src, err := s.storage.Get(ctx, img.File)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(src)
	_ = src.Close()
	if err != nil {
		return nil, fmt.Errorf("media: reading source image: %w", err)
	}

	parsed, err := decodeImage(img.MimeType, data)
	if err != nil {
		return nil, err
	}
	out, err := applyFilters(parsed, filters, img.FocalPointX, img.FocalPointY)
	if err != nil {
		return nil, err
	}

	wantFormat := ""
	var quality int
	for _, f := range filters {
		if f.Format != "" {
			wantFormat = f.Format
		}
		if f.Quality > 0 {
			quality = f.Quality
		}
	}
	encoded, err := encodeImage(out, img.MimeType, wantFormat, quality)
	if err != nil {
		return nil, err
	}

	b := out.Bounds()
	ext := extForMime(img.MimeType)
	if wantFormat == "webp" {
		ext = ".webp"
	}
	sum := md5.Sum(encoded)
	path := fmt.Sprintf("media/renditions/%04d/%x%s", time.Now().Year(), sum, ext)
	if err := s.storage.Save(ctx, path, bytes.NewReader(encoded)); err != nil {
		return nil, err
	}

	rd = Rendition{
		ImageID:    imageID,
		FilterSpec: spec,
		File:       path,
		Width:      b.Dx(),
		Height:     b.Dy(),
	}
	if err := s.db.WithContext(ctx).Create(&rd).Error; err != nil {
		_ = s.storage.Delete(ctx, path)
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// Delete removes an image record, its renditions, and all stored files.
func (s *Store) Delete(ctx context.Context, id uint) error {
	img, err := s.GetImage(ctx, id)
	if err != nil {
		return err
	}
	var rds []Rendition
	if err := s.db.WithContext(ctx).Where("image_id = ?", id).Find(&rds).Error; err != nil {
		return err
	}
	for _, rd := range rds {
		_ = s.storage.Delete(ctx, rd.File)
	}
	_ = s.storage.Delete(ctx, img.File)
	if err := s.db.WithContext(ctx).Delete(&Rendition{}, "image_id = ?", id).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Delete(&Image{}, id).Error
}

// documentMimes maps the file extensions accepted by UploadDocument to their
// MIME types. Anything else is sniffed: image bytes are rejected (they belong
// to the Images library), and other unknown types are stored as
// application/octet-stream.
var documentMimes = map[string]string{
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".rtf":  "application/rtf",
	".txt":  "text/plain",
	".md":   "text/markdown",
	".csv":  "text/csv",
	".zip":  "application/zip",
	".tar":  "application/x-tar",
	".gz":   "application/gzip",
}

// UploadDocument stores a new non-image file in the media library. The file is
// stored under media/<yyyy>/<mm>/<hash>.<ext>, where ext comes from the
// original filename. Image files are rejected: they belong to the Images
// library, which provides renditions and alt text.
func (s *Store) UploadDocument(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Document, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("media: reading upload: %w", err)
	}
	// Image bytes are rejected no matter what the file is named: they belong
	// to the Images library, which provides renditions and alt text.
	if _, _, _, err := sniffImage(data); err == nil {
		return nil, errors.New("media: image files belong to the Images library")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	mime, known := documentMimes[ext]
	if !known {
		mime = "application/octet-stream"
		if ext == "" {
			ext = ".bin"
		}
	}
	sum := md5.Sum(data)
	now := time.Now()
	path := fmt.Sprintf("media/%04d/%02d/%x%s", now.Year(), int(now.Month()), sum, ext)

	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		return nil, err
	}

	doc := &Document{
		Title:      title,
		File:       path,
		FileSize:   int64(len(data)),
		MimeType:   mime,
		UploadedBy: uploadedBy,
	}
	if err := s.db.WithContext(ctx).Create(doc).Error; err != nil {
		_ = s.storage.Delete(ctx, path) // roll back the file
		return nil, fmt.Errorf("media: recording document: %w", err)
	}
	return doc, nil
}

// GetDocument loads a document record.
func (s *Store) GetDocument(ctx context.Context, id uint) (*Document, error) {
	var doc Document
	if err := s.db.WithContext(ctx).First(&doc, id).Error; err != nil {
		return nil, err
	}
	return &doc, nil
}

// UpdateDocument updates a document record's title.
func (s *Store) UpdateDocument(ctx context.Context, id uint, title string) error {
	return s.db.WithContext(ctx).Model(&Document{}).Where("id = ?", id).Updates(map[string]any{
		"title": title,
	}).Error
}

// DeleteDocument removes a document record and its stored file.
func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	doc, err := s.GetDocument(ctx, id)
	if err != nil {
		return err
	}
	_ = s.storage.Delete(ctx, doc.File)
	return s.db.WithContext(ctx).Delete(&Document{}, id).Error
}

// TitleForFile returns the title of the document or image stored at path;
// empty when no record matches (for example a rendition file).
func (s *Store) TitleForFile(ctx context.Context, path string) string {
	var doc Document
	if err := s.db.WithContext(ctx).Where("file = ?", path).First(&doc).Error; err == nil {
		return doc.Title
	}
	var img Image
	if err := s.db.WithContext(ctx).Where("file = ?", path).First(&img).Error; err == nil {
		return img.Title
	}
	return ""
}

// FileURL returns the public URL for a storage path.
func (s *Store) FileURL(path string) string { return s.storage.URL(path) }

// Storage exposes the underlying backend (for serving files).
func (s *Store) Storage() StorageBackend { return s.storage }

func extForMime(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return strings.TrimPrefix(filepath.Ext(mime), ".")
	}
}
