package media

import (
	"context"
	"errors"
	"io"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/streamfield"
	"gotail.org/internal/plain"
	"gotail.org/internal/references"
	"gotail.org/internal/slugs"
	"gotail.org/internal/together"
)

// URL is the public URL of an image, or an empty string when it has no file.
func (i Image) URL() string { return storedURL(i.File) }

func (d Document) URL() string { return storedURL(d.File) }

// storedURL asks the backend the app installed, or uses localURL when there is none.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	if s := defaultStore.Load(); s != nil {
		return s.FileURL(storedPath)
	}
	return localURL(storedPath)
}

// localURL is the disk backend's convention: a file is served at /media/<path>.
func localURL(storedPath string) string {
	return "/media/" + strings.TrimPrefix(strings.TrimSpace(storedPath), "/")
}

// UseDefaultStore sets the process-wide store: a field knows only the ID of its image.
func UseDefaultStore(s *Store) { defaultStore.Store(s) }

var defaultStore atomic.Pointer[Store]

// library is the store that a field asks. A program without gotail.New gets one that has no storage: it knows the addresses of all
// files, and the site makes a new size of an image when somebody asks for it, see planned.
func library() *Store {
	if s := defaultStore.Load(); s != nil {
		return s
	}
	if db := plain.DB(); db != nil {
		return NewStore(db, nil)
	}
	return nil
}

// QueryClauses is for GORM: a program without gotail.New has the database from here.
func (ImageRef) QueryClauses(*schema.Field) []clause.Interface    { return plain.Clauses() }
func (DocumentRef) QueryClauses(*schema.Field) []clause.Interface { return plain.Clauses() }

func init() {
	references.Refers[ImageRef](ImageTable)
	references.Refers[DocumentRef](DocumentTable)
	streamfield.WithoutApp(func(r *streamfield.Resolvers) {
		s := library()
		r.Media, r.Document = s.Shown, s.document
	})
}

func (s *Store) document(ctx context.Context, id uint) (url, title string, err error) {
	m := NewDocument()
	if err := together.First(s.db.WithContext(ctx), m, id); err != nil {
		return "", "", err
	}
	return m.Base().URL(), m.Base().Title, nil
}

func (s *Store) imageType(ctx context.Context, id uint) (ext string, err error) {
	m := NewImage()
	err = together.First(s.db.WithContext(ctx), m, id)
	return path.Ext(m.Base().File), err
}

// firstSlug is the slug of the first name that has one, at most 60 characters long, or "file".
func firstSlug(names ...string) string {
	for _, name := range names {
		if s := slugs.Of(name); s != "" {
			return strings.TrimRight(s[:min(len(s), 60)], "-")
		}
	}
	return "file"
}

// baseName is the last element of a client's path, which may use backslashes. It is empty
// for an empty path.
func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

func withoutExt(filename string) string {
	return strings.TrimSuffix(filename, filepath.Ext(filename))
}

// safeExt reports whether an extension is short and holds only ASCII letters and digits.
func safeExt(ext string) bool {
	return len(ext) >= 2 && len(ext) <= 10 && slugs.Of(ext[1:]) == strings.ToLower(ext[1:])
}

// Open is the file of the image, as it was uploaded. Close it when you are done.
func (i Image) Open() (io.ReadCloser, error) { return open(i.File) }

// Open is the file of the document. Close it when you are done.
func (d Document) Open() (io.ReadCloser, error) { return open(d.File) }

func open(file string) (io.ReadCloser, error) {
	s := defaultStore.Load()
	switch {
	case s == nil || s.storage == nil:
		return nil, errors.New("media: only the program with gotail.New can open a file, because it knows where the files are")
	case file == "":
		return nil, errors.New("media: there is no file, because this was not read from the database")
	}
	return s.storage.Get(context.Background(), file)
}
