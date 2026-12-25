package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
	"gotail.org/core/hooks"
	"gotail.org/core/streamfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/together"
	"gotail.org/internal/unique"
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

type Store struct {
	db      *gorm.DB
	storage StorageBackend
	// maxUploadSize is in bytes; zero or negative means no limit.
	maxUploadSize int64
	busy          claims
	logger        *slog.Logger
}

// SetLogger replaces the logger for internal failures that do not fail a call.
func (s *Store) SetLogger(l *slog.Logger) {
	if l != nil {
		s.logger = l
	}
}

func (s *Store) logf(format string, args ...any) {
	s.logger.Error("gotail media: " + fmt.Sprintf(format, args...))
}

func NewStore(db *gorm.DB, storage StorageBackend) *Store {
	return &Store{db: db, storage: storage, maxUploadSize: DefaultMaxUploadSize, logger: slog.Default()}
}

// SetMaxUploadSize limits a single upload, in bytes; zero or negative means no limit.
func (s *Store) SetMaxUploadSize(n int64) { s.maxUploadSize = n }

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

// UploadImage stores a new image with the title, alt text, uploader and file name of info.
func (s *Store) UploadImage(ctx context.Context, info Image, r io.Reader) (*Image, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
	}
	decoded, format, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	info.Title, info.AltText = storable(info.Title), storable(info.AltText)
	filename := baseName(strings.TrimSpace(storable(info.OriginalFilename)))
	name := info.Title
	if imageExts[strings.ToLower(filepath.Ext(name))] {
		name = withoutExt(name)
	}
	path, release, err := s.saveNew(ctx, originalDir, firstSlug(name, withoutExt(filename))+formatExts[format], data)
	if err != nil {
		return nil, err
	}
	defer release()

	record := NewImage()
	img := record.Base()
	img.Title = info.Title
	img.AltText = info.AltText
	img.File = path
	img.Width = decoded.Bounds().Dx()
	img.Height = decoded.Bounds().Dy()
	img.FileSize = int64(len(data))
	img.MimeType = "image/" + format
	img.UploadedBy = info.UploadedBy
	img.OriginalFilename = filename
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

// storable drops what PostgreSQL cannot store: NUL characters and broken UTF-8.
func storable(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

// hasRenditionsTable lets a store without that table, as in some tests, still upload.
func (s *Store) hasRenditionsTable() bool {
	return s.db.Migrator().HasTable(Rendition{})
}

func (s *Store) CreateImage(ctx context.Context, m ImageModel) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, m); err != nil {
		return err
	}
	if err := unique.Check(s.db.WithContext(ctx), m, "image"); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return fmt.Errorf("media: recording image: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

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

// ImageFilter narrows the image library for a picker or a list screen.
type ImageFilter struct {
	// Query searches the title and the alt text.
	Query string
	// Mimes keeps only these MIME types; nil keeps every one.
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
			tx = tx.Where(lookup.Contains(f.Query, "title", "alt_text"))
		}
		if f.Mimes != nil {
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
	data, err := io.ReadAll(src)
	_ = src.Close()
	if err != nil {
		return nil, fmt.Errorf("media: reading %s: %w", img.File, err)
	}

	parsed, _, err := decodeImage(data)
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
	encoded, err := encodeImage(out, format, quality)
	if err != nil {
		return nil, err
	}

	b, kept := out.Bounds(), img.copyFor(spec)
	path, releasePath, err := s.saveNew(ctx, renditionsDir, renditionFilename(img, kept, format), encoded)
	if err != nil {
		return nil, err
	}
	defer releasePath()

	rd := Rendition{
		ImageID:    imageID,
		FilterSpec: kept,
		File:       path,
		Width:      b.Dx(),
		Height:     b.Dy(),
	}
	if err := s.db.WithContext(ctx).Create(&rd).Error; err != nil {
		s.deleteFile(ctx, renditionsDir, path)
		// Another process may have stored the same rendition first.
		var theirs []Rendition
		if s.db.WithContext(ctx).Where("image_id = ? AND filter_spec = ?", imageID, kept).Find(&theirs); len(theirs) > 0 {
			return &theirs[0], nil
		}
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// Picture is an image for a page, as the copy that filter describes unless that is empty.
func (s *Store) Picture(ctx context.Context, id uint, filter string) (streamfield.Picture, error) {
	m := NewImage()
	if err := together.First(s.db.WithContext(ctx), m, id); err != nil {
		return streamfield.Picture{}, err
	}
	img := m.Base()
	p := streamfield.Picture{URL: s.FileURL(img.File), Alt: img.AltText, Width: img.Width, Height: img.Height, Focus: img.focusIn(nil)}
	if filter == "" {
		return p, nil
	}
	others := func() []uint { return together.Listed(s.db, ImageTable(), id) }
	rd, ok, err := together.Find(s.db, ImageTable(), id, others, (Rendition{}).TableName(), filter, func(ids []uint) (map[uint]*Rendition, error) {
		return s.storedRenditions(ctx, ids, filter)
	})
	if !ok || err != nil || rd.FilterSpec != img.copyFor(filter) { // the point has just been moved
		rd, err = s.Rendition(ctx, id, filter)
	}
	if err != nil {
		s.logf("image %d stays in its original size, not %s: %v", id, filter, err)
		return p, nil
	}
	p.URL, p.Width, p.Height = s.FileURL(rd.File), rd.Width, rd.Height
	if filters, err := ParseFilter(filter); err == nil {
		p.Focus = img.focusIn(filters)
	}
	return p, nil
}

// storedRendition returns nil when the rendition has not been made yet.
func (s *Store) storedRendition(ctx context.Context, imageID uint, spec string) (*Rendition, error) {
	found, err := s.storedRenditions(ctx, []uint{imageID}, spec)
	return found[imageID], err
}

func (s *Store) storedRenditions(ctx context.Context, imageIDs []uint, spec string) (map[uint]*Rendition, error) {
	var rows []Rendition
	err := whereCopyFor(s.db.WithContext(ctx).Where("gotail_renditions.image_id IN ?", imageIDs), spec).Find(&rows).Error
	found := make(map[uint]*Rendition, len(rows))
	for i := range rows {
		found[rows[i].ImageID] = &rows[i]
	}
	return found, err
}

const thumbSpec = "max-400x400|format-webp"

// Thumbnail returns the small copy of an image that lists show, making it if needed.
func (s *Store) Thumbnail(ctx context.Context, imageID uint) (*Rendition, error) {
	return s.Rendition(ctx, imageID, thumbSpec)
}

// Thumbnails returns the stored thumbnails of several images, keyed by image id. An
// image without one is absent from the map.
func (s *Store) Thumbnails(ctx context.Context, imageIDs []uint) (map[uint]*Rendition, error) {
	if len(imageIDs) == 0 {
		return nil, nil
	}
	return s.storedRenditions(ctx, imageIDs, thumbSpec)
}

// renditionFilename joins the image's filename, what the copy is kept under and the extension:
// "roman-popov.fill-300x150.format-jpeg.quality-60.at-820-410.jpg".
func renditionFilename(img *Image, kept, format string) string {
	stem := firstSlug(withoutExt(img.OriginalFilename), withoutExt(baseName(img.File)))
	end := "." + strings.NewReplacer("|", ".", "@", ".at-", ",", "-").Replace(kept) + formatExts[format]
	stem = stem[:max(1, min(len(stem), maxStoredName-len(end)))]
	return strings.Trim(stem, "-") + end
}

func (s *Store) Delete(ctx context.Context, id uint) error {
	record, err := s.ImageByID(ctx, id)
	if err != nil {
		return err
	}
	var rds []Rendition
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// First, because SQLite refuses a read before the write when another save came between.
		if err := tx.Where("id = ?", id).Delete(NewImage()).Error; err != nil {
			return err
		}
		if err := tx.Where("image_id = ?", id).Find(&rds).Error; err != nil {
			return err
		}
		return tx.Delete(&Rendition{}, "image_id = ?", id).Error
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

// UploadDocument stores a new file with the title, uploader and file name of info. It
// refuses an image, whatever its name: those belong to the Images library.
func (s *Store) UploadDocument(ctx context.Context, info Document, r io.Reader) (*Document, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
	}
	if _, _, _, err := imageHeader(data); err == nil {
		return nil, refusal.New("This file is an image. Upload it under Images.")
	}
	title, filename := storable(info.Title), baseName(strings.TrimSpace(storable(info.DownloadFilename)))
	ext := strings.ToLower(filepath.Ext(filename))
	if !safeExt(ext) {
		ext = ".bin"
	}
	mime, known := documentMimes[ext]
	if !known {
		mime = "application/octet-stream"
	}
	path, release, err := s.saveNew(ctx, documentsDir, firstSlug(withoutExt(filename), title)+ext, data)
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
	base.UploadedBy = info.UploadedBy
	base.DownloadFilename = filename
	if err := s.CreateDocument(ctx, doc); err != nil {
		s.deleteFile(ctx, documentsDir, path)
		return nil, err
	}
	return base, nil
}

func (s *Store) CreateDocument(ctx context.Context, m DocumentModel) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, m); err != nil {
		return err
	}
	if err := unique.Check(s.db.WithContext(ctx), m, "document"); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return fmt.Errorf("media: recording document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

func (s *Store) SaveDocument(ctx context.Context, m DocumentModel) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, m); err != nil {
		return err
	}
	if err := unique.Check(s.db.WithContext(ctx), m, "document"); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("media: saving document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
}

// DocumentFilter narrows the document library for a picker or a list screen.
type DocumentFilter struct {
	// Query searches the title.
	Query string
	// Mimes keeps only these MIME types; nil keeps every one.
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
			tx = tx.Where(lookup.Contains(f.Query, "title"))
		}
		if f.Mimes != nil {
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
	if err := lookup.First(s.db.WithContext(ctx), m, id); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) GetDocument(ctx context.Context, id uint) (*Document, error) {
	m, err := s.DocumentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.Base(), nil
}

func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	doc, err := s.DocumentByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("id = ?", id).Delete(NewDocument()).Error; err != nil {
		return fmt.Errorf("media: deleting document: %w", err)
	}
	s.deleteFile(ctx, documentsDir, doc.Base().File)
	hooks.Fire(ctx, hooks.HookAfterDelete, doc)
	return nil
}

// TitleForFile returns the title of the document or image stored at path;
// empty when no record matches (for example a rendition file).
func (s *Store) TitleForFile(ctx context.Context, path string) string {
	doc := NewDocument()
	if err := lookup.First(s.db.WithContext(ctx).Where("file = ?", path), doc); err == nil {
		return doc.Base().Title
	}
	img := NewImage()
	if err := lookup.First(s.db.WithContext(ctx).Where("file = ?", path), img); err == nil {
		return img.Base().Title
	}
	return ""
}

// DownloadNameForFile returns the name a download of the file at path should be saved
// under: a document's DownloadFilename, or else the record's title.
func (s *Store) DownloadNameForFile(ctx context.Context, path string) string {
	doc := NewDocument()
	if err := lookup.First(s.db.WithContext(ctx).Where("file = ?", path), doc); err == nil {
		base := doc.Base()
		if strings.TrimSpace(base.DownloadFilename) != "" {
			return base.DownloadFilename
		}
		return base.Title
	}
	return s.TitleForFile(ctx, path)
}

func (s *Store) FileURL(path string) string { return s.storage.URL(path) }

func (s *Store) Storage() StorageBackend { return s.storage }

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true}
