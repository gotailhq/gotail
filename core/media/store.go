package media

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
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

// The two halves of the images tree. An uploaded image and the renditions made
// from it are different things with different lifetimes — a rendition is
// disposable and can be regenerated from the original — so they live in separate
// directories rather than side by side. Documents, being a separate library with
// different rules, have a tree of their own.
//
// There is no date in these paths, and deliberately so. The name is the hash of
// the contents, so a path *is* its contents: the same file uploaded at any time
// resolves to the same path, which means it is stored once and its URL never
// changes. A date directory would defeat both — the same bytes next month would
// land somewhere new and be stored again. Date-based trees are for files whose
// names are not already unique; these are.
const (
	originalDir   = "images/original"
	renditionsDir = "images/renditions"
	documentsDir  = "documents"
)

// DefaultMaxUploadSize is the largest file an upload may carry when
// SetMaxUploadSize is not told otherwise: 32 MiB. An upload is read into memory
// before it is stored (the bytes are sniffed for a type and hashed), so the
// ceiling is what keeps a single request from deciding how much memory the
// process needs.
const DefaultMaxUploadSize = 32 << 20

// TooLargeError is what an upload returns when the file is bigger than the
// store's ceiling. The limit and the byte count are both carried so the caller
// can say which one it hit — the admin turns this into a 413 rather than a
// generic 400, since the request was well formed and only too big.
type TooLargeError struct {
	Limit int64
	Size  int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("media: file is larger than the %s limit (%s)", humanBytes(e.Limit), humanBytes(e.Size))
}

// humanBytes writes a byte count the way a person would say it. Only the two
// sizes this package produces appear in it: a limit (a round number) and the
// size of a file that exceeded it.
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
	// maxUploadSize caps how many bytes an upload may carry. Zero or negative
	// means no limit, which is why NewStore sets the default explicitly rather
	// than leaving the zero value to mean one.
	maxUploadSize int64
	// hashLen is how many hex characters of the content hash go into a stored
	// name. It is a field so a test can force a collision with an artificially
	// short name and check what happens; production always uses shortHashLen.
	hashLen int
	// logger reports failures that do not fail the call they came from, such as
	// a thumbnail that could not be made. Nil logs to the standard logger.
	logger *slog.Logger
}

// SetLogger replaces the logger for internal failures that do not fail a call.
func (s *Store) SetLogger(l *slog.Logger) {
	if l != nil {
		s.logger = l
	}
}

// logf logs an internal failure. It never fails the call it came from.
func (s *Store) logf(format string, args ...any) {
	if s.logger == nil {
		slog.Error("gotail media: "+format, args...)
		return
	}
	s.logger.Error("gotail media: "+format, args...)
}

// NewStore builds a media store over db with the given storage backend.
func NewStore(db *gorm.DB, storage StorageBackend) *Store {
	return &Store{db: db, storage: storage, maxUploadSize: DefaultMaxUploadSize, hashLen: shortHashLen}
}

// storeKey carries a store in a context.
type storeKey struct{}

// WithStore puts the store in ctx, so a record can make its own renditions
// (Image.Rendition). The app installs its store on every request it serves.
func WithStore(ctx context.Context, s *Store) context.Context {
	return context.WithValue(ctx, storeKey{}, s)
}

// StoreFrom returns the store in ctx, or nil when there is none.
func StoreFrom(ctx context.Context) *Store {
	s, _ := ctx.Value(storeKey{}).(*Store)
	return s
}

// SetMaxUploadSize sets the ceiling for a single upload, in bytes. A zero or
// negative value removes the limit. Upload and UploadDocument read a whole file
// into memory before storing it, so this is the knob that decides how large a
// file the process will hold; the admin also caps the request body itself, which
// is what stops an oversized upload before it is read at all.
func (s *Store) SetMaxUploadSize(n int64) { s.maxUploadSize = n }

// MaxUploadSize is the ceiling SetMaxUploadSize set. It exists so a caller that
// has to apply the same limit somewhere else — the admin caps the request body
// too, which is what refuses an oversized upload before it is read — does not
// keep a second copy of the number.
func (s *Store) MaxUploadSize() int64 { return s.maxUploadSize }

// readUpload reads an upload in full, refusing anything past the ceiling.
// It reads one byte more than the limit so that a file of exactly the limit is
// accepted and a file one byte over is refused — a plain io.LimitReader would
// silently truncate instead, storing a corrupt file under a hash that claims
// otherwise.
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
		// The caller may have capped the body itself (http.MaxBytesReader, which
		// the admin uses); that arrives here as a read error, and is the same
		// fact as exceeding the ceiling.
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

// Upload stores a new image and records it in the media library. The file is
// stored under images/original/<hash>.<ext> — the storage root decides where that
// lands, and the site serves it at /media/images/original/... . The original is
// kept apart from the renditions made from it (images/renditions/…), since a
// rendition is disposable and can be regenerated while the original is the record.
// The row is allocated from the registered image model (see model.go), so a
// project that brought its own gets its row — with the fields it added left at
// their zero values, to be filled in on the edit screen.
func (s *Store) Upload(ctx context.Context, title string, r io.Reader, uploadedBy uint) (*Image, error) {
	return s.upload(ctx, title, "", r, uploadedBy)
}

// UploadNamed is Upload for a caller that knows the name the file arrived under,
// which is what puts a readable name in the public URL (see url.go). The name is
// decoration: it never reaches the storage path.
func (s *Store) UploadNamed(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Image, error) {
	return s.upload(ctx, title, filename, r, uploadedBy)
}

// upload does the work; filename is the name the file arrived under, whose slug
// becomes part of the stored name (see url.go).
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
	sum := md5.Sum(data)
	// The title names the stored file when there is one: it is what an editor will look
	// for. An upload without a title is named after the file it arrived as.
	name := filename
	if strings.TrimSpace(title) != "" {
		name = title
	}
	stem := slugStem(name, ext)
	if stem == "" {
		stem = "file"
	}
	path, err := s.uniquePath(ctx, originalDir, stem+ext, sum[:])
	if err != nil {
		return nil, err
	}

	if err := s.saveContent(ctx, path, data); err != nil {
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
	img.OriginalFilename = filepath.Base(strings.ReplaceAll(filename, `\`, "/"))
	if err := s.CreateImage(ctx, record); err != nil {
		_ = s.storage.Delete(ctx, path) // roll back the file
		return nil, fmt.Errorf("media: recording image: %w", err)
	}
	// Made here, where the image is newest and nobody is waiting on a list. A
	// failure is logged, not returned: the image is usable, and the next screen
	// that needs the thumbnail asks for it again.
	if s.hasRenditionsTable() {
		if _, err := s.Thumbnail(ctx, img.ID); err != nil {
			s.logf("thumbnail for image %d: %v", img.ID, err)
		}
	}
	return img, nil
}

// hasRenditionsTable reports whether the renditions table exists. A store can be
// built without it — a test that only uploads, a project whose model declares no
// renditions — and a thumbnail is not worth a failed upload there.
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

// ImageFilter narrows the image library for a picker or a list screen.
type ImageFilter struct {
	// Query searches the title and the alt text.
	Query string
	// Mimes keeps these MIME types, for a chooser that accepts only some
	// formats. Empty keeps every one.
	Mimes []string
	// Limit and Offset page the result; Limit 0 means every matching row.
	Limit  int
	Offset int
}

// ImagesPage returns one page of the library, newest first, and how many images
// match in total. Both the count and the page are narrowed in the database, so a
// large library answers a listing without reading past the rows it returns.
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

// escapeLike escapes the wildcards of a LIKE pattern.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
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
	sum := md5.Sum(encoded)
	path, err := s.uniquePath(ctx, renditionsDir, renditionFilename(img, spec, ext, wantFormat), sum[:])
	if err != nil {
		return nil, err
	}
	if err := s.saveContent(ctx, path, encoded); err != nil {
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

// thumbSpec is the rendition the admin's list previews are made at: 128px for a
// 2x display of a 40px thumbnail, and a `max`, so a smaller image is copied
// rather than enlarged.
const thumbSpec = "max-128x128|format-webp"

// Migrate adds the constraint that makes a rendition's identity its spec:
// one row per (image, spec). AutoMigrate cannot add an index to a table that
// already exists, and the creation below is guarded, so this runs on every
// start and does nothing after the first.
func Migrate(db *gorm.DB) error {
	err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_renditions_image_spec
		ON renditions (image_id, filter_spec)`).Error
	if err != nil {
		return fmt.Errorf("media: indexing renditions: %w", err)
	}
	return nil
}

// Thumbnail returns the small copy of an image that lists show, making it if it
// does not exist yet.
func (s *Store) Thumbnail(ctx context.Context, imageID uint) (*Rendition, error) {
	return s.Rendition(ctx, imageID, thumbSpec)
}

// Thumbnails returns the small copies of several images in one query, keyed by
// image id. An image with no thumbnail yet is absent from the map: the caller
// makes that one on its own.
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

// renditionFilename is a rendition's name: the image's own filename, the spec,
// and the conversion's extension — "Roman_Popov.format-webp.webp". The spec's
// "|" becomes a dot, so "fill-300x150|format-jpeg|quality-60" reads as
// "Roman_Popov.fill-300x150.format-jpeg.quality-60.jpg".
//
// The original filename is recorded at upload for this. Nothing resolves a
// rendition by its name; the row holds the path.
func renditionFilename(img *Image, spec, ext, wantFormat string) string {
	name := img.OriginalFilename
	if name == "" {
		// Stored before the name was recorded: the stored path has it.
		name = nameFromPath(img.File)
	}
	// Reduced to something a path can hold, the way an original's name is: a name
	// that arrives with spaces, a NUL or a separator cannot become a path.
	stem := slugStem(strings.TrimSuffix(name, filepath.Ext(name)), "")
	if stem == "" {
		stem = "file"
	}
	// The extension follows the conversion; without one it follows the source,
	// and the stored path is what the bytes actually are.
	if wantFormat == "" {
		if ext = filepath.Ext(name); ext == "" {
			ext = filepath.Ext(img.File)
		}
	}
	filters := strings.ReplaceAll(spec, "|", ".")
	// A name is not the place for a 255-character spec.
	if room := maxStoredName - len(filters) - len(ext) - 1; len(stem) > room {
		stem = strings.Trim(stem[:max(room, 1)], "-.")
		if stem == "" {
			stem = "file"
		}
	}
	return stem + "." + filters + ext
}

// nameFromPath reads an image's original filename out of a stored path, dropping
// the content hash and extension:
// "images/original/team-photo-1a2b3c4d.jpg" -> "team-photo.jpg".
func nameFromPath(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	// The hash sits between the last dash and the end.
	if i := strings.LastIndex(stem, "-"); i > 0 && isHex(stem[i+1:]) {
		if trimmed := strings.Trim(stem[:i], "-."); trimmed != "" {
			stem = trimmed
		}
	}
	return stem + ext
}

// isHex reports whether s is a non-empty run of hex characters, which is what a
// content hash looks like in a stored name.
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
		s.deleteRenditionFile(ctx, rd.File)
	}
	s.deleteFileIfUnreferenced(ctx, "images", img.File, id)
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

// deleteFileIfUnreferenced removes a stored file, but only once no other record
// points at it. Rows can share a file: the stored name is the content hash, so
// the same bytes uploaded twice in the same month give two images one file.
// Deleting the file for the row that was asked about would leave the other row
// pointing at nothing, so the file outlives the row that introduced it and goes
// when the last reference does.
//
// A checkout that finds no other reference because the other rows were deleted
// first leaves the file in place; a later delete of one of those rows has
// already run and will not run again. Storage that keeps an orphan is a smaller
// problem than a live row whose file is gone.
func (s *Store) deleteFileIfUnreferenced(ctx context.Context, table, path string, exceptID uint) {
	if path == "" {
		return
	}
	// Resolving the model keeps the table name out of the query builder's hands:
	// the registered model may name its own table.
	var model any
	switch table {
	case "images":
		model = NewImage()
	case "documents":
		model = NewDocument()
	default:
		return
	}
	var n int64
	// Excluding the row being deleted is what keeps the count honest on the last
	// reference: without it every file would look referenced by its own row.
	q := s.db.WithContext(ctx).Model(model).Where("file = ?", path)
	if exceptID != 0 {
		q = q.Where("id <> ?", exceptID)
	}
	if err := q.Count(&n).Error; err != nil || n > 0 {
		return
	}
	_ = s.storage.Delete(ctx, path)
}

// deleteRenditionFile removes a rendition's file. A rendition belongs to the
// image it was made from and holds a name of its own, so no other row points at
// this path and there is nothing to check.
func (s *Store) deleteRenditionFile(ctx context.Context, path string) {
	if path == "" {
		return
	}
	_ = s.storage.Delete(ctx, path)
}

// shortHashLen is how many hex characters of the content hash go into a stored
// path: 8, which is 32 bits. That is short enough to stay out of the way in a URL
// and long enough that a collision is not a practical concern at any realistic
// number of files — but it is not long enough to be *impossible*, so
// contentPath checks rather than assumes, and lengthens the name if it ever has
// to. Names are not a security boundary here; the path is built by this package
// from a validated hash, and a collision would only mean one file shadowing
// another that the same uploader put there.
const shortHashLen = 8

// maxStoredName is the longest filename a stored path may carry. A name longer
// than this is refused rather than handed to a filesystem.
const maxStoredName = 255

// uniquePath returns the given name, or that name with a random suffix if a row
// already claims it for other bytes: "photo.jpg", then "photo_k3h9xq2p.jpg".
//
// A random suffix rather than a count, the way Django's storage does it: asking
// for the nth free name would mean n lookups for the nth clash, and a count is
// not stable — delete the first of three and the next upload reuses its name
// while the file that had it is gone. One random name is one lookup, and a clash
// with an existing one is not worth a second thought.
//
// The bytes still decide whether a name can be shared: two uploads of one file
// are one file, two different files that share a name are two.
func (s *Store) uniquePath(ctx context.Context, dir, name string, sum []byte) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidate := name
	for {
		path := dir + "/" + candidate
		if len(candidate) > maxStoredName {
			return "", errors.New("media: no free name is left for this file")
		}
		var owners []string
		if err := s.db.WithContext(ctx).Table(mediaTableKey(dir)).
			Select("file").Where("file = ?", path).Scan(&owners).Error; err != nil {
			return "", fmt.Errorf("media: checking for a name collision: %w", err)
		}
		if len(owners) == 0 {
			return path, nil
		}
		if sum != nil && s.pathHoldsHash(ctx, path, hex.EncodeToString(sum)) {
			return path, nil
		}
		candidate = stem + "_" + randomSuffix(suffixLen) + ext
	}
}

// suffixLen is how many random characters keep one stored name apart from
// another, the same seven Django uses.
const suffixLen = 7

const suffixAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// randomSuffix returns n random characters from suffixAlphabet.
func randomSuffix(n int) string {
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(suffixAlphabet))))
		if err != nil {
			// The system source of randomness is gone; a name that is merely
			// unlikely to repeat still beats failing the upload.
			v = big.NewInt(int64(time.Now().UnixNano() % int64(len(suffixAlphabet))))
		}
		b[i] = suffixAlphabet[v.Int64()]
	}
	return string(b)
}

// pathHoldsHash reports whether the bytes stored at path hash to full.
//
// This is the authoritative collision test, and the only one that can be: it
// compares content rather than trusting the name. It costs one read of an
// existing file, and only when the name is already taken — so never on the
// ordinary path of a file that has not been uploaded before.
func (s *Store) pathHoldsHash(ctx context.Context, path, full string) bool {
	rc, err := s.storage.Get(ctx, path)
	if err != nil {
		return false
	}
	defer rc.Close()
	h := md5.New()
	if _, err := io.Copy(h, rc); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == full
}

// mediaTableKey maps a storage directory to the table whose rows name files in
// it, for the collision check in freePath.
func mediaTableKey(dir string) string {
	switch dir {
	case documentsDir:
		return NewDocument().TableName()
	case renditionsDir:
		// Renditions have their own table: asking the images table about a
		// renditions path finds nothing, and every name would look free.
		return Rendition{}.TableName()
	default:
		return NewImage().TableName()
	}
}

// saveContent writes data to path unless the bytes are already there.
//
// Two things can be at path: nothing, or the very same content. contentPath has
// already established that — a name owned by a row holds bytes whose full hash it
// checked — so an existing file is this file, and rewriting it would only redo
// work that is done.
func (s *Store) saveContent(ctx context.Context, path string, data []byte) error {
	if exists, err := s.storage.Exists(ctx, path); err == nil && exists {
		return nil
	}
	if err := s.storage.Save(ctx, path, bytes.NewReader(data)); err != nil {
		return fmt.Errorf("media: storing upload: %w", err)
	}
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
// stored under documents/<hash>.<ext>, where ext comes from the original filename
// — images and documents are kept in separate trees, since they are separate
// libraries with different rules. Like an image's original, the name is the hash
// of the contents, so the same file is stored once and its URL never changes.
// Image files are rejected: they belong to the Images library, which provides
// renditions and alt text.
func (s *Store) UploadDocument(ctx context.Context, title, filename string, r io.Reader, uploadedBy uint) (*Document, error) {
	data, err := s.readUpload(r)
	if err != nil {
		return nil, err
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
	stem := slugStem(filename, ext)
	if stem == "" {
		stem = "file"
	}
	path, err := s.uniquePath(ctx, documentsDir, stem+ext, sum[:])
	if err != nil {
		return nil, err
	}

	if err := s.saveContent(ctx, path, data); err != nil {
		return nil, err
	}

	doc := NewDocument()
	base := doc.Base()
	base.Title = title
	base.File = path
	base.FileSize = int64(len(data))
	base.MimeType = mime
	base.UploadedBy = uploadedBy
	// What a download is saved as, which the record can change: the stored name
	// is the upload's name and stays as it is.
	base.DownloadFilename = filepath.Base(strings.TrimSpace(filename))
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

// DocumentFilter narrows the document library for a picker or a list screen.
type DocumentFilter struct {
	// Query searches the title.
	Query string
	// Mimes keeps these MIME types, for a chooser that accepts only some file
	// types. Empty keeps every one.
	Mimes []string
	// Limit and Offset page the result; Limit 0 means every matching row.
	Limit  int
	Offset int
}

// DocumentsPage returns one page of the document library, newest first, and how
// many documents match in total — both narrowed in the database.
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
	s.deleteFileIfUnreferenced(ctx, "documents", doc.File, id)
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

// DownloadNameForFile returns the name a download of the file at path should be
// saved under.
//
// For a document that is DownloadFilename, which the record owns and an editor
// can change: the stored name is a content address, and "team-photo-9f8a1c.pdf"
// is not what anyone wants in their downloads folder. A document that has never
// been given one falls back to its title, and an image to its title too, so a
// download is never named by the hash alone.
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
