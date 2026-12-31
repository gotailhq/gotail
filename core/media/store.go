package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/streamfield"
	"gotail.org/internal/logs"
	"gotail.org/internal/lookup"
	"gotail.org/internal/trash"
)

// Renditions can be made again from the original, so they are kept apart from it.
const (
	originalDir   = "images/original"
	renditionsDir = "images/renditions"
	documentsDir  = "documents"
)

// DefaultMaxUploadSize is the upload limit unless SetMaxUploadSize changes it. An image is read into memory as a whole.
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

// Store is the library. A statement of GORM has one of its own, on its connection, see gorm.go.
type Store struct {
	db *gorm.DB
	*shared
}

// shared is what all stores of one library have together.
type shared struct {
	storage StorageBackend
	// maxUploadSize is in bytes; zero or negative means no limit.
	maxUploadSize int64
	busy          claims
	atWork        chan struct{} // an entry for each million pixels, see room
	entering      chan struct{}
	originals     chan struct{}             // an entry for each one that waits in memory for its room
	hung          atomic.Pointer[time.Time] // when it has not answered the last time
	ahead         sync.WaitGroup            // of makeNext
	begun         claims                    // by makeNext, not long ago
	hasTrash      bool
}

func NewStore(db *gorm.DB, storage StorageBackend) *Store {
	if _, isLocal := storage.(*LocalBackend); !isLocal && storage != nil {
		storage = careful{storage}
	}
	s := &Store{db, &shared{
		storage: storage, maxUploadSize: DefaultMaxUploadSize, hasTrash: trash.On(),
		atWork: make(chan struct{}, megapixelsAtWork), entering: make(chan struct{}, 1), originals: make(chan struct{}, 2),
	}}
	s.know()
	return s
}

// on is s with another handle.
func (s *Store) on(db *gorm.DB) *Store { return &Store{db, s.shared} }

// megapixelsAtWork is how much of all pictures together may be in memory at the same time: two photos of a phone.
// A million pixels takes 2 to 8 MB as a rule, and Go may keep as much again. A larger picture is at work alone.
const megapixelsAtWork = 25

// room waits until there is memory and a processor for a picture of w x h. They are its own until leave.
func (s *Store) room(ctx context.Context, w, h int) (leave func(), err error) {
	size := min(max(w*h/1_000_000, megapixelsAtWork/runtime.GOMAXPROCS(0), 1), megapixelsAtWork)
	taken := 0
	leave = func() {
		for range taken {
			<-s.atWork
		}
	}
	// One after the other, or two large pictures could wait for each other with half of the room each.
	select {
	case s.entering <- struct{}{}:
		defer func() { <-s.entering }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for ; taken < size; taken++ {
		select {
		case s.atWork <- struct{}{}:
		case <-ctx.Done():
			leave()
			return nil, ctx.Err()
		}
	}
	if w*h > 8_000_000 {
		runtime.GC() // or the picture from before is still in memory beside this one. It takes a few milliseconds, and this one some hundred.
	}
	return leave, nil
}

func (s *Store) logf(format string, args ...any) {
	logs.Default().Error("gotail media: " + fmt.Sprintf(format, args...))
}

// SetMaxUploadSize limits a single upload, in bytes; zero or negative means no limit.
func (s *Store) SetMaxUploadSize(n int64) {
	if n > 1<<50 {
		n = 0 // no upload is that large, and what checks the limit adds to it
	}
	s.maxUploadSize = n
}

func (s *Store) MaxUploadSize() int64 { return s.maxUploadSize }

func (s *Store) FileURL(path string) string {
	if s.storage == nil {
		return localURL(path)
	}
	return s.storage.URL(path)
}

func (s *Store) Storage() StorageBackend {
	if c, ok := s.storage.(careful); ok {
		return c.StorageBackend
	}
	return s.storage
}

// DownloadNameForFile returns the name a download of the file at path should be saved
// under: a document's DownloadFilename, or else the record's title. A rendition has none.
func (s *Store) DownloadNameForFile(ctx context.Context, path string) string {
	doc, img := NewDocument(), NewImage()
	if err := lookup.First(s.db.WithContext(ctx).Where("file = ?", path), doc); err == nil {
		if name := doc.Base().DownloadFilename; strings.TrimSpace(name) != "" {
			return name
		}
		return doc.Base().Title
	}
	if err := lookup.First(s.db.WithContext(ctx).Where("file = ?", path), img); err == nil {
		return img.Base().Title
	}
	return ""
}

// openFile returns r and its size if it is a file, on the disk or in memory, and nil for something that can only be read once.
func (s *Store) openFile(r io.Reader) (io.ReadSeeker, int64, error) {
	file, ok := r.(io.ReadSeeker)
	if !ok {
		return nil, 0, nil
	}
	if at, err := file.Seek(0, io.SeekCurrent); err != nil || at != 0 {
		return nil, 0, nil // such as a pipe, or the rest of a file
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("media: reading upload: %w", err)
	}
	if s.maxUploadSize > 0 && size > s.maxUploadSize {
		return nil, 0, &TooLargeError{Limit: s.maxUploadSize, Size: size}
	}
	return file, size, nil
}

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

// storable drops what PostgreSQL cannot store: NUL characters and broken UTF-8.
func storable(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

// maxStoredName is the longest filename a stored path may carry.
const maxStoredName = 255

// freeName returns dir/name, or that with a random suffix when the name is taken. It stays taken
// until release, which the caller calls once a row names the file. trashed is the entry of the
// trash bin that the file comes from, or 0.
func (s *Store) freeName(ctx context.Context, db *gorm.DB, dir, name string, trashed uint) (path string, release func(), err error) {
	candidate := name
	for range 100 { // the second one is free, unless the storage says so of every name
		if len(candidate) > maxStoredName {
			break
		}
		path = dir + "/" + candidate
		candidate = withSuffix(name)
		release, _ = s.busy.take(path)
		if release == nil {
			continue
		}
		taken, err := isNamed(db, dir, path)
		if err == nil && !taken {
			taken, err = isFormer(db, path)
		}
		if err == nil && !taken {
			taken, err = s.isNamedInTrash(db, path, trashed)
		}
		if err == nil && !taken && s.storage != nil {
			taken, err = s.storage.Exists(ctx, path)
		}
		if err != nil {
			release()
			return "", nil, fmt.Errorf("media: checking for a name collision: %w", err)
		}
		if !taken {
			return path, release, nil
		}
		release()
	}
	return "", nil, errors.New("media: no free name is left for this file")
}

func withSuffix(name string) string {
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext) + "_" + strings.ToLower(rand.Text()[:7]) + ext
}

// saveNew stores a new file, whose path freeName finds.
func (s *Store) saveNew(ctx context.Context, db *gorm.DB, dir, name string, file io.ReadSeeker) (path string, release func(), err error) {
	if _, isLocal := s.storage.(*LocalBackend); !isLocal {
		if file, err = inMemory(file); err != nil {
			return "", nil, fmt.Errorf("media: reading upload: %w", err)
		}
	}
	for range 10 {
		path, release, err = s.freeName(ctx, db, dir, name, 0)
		if err != nil {
			return "", nil, err
		}
		if _, err = file.Seek(0, io.SeekStart); err == nil {
			err = s.storage.Save(ctx, path, file)
		}
		if err == nil {
			return path, release, nil
		}
		defer release() // not before the end, or the next turn would try this name again
		if !errors.Is(err, fs.ErrExist) {
			s.deleteFile(ctx, dir, path)
			break
		} // else another program was faster
	}
	return "", nil, fmt.Errorf("media: storing upload: %w", err)
}

// inMemory is for a storage of the project. One that sends the file with net/http has a Content-Length from a bytes.Reader only, and S3
// takes nothing without that.
func inMemory(file io.ReadSeeker) (io.ReadSeeker, error) {
	switch already := file.(type) {
	case *bytes.Reader:
		return already, nil
	case buffered:
		return already.Reader, nil
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	data := make([]byte, size)
	_, err = io.ReadFull(file, data)
	return bytes.NewReader(data), err
}

// isNamed reports whether a row names the file at path, which lies in dir.
func isNamed(db *gorm.DB, dir, path string) (bool, error) {
	table := NewImage().TableName()
	switch dir {
	case documentsDir:
		table = NewDocument().TableName()
	case renditionsDir:
		table = StoredRendition{}.TableName()
	}
	var n int64
	err := db.Table(table).Where("file = ?", path).Count(&n).Error
	return n > 0, err
}

// isNamedInTrash reports whether the file at path is in the trash bin, in another entry than except.
// It keeps its name there: browsers would show it at the address of a new one for a while.
func (s *Store) isNamedInTrash(db *gorm.DB, path string, except uint) (bool, error) {
	if !s.hasTrash {
		return false, nil
	}
	var n int64
	err := db.Model(&trash.Entry{}).
		Where("kind IN ? AND id <> ? AND data LIKE ?", []string{trash.Image, trash.Document}, except, `%"`+path+`"%`).
		Count(&n).Error
	return n > 0, err
}

// deleteFile removes a stored file unless a row still names it. A failure is only logged.
func (s *Store) deleteFile(ctx context.Context, dir, path string) {
	if path == "" {
		return
	}
	// The file goes even when the request that caused this is over.
	ctx = context.WithoutCancel(ctx)
	named, err := isNamed(s.db.WithContext(ctx), dir, path)
	if err == nil && !named {
		err = s.storage.Delete(ctx, path)
	}
	if err != nil {
		s.logf("removing %s: %v", path, err)
	}
}

// LibraryFilter narrows the images or the documents for a picker or a list screen.
type LibraryFilter struct {
	// IDs keeps these files; none keeps every one.
	IDs []uint
	// Query searches the title, and the alt text of an image.
	Query string
	// Formats keeps only the files of these formats, such as "pdf" or "jpeg"; none keeps every one.
	Formats []string
	// Limit and Offset page the result; Limit 0 means every matching row.
	Limit  int
	Offset int
}

// find fills out, and returns how many rows match in total.
func (f LibraryFilter) find(q *gorm.DB, out any, searched ...string) (int, error) {
	if len(f.IDs) > 0 {
		q = q.Where("id IN ?", f.IDs)
	}
	if f.Query != "" {
		q = q.Where(lookup.Contains(f.Query, searched...))
	}
	if len(f.Formats) > 0 {
		var ends []clause.Expression
		for _, format := range f.Formats {
			for _, ext := range streamfield.ExtsOf(format) {
				ends = append(ends, clause.Like{Column: "file", Value: "%." + ext})
			}
		}
		q = q.Where(clause.And(clause.Or(ends...)))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return 0, err
	}
	if f.Limit > 0 {
		q = q.Limit(f.Limit).Offset(f.Offset)
	}
	return int(total), q.Order("id DESC").Find(out).Error
}
