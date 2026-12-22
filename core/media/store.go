package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/chai2010/webp"
	"github.com/gotailhq/gotail/core/hooks"
	"gorm.io/gorm"
)

// Renditions can be made again from the original, so they are kept apart from it.
const (
	originalDir   = "images/original"
	renditionsDir = "images/renditions"
	documentsDir  = "documents"
)

// DefaultMaxUploadSize is the upload limit unless SetMaxUploadSize changes it. The whole
// upload is read into memory.
const DefaultMaxUploadSize = 32 << 20

// TooLargeError is returned for an upload over the store's limit.
type TooLargeError struct {
	Limit int64
	Size  int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("media: file is larger than the %s limit (%s)", humanBytes(e.Limit), humanBytes(e.Size))
}

func humanBytes(n int64) string {
	const unit = 1 << 20
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/unit)
}

// Store is the media library: uploads, rendition generation with caching,
// and deletion.
type Store struct {
	db      *gorm.DB
	storage StorageBackend
	// maxUploadSize is in bytes; zero or negative means no limit.
	maxUploadSize int64
	busy          claims
	// logger may be nil, which logs to the default slog logger.
	logger *slog.Logger
}

// SetLogger replaces the logger for internal failures that do not fail a call.
func (s *Store) SetLogger(l *slog.Logger) {
	if l != nil {
		s.logger = l
	}
}

func (s *Store) logf(format string, args ...any) {
	if s.logger == nil {
		slog.Error("gotail media: "+format, args...)
		return
	}
	s.logger.Error("gotail media: "+format, args...)
}

// NewStore builds a media store over db with the given storage backend.
func NewStore(db *gorm.DB, storage StorageBackend) *Store {
	return &Store{db: db, storage: storage, maxUploadSize: DefaultMaxUploadSize}
}

type storeKey struct{}

// WithStore puts the store in ctx for Image.Rendition. The app does this per request.
func WithStore(ctx context.Context, s *Store) context.Context {
	return context.WithValue(ctx, storeKey{}, s)
}

// StoreFrom returns the store in ctx, or nil when there is none.
func StoreFrom(ctx context.Context) *Store {
	s, _ := ctx.Value(storeKey{}).(*Store)
	return s
}

// SetMaxUploadSize limits a single upload, in bytes; zero or negative means no limit.
func (s *Store) SetMaxUploadSize(n int64) { s.maxUploadSize = n }

// MaxUploadSize returns the upload limit in bytes.
func (s *Store) MaxUploadSize() int64 { return s.maxUploadSize }

// readUpload reads one byte past the limit, so that an upload that is too large is
// refused instead of silently truncated.
func (s *Store) readUpload(r io.Reader) ([]byte, error) {
	if s.maxUploadSize <= 0 {
		data, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("media: reading upload: %w", err)
		}
		return data, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, s.maxUploadSize+1))
	if err != nil {
		// The caller may have capped r with http.MaxBytesReader.
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, &TooLargeError{Limit: s.maxUploadSize, Size: maxErr.Limit}
		}
		return nil, fmt.Errorf("media: reading upload: %w", err)
	}
	if int64(len(data)) > s.maxUploadSize {
		return nil, &TooLargeError{Limit: s.maxUploadSize, Size: int64(len(data))}
	}
	return data, nil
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

// Upload stores a new image and records it as a row of the registered image model.
func (s *Store) Upload(ctx context.Context, title string, r io.Reader, uploadedBy uint) (*Image, error) {
	return s.upload(ctx, title, "", r, uploadedBy)
}

// UploadNamed is Upload for a caller that knows the name the file arrived under.
func (s *Store) UploadNamed(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Image, error) {
	return s.upload(ctx, title, filename, r, uploadedBy)
}

func (s *Store) upload(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Image, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
	}
	mime, w, h, err := sniffImage(data)
	if err != nil {
		return nil, err
	}
	ext := extForMime(mime)
	name := filename
	if strings.TrimSpace(title) != "" {
		name = title
	}
	stem := slugStem(name, ext)
	if stem == "" {
		stem = "file"
	}
	path, release, err := s.saveNew(ctx, originalDir, stem+ext, data)
	if err != nil {
		return nil, err
	}
	defer release()

	record := NewImage()
	img := record.Base()
	img.Title = title
	img.File = path
	img.Width = w
	img.Height = h
	img.FileSize = int64(len(data))
	img.MimeType = mime
	img.UploadedBy = uploadedBy
	img.OriginalFilename = filepath.Base(strings.ReplaceAll(filename, `\`, "/"))
	if err := s.CreateImage(ctx, record); err != nil {
		s.deleteFile(ctx, originalDir, path)
		return nil, err
	}
	// The image is usable without a thumbnail, so a failure is only logged.
	if s.hasRenditionsTable() {
		if _, err := s.Thumbnail(ctx, img.ID); err != nil {
			s.logf("thumbnail for image %d: %v", img.ID, err)
		}
	}
	return img, nil
}

// hasRenditionsTable lets a store without that table, as in some tests, still upload.
func (s *Store) hasRenditionsTable() bool {
	return s.db.Migrator().HasTable(Rendition{})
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

// Images lists images matching where, newest first; an empty where matches all.
// A project's own fields come from ImageByID.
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

// ImageFilter narrows the image library for a picker or a list screen.
type ImageFilter struct {
	// Query searches the title and the alt text.
	Query string
	// Mimes keeps only these MIME types; empty keeps every one.
	Mimes []string
	// Limit and Offset page the result; Limit 0 means every matching row.
	Limit  int
	Offset int
}

// ImagesPage returns one page of images, newest first, and how many match in total.
func (s *Store) ImagesPage(ctx context.Context, f ImageFilter) ([]Image, int, error) {
	build := func() *gorm.DB {
		tx := s.db.WithContext(ctx).Model(NewImage())
		if f.Query != "" {
			like := "%" + strings.ToLower(escapeLike(f.Query)) + "%"
			tx = tx.Where(`LOWER(title) LIKE ? ESCAPE '\' OR LOWER(alt_text) LIKE ? ESCAPE '\'`, like, like)
		}
		if len(f.Mimes) > 0 {
			tx = tx.Where("mime_type IN ?", f.Mimes)
		}
		return tx
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	q := build().Order("id DESC")
	if f.Limit > 0 {
		q = q.Limit(f.Limit).Offset(f.Offset)
	}
	var out []Image
	if err := q.Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, int(total), nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// ImageByID loads an image of the registered model, with a project's own fields.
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

// Rendition returns the rendition for spec, generating it on first use. Its File is a
// storage path; FileURL turns it into a URL.
func (s *Store) Rendition(ctx context.Context, imageID uint, spec string) (*Rendition, error) {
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

	img, err := s.GetImage(ctx, imageID)
	if err != nil {
		return nil, err
	}
	src, err := s.storage.Get(ctx, img.File)
	if err != nil {
		return nil, err
	}
	data, err := s.readUpload(src)
	_ = src.Close()
	if err != nil {
		return nil, err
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
	switch wantFormat {
	case "webp":
		ext = ".webp"
	case "jpeg":
		ext = ".jpg"
	case "png":
		ext = ".png"
	}
	path, releasePath, err := s.saveNew(ctx, renditionsDir, renditionFilename(img, spec, ext, wantFormat), encoded)
	if err != nil {
		return nil, err
	}
	defer releasePath()

	rd := Rendition{
		ImageID:    imageID,
		FilterSpec: spec,
		File:       path,
		Width:      b.Dx(),
		Height:     b.Dy(),
	}
	if err := s.db.WithContext(ctx).Create(&rd).Error; err != nil {
		s.deleteFile(ctx, renditionsDir, path)
		// Another process may have stored the same rendition first.
		if theirs, _ := s.storedRendition(ctx, imageID, spec); theirs != nil {
			return theirs, nil
		}
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// storedRendition returns nil when the rendition has not been made yet.
func (s *Store) storedRendition(ctx context.Context, imageID uint, spec string) (*Rendition, error) {
	var rds []Rendition
	err := s.db.WithContext(ctx).Where("image_id = ? AND filter_spec = ?", imageID, spec).Limit(1).Find(&rds).Error
	if err != nil || len(rds) == 0 {
		return nil, err
	}
	return &rds[0], nil
}

// thumbSpec is the rendition the admin's lists show.
const thumbSpec = "max-128x128|format-webp"

// Migrate creates the unique index on (image_id, filter_spec) if it is missing.
func Migrate(db *gorm.DB) error {
	err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_renditions_image_spec
		ON renditions (image_id, filter_spec)`).Error
	if err != nil {
		return fmt.Errorf("media: indexing renditions: %w", err)
	}
	return nil
}

// Thumbnail returns the small copy of an image that lists show, making it if needed.
func (s *Store) Thumbnail(ctx context.Context, imageID uint) (*Rendition, error) {
	return s.Rendition(ctx, imageID, thumbSpec)
}

// Thumbnails returns the stored thumbnails of several images, keyed by image id. An
// image without one is absent from the map.
func (s *Store) Thumbnails(ctx context.Context, imageIDs []uint) (map[uint]*Rendition, error) {
	out := make(map[uint]*Rendition, len(imageIDs))
	if len(imageIDs) == 0 {
		return out, nil
	}
	var rows []Rendition
	if err := s.db.WithContext(ctx).
		Where("image_id IN ? AND filter_spec = ?", imageIDs, thumbSpec).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].ImageID] = &rows[i]
	}
	return out, nil
}

// renditionFilename joins the image's filename, the spec and the extension:
// "roman-popov.fill-300x150.format-jpeg.quality-60.jpg".
func renditionFilename(img *Image, spec, ext, wantFormat string) string {
	name := img.OriginalFilename
	if name == "" {
		name = nameFromPath(img.File)
	}
	// The filename comes from the client, so it is slugged before it goes into a path.
	stem := slugStem(strings.TrimSuffix(name, filepath.Ext(name)), "")
	if stem == "" {
		stem = "file"
	}
	if wantFormat == "" {
		if ext = filepath.Ext(name); ext == "" {
			ext = filepath.Ext(img.File)
		}
	}
	filters := strings.ReplaceAll(spec, "|", ".")
	if room := maxStoredName - len(filters) - len(ext) - 1; len(stem) > room {
		stem = strings.Trim(stem[:max(room, 1)], "-.")
		if stem == "" {
			stem = "file"
		}
	}
	return stem + "." + filters + ext
}

// nameFromPath returns the filename in a stored path, without the content hash that older
// names end in: "images/original/team-photo-1a2b3c4d.jpg" -> "team-photo.jpg".
func nameFromPath(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if i := strings.LastIndex(stem, "-"); i > 0 && isHex(stem[i+1:]) {
		if trimmed := strings.Trim(stem[:i], "-."); trimmed != "" {
			stem = trimmed
		}
	}
	return stem + ext
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// Delete removes an image, its renditions, and their files.
func (s *Store) Delete(ctx context.Context, id uint) error {
	record, err := s.ImageByID(ctx, id)
	if err != nil {
		return err
	}
	var rds []Rendition
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("image_id = ?", id).Find(&rds).Error; err != nil {
			return err
		}
		if err := tx.Delete(&Rendition{}, "image_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(NewImage()).Error
	})
	if err != nil {
		return fmt.Errorf("media: deleting image: %w", err)
	}
	for _, rd := range rds {
		s.deleteFile(ctx, renditionsDir, rd.File)
	}
	s.deleteFile(ctx, originalDir, record.Base().File)
	hooks.Fire(ctx, hooks.HookAfterDelete, record)
	return nil
}

// deleteFile removes a stored file unless a row still names it. A failure is only logged.
func (s *Store) deleteFile(ctx context.Context, dir, path string) {
	if path == "" {
		return
	}
	// The file goes even when the request that caused this is over.
	ctx = context.WithoutCancel(ctx)
	named, err := s.isNamed(ctx, dir, path)
	if err == nil && !named {
		err = s.storage.Delete(ctx, path)
	}
	if err != nil {
		s.logf("removing %s: %v", path, err)
	}
}

// maxStoredName is the longest filename a stored path may carry.
const maxStoredName = 255

// saveNew stores data as dir/name, or under a random suffix when that name is taken. The
// name stays taken until release, which the caller calls once a row names the file.
func (s *Store) saveNew(ctx context.Context, dir, name string, data []byte) (path string, release func(), err error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for candidate := name; ; candidate = stem + "_" + randomSuffix(suffixLen) + ext {
		if len(candidate) > maxStoredName {
			return "", nil, errors.New("media: no free name is left for this file")
		}
		path = dir + "/" + candidate
		release, _ = s.busy.take(path)
		if release == nil {
			continue
		}
		taken, err := s.isNamed(ctx, dir, path)
		if err == nil && !taken {
			taken, err = s.storage.Exists(ctx, path)
		}
		if err != nil {
			release()
			return "", nil, fmt.Errorf("media: checking for a name collision: %w", err)
		}
		if !taken {
			break
		}
		release()
	}
	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		s.deleteFile(ctx, dir, path)
		release()
		return "", nil, fmt.Errorf("media: storing upload: %w", err)
	}
	return path, release, nil
}

// isNamed reports whether a row names the file at path, which lies in dir.
func (s *Store) isNamed(ctx context.Context, dir, path string) (bool, error) {
	table := NewImage().TableName()
	switch dir {
	case documentsDir:
		table = NewDocument().TableName()
	case renditionsDir:
		table = Rendition{}.TableName()
	}
	var n int64
	err := s.db.WithContext(ctx).Table(table).Where("file = ?", path).Count(&n).Error
	return n > 0, err
}

const suffixLen = 7

const suffixAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomSuffix(n int) string {
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(suffixAlphabet))))
		if err != nil {
			// A predictable suffix still beats failing the upload.
			v = big.NewInt(int64(time.Now().UnixNano() % int64(len(suffixAlphabet))))
		}
		b[i] = suffixAlphabet[v.Int64()]
	}
	return string(b)
}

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

// UploadDocument stores a new non-image file in the media library. Image bytes are
// refused whatever the file is named: they belong to the Images library.
func (s *Store) UploadDocument(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Document, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
	}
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
	stem := slugStem(filename, ext)
	if stem == "" {
		stem = "file"
	}
	path, release, err := s.saveNew(ctx, documentsDir, stem+ext, data)
	if err != nil {
		return nil, err
	}
	defer release()

	doc := NewDocument()
	base := doc.Base()
	base.Title = title
	base.File = path
	base.FileSize = int64(len(data))
	base.MimeType = mime
	base.UploadedBy = uploadedBy
	base.DownloadFilename = filepath.Base(strings.TrimSpace(filename))
	if err := s.CreateDocument(ctx, doc); err != nil {
		s.deleteFile(ctx, documentsDir, path)
		return nil, err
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

// SaveDocument writes a document record back, a project's own fields included.
func (s *Store) SaveDocument(ctx context.Context, m DocumentModel) error {
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("media: saving document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// Documents lists documents matching where, newest first; an empty where matches all.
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

// DocumentFilter narrows the document library for a picker or a list screen.
type DocumentFilter struct {
	// Query searches the title.
	Query string
	// Mimes keeps only these MIME types; empty keeps every one.
	Mimes []string
	// Limit and Offset page the result; Limit 0 means every matching row.
	Limit  int
	Offset int
}

// DocumentsPage returns one page of documents, newest first, and how many match in total.
func (s *Store) DocumentsPage(ctx context.Context, f DocumentFilter) ([]Document, int, error) {
	build := func() *gorm.DB {
		tx := s.db.WithContext(ctx).Model(NewDocument())
		if f.Query != "" {
			like := "%" + strings.ToLower(escapeLike(f.Query)) + "%"
			tx = tx.Where(`LOWER(title) LIKE ? ESCAPE '\'`, like)
		}
		if len(f.Mimes) > 0 {
			tx = tx.Where("mime_type IN ?", f.Mimes)
		}
		return tx
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	q := build().Order("id DESC")
	if f.Limit > 0 {
		q = q.Limit(f.Limit).Offset(f.Offset)
	}
	var out []Document
	if err := q.Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, int(total), nil
}

// DocumentByID loads a document of the registered model, with a project's own fields.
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

// DeleteDocument removes a document and its file.
func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	doc, err := s.GetDocument(ctx, id)
	if err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("id = ?", id).Delete(NewDocument()).Error; err != nil {
		return fmt.Errorf("media: deleting document: %w", err)
	}
	s.deleteFile(ctx, documentsDir, doc.File)
	return nil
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

// DownloadNameForFile returns the name a download of the file at path should be saved
// under: a document's DownloadFilename, or else the record's title.
func (s *Store) DownloadNameForFile(ctx context.Context, path string) string {
	doc := NewDocument()
	if err := s.db.WithContext(ctx).Where("file = ?", path).First(doc).Error; err == nil {
		base := doc.Base()
		if strings.TrimSpace(base.DownloadFilename) != "" {
			return base.DownloadFilename
		}
		return base.Title
	}
	return s.TitleForFile(ctx, path)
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
