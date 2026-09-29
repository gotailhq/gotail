// Package media implements the media library: image upload, renditions with
// a rendition filter syntax, and pluggable storage backends.
package media

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// StorageBackend abstracts where media files live.
type StorageBackend interface {
	Save(ctx context.Context, path string, reader io.Reader) error
	Get(ctx context.Context, path string) (io.ReadCloser, error)
	Delete(ctx context.Context, path string) error
	URL(path string) string
	Exists(ctx context.Context, path string) (bool, error)
}

// LocalBackend stores files under a local root directory. Paths are relative
// to the root; URL() maps them to /media/<path>. The paths carry the kind —
// images/original/<hash>.<ext> for uploads, images/renditions/<hash>.<ext> for
// the sizes made from them, documents/<hash>.<ext> for the document library — so
// what a URL points at is readable from the URL, and an original is never
// confused with something derived from it. The name is the hash of the contents,
// so a path is stable for as long as the bytes are: no date, and nothing to
// break when a file is re-uploaded later.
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

// Save writes reader to root/path, creating parent directories.
func (s *LocalBackend) Save(_ context.Context, path string, reader io.Reader) error {
	full, err := s.safePath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("media: creating directory: %w", err)
	}
	f, err := os.Create(full)
	if err != nil {
		return fmt.Errorf("media: creating file: %w", err)
	}
	defer f.Close()
	if _, err := io.Copy(f, reader); err != nil {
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

// URL maps a storage path to its public URL: the local convention, which the
// site serves from disk (see localURL).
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
