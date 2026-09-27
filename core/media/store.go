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
	"github.com/gotailhq/gotail/core/hooks"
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
	mime   string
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
// stored under images/<yyyy>/<mm>/<hash>.<ext> — the storage root decides where
// that lands, and the site serves it at /media/images/... . The record is
// allocated from the registered image model (see model.go), so a project that
// brought its own gets its row — with the fields it added left at their zero
// values, to be filled in on the edit screen.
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
	path := fmt.Sprintf("images/%04d/%02d/%x%s", now.Year(), int(now.Month()), sum, ext)

	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		return nil, err
	}

	record := NewImage()
	img := record.Base()
	img.Title = title
	img.File = path
	img.Width = w
	img.Height = h
	img.FileSize = int64(len(data))
	img.MimeType = mime
	img.UploadedBy = uploadedBy
	if err := s.CreateImage(ctx, record); err != nil {
		_ = s.storage.Delete(ctx, path) // roll back the file
		return nil, fmt.Errorf("media: recording image: %w", err)
	}
	return img, nil
}

// CreateImage stores a new image record of the registered model.
func (s *Store) CreateImage(ctx context.Context, m ImageModel) error {
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return fmt.Errorf("media: recording image: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// SaveImage writes an image record back, base fields and a project's own alike.
func (s *Store) SaveImage(ctx context.Context, m ImageModel) error {
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("media: saving image: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// Images lists image records, newest first, matching where (empty lists every
// image). The rows are the registered model's base records; a project that needs
// its own fields reads them with ImageByID.
func (s *Store) Images(ctx context.Context, where string, args ...any) ([]Image, error) {
	q := s.db.WithContext(ctx).Model(NewImage()).Order("id DESC")
	if where != "" {
		q = q.Where(where, args...)
	}
	var out []Image
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// ImageByID loads an image of the registered model — the whole row, so a
// project's own fields come with it.
func (s *Store) ImageByID(ctx context.Context, id uint) (ImageModel, error) {
	m := NewImage()
	if err := s.db.WithContext(ctx).First(m, id).Error; err != nil {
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

// UpdateImage updates an image record's title and alt text.
func (s *Store) UpdateImage(ctx context.Context, id uint, title, altText string) error {
	m, err := s.ImageByID(ctx, id)
	if err != nil {
		return err
	}
	m.Base().Title = title
	m.Base().AltText = altText
	return s.SaveImage(ctx, m)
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
	path := fmt.Sprintf("images/renditions/%04d/%x%s", time.Now().Year(), sum, ext)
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
	record, err := s.ImageByID(ctx, id)
	img := record.Base()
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
	// Deleting through a fresh instance of the registered model keeps the
	// condition explicit: the row address is the one the caller asked for.
	if err := s.db.WithContext(ctx).Where("id = ?", id).Delete(NewImage()).Error; err != nil {
		return err
	}
	hooks.Fire(ctx, hooks.HookAfterDelete, record)
	return nil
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
// stored under documents/<yyyy>/<mm>/<hash>.<ext>, where ext comes from the
// original filename — images and documents are kept in separate trees, since
// they are separate libraries with different rules. Image files are rejected:
// they belong to the Images library, which provides renditions and alt text.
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
	path := fmt.Sprintf("documents/%04d/%02d/%x%s", now.Year(), int(now.Month()), sum, ext)

	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		return nil, err
	}

	doc := NewDocument()
	base := doc.Base()
	base.Title = title
	base.File = path
	base.FileSize = int64(len(data))
	base.MimeType = mime
	base.UploadedBy = uploadedBy
	if err := s.CreateDocument(ctx, doc); err != nil {
		_ = s.storage.Delete(ctx, path) // roll back the file
		return nil, fmt.Errorf("media: recording document: %w", err)
	}
	return base, nil
}

// CreateDocument stores a new document record of the registered model.
func (s *Store) CreateDocument(ctx context.Context, m DocumentModel) error {
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return fmt.Errorf("media: recording document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// SaveDocument writes a document record back, base fields and a project's own
// alike.
func (s *Store) SaveDocument(ctx context.Context, m DocumentModel) error {
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("media: saving document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// Documents lists document records, newest first, matching where (empty lists
// every document).
func (s *Store) Documents(ctx context.Context, where string, args ...any) ([]Document, error) {
	q := s.db.WithContext(ctx).Model(NewDocument()).Order("id DESC")
	if where != "" {
		q = q.Where(where, args...)
	}
	var out []Document
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// DocumentByID loads a document of the registered model — the whole row, so a
// project's own fields come with it.
func (s *Store) DocumentByID(ctx context.Context, id uint) (DocumentModel, error) {
	m := NewDocument()
	if err := s.db.WithContext(ctx).First(m, id).Error; err != nil {
		return nil, err
	}
	return m, nil
}

// GetDocument loads a document record's base fields.
func (s *Store) GetDocument(ctx context.Context, id uint) (*Document, error) {
	m, err := s.DocumentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.Base(), nil
}

// UpdateDocument updates a document record's title.
func (s *Store) UpdateDocument(ctx context.Context, id uint, title string) error {
	m, err := s.DocumentByID(ctx, id)
	if err != nil {
		return err
	}
	m.Base().Title = title
	return s.SaveDocument(ctx, m)
}

// DeleteDocument removes a document record and its stored file.
func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	doc, err := s.GetDocument(ctx, id)
	if err != nil {
		return err
	}
	_ = s.storage.Delete(ctx, doc.File)
	return s.db.WithContext(ctx).Where("id = ?", id).Delete(NewDocument()).Error
}

// TitleForFile returns the title of the document or image stored at path;
// empty when no record matches (for example a rendition file).
func (s *Store) TitleForFile(ctx context.Context, path string) string {
	doc := NewDocument()
	if err := s.db.WithContext(ctx).Where("file = ?", path).First(doc).Error; err == nil {
		return doc.Base().Title
	}
	img := NewImage()
	if err := s.db.WithContext(ctx).Where("file = ?", path).First(img).Error; err == nil {
		return img.Base().Title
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
