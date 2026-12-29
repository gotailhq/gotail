// Package media implements the media library: image upload, renditions with
// a rendition filter syntax, and pluggable storage backends.
package media

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// StorageBackend abstracts where media files live.
type StorageBackend interface {
	// Save may refuse to write over a file that is there, with an error that is fs.ErrExist. GoTail then takes another path.
	Save(ctx context.Context, path string, reader io.Reader) error
	Get(ctx context.Context, path string) (io.ReadCloser, error)
	Delete(ctx context.Context, path string) error // a file that is not there is no error
	URL(path string) string
	Exists(ctx context.Context, path string) (bool, error) // an error means that the storage does not answer
}

// careful makes an error of a panic in the storage of a project, or one file could keep everything after it from its turn.
type careful struct{ StorageBackend }

func (c careful) Save(ctx context.Context, path string, reader io.Reader) (err error) {
	defer caught(&err)
	return c.StorageBackend.Save(ctx, path, reader)
}

func (c careful) Get(ctx context.Context, path string) (file io.ReadCloser, err error) {
	defer caught(&err)
	return c.StorageBackend.Get(ctx, path)
}

func (c careful) Delete(ctx context.Context, path string) (err error) {
	defer caught(&err)
	return c.StorageBackend.Delete(ctx, path)
}

func (c careful) Exists(ctx context.Context, path string) (there bool, err error) {
	defer caught(&err)
	return c.StorageBackend.Exists(ctx, path)
}

func caught(err *error) {
	if v := recover(); v != nil {
		*err = fmt.Errorf("media: the storage has panicked: %v\n%s", v, debug.Stack())
	}
}

// LocalBackend stores files under a local root directory. Paths are relative
// to the root; URL() maps them to /media/<path>.
type LocalBackend struct {
	root string
}

// NewLocalBackend builds a backend rooted at dir.
func NewLocalBackend(dir string) *LocalBackend {
	return &LocalBackend{root: dir}
}

// safePath joins the root with path, rejecting traversal outside the root.
func (s *LocalBackend) safePath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", fmt.Errorf("media: empty storage path")
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if seg == ".." {
			return "", fmt.Errorf("media: unsafe storage path %q", path)
		}
	}
	full := filepath.Join(s.root, filepath.FromSlash(filepath.Clean("/"+p)))
	rel, err := filepath.Rel(s.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("media: unsafe storage path %q", path)
	}
	return full, nil
}

// Save writes reader to a new file at root/path, creating parent directories. The error is fs.ErrExist if there is one already.
// The file gets its name when it is complete, because visitors may know the address already.
func (s *LocalBackend) Save(_ context.Context, path string, reader io.Reader) error {
	full, err := s.safePath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("media: creating directory: %v", err) // no %w: it can be fs.ErrExist, when the folder is a link to a disk that is gone
	}
	unfinished := filepath.Join(filepath.Dir(full), "."+rand.Text())
	defer os.Remove(unfinished)
	if err := write(unfinished, reader); err != nil {
		return err
	}
	if err = os.Link(unfinished, full); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	f, err := os.Open(unfinished) // not every disk can give a file two names: there it grows under its own
	if err != nil {
		return fmt.Errorf("media: reading file: %w", err)
	}
	defer f.Close()
	return write(full, f)
}

func write(newFile string, reader io.Reader) error {
	f, err := os.OpenFile(newFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return fmt.Errorf("media: creating file: %w", err)
	}
	_, err = io.Copy(f, reader)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("media: writing file: %w", err)
	}
	return nil
}

// Get opens root/path for reading.
func (s *LocalBackend) Get(_ context.Context, path string) (io.ReadCloser, error) {
	full, err := s.safePath(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, fmt.Errorf("media: opening file: %w", err)
	}
	if info, err := f.Stat(); err != nil || info.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("media: %s is not a file", path)
	}
	return f, nil
}

// Delete removes root/path. Missing files are not an error.
func (s *LocalBackend) Delete(_ context.Context, path string) error {
	full, err := s.safePath(path)
	if err != nil {
		return err
	}
	err = os.Remove(full)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("media: deleting file: %w", err)
	}
	return nil
}

// link gives a file a second path, and there is still only one file. Not every disk can do that.
func (s *LocalBackend) link(from, to string) error {
	old, errOld := s.safePath(from)
	full, errNew := s.safePath(to)
	if err := errors.Join(errOld, errNew); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.Link(old, full)
}

// URL maps a storage path to its public URL.
func (s *LocalBackend) URL(path string) string {
	return localURL(path)
}

// Exists reports whether root/path exists.
func (s *LocalBackend) Exists(_ context.Context, path string) (bool, error) {
	full, err := s.safePath(path)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
