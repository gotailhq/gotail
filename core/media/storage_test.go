package media

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// After that both paths are of one file, and writing to the second one would empty it.
func TestACopyOnTheDiskIsNeverWrittenOver(t *testing.T) {
	disk, ctx := NewLocalBackend(t.TempDir()), context.Background()
	s := &Store{shared: &shared{storage: disk}}
	if err := errors.Join(disk.Save(ctx, "a.txt", strings.NewReader("Fish")), s.copyFile(ctx, "a.txt", "trash/a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := s.copyFile(ctx, "trash/a.txt", "a.txt"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("copying it back: %v", err)
	}
	for _, path := range []string{"a.txt", "trash/a.txt"} {
		if got, err := s.readFile(ctx, path); err != nil || string(got) != "Fish" {
			t.Errorf("%s has %q, %v", path, got, err)
		}
	}
}

type readerFunc func([]byte) (int, error)

func (read readerFunc) Read(p []byte) (int, error) { return read(p) }

// A visitor may ask for a copy that is just being made again, because pages have its address.
func TestAFileGetsItsNameWhenItIsComplete(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	disk, text := NewLocalBackend(dir), iotest.OneByteReader(strings.NewReader("Fish"))
	err := disk.Save(ctx, "a.txt", readerFunc(func(p []byte) (int, error) {
		if there, err := disk.Exists(ctx, "a.txt"); there || err != nil {
			t.Errorf("half of the file is there: %v, %v", there, err)
		}
		return text.Read(p)
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Save(ctx, "a.txt", strings.NewReader("Meat")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second file with this name: %v", err)
	}
	if err := disk.Save(ctx, "b.txt", io.MultiReader(strings.NewReader("Me"), iotest.ErrReader(io.ErrUnexpectedEOF))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a file that breaks off: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("there are %v, %v", files, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(got) != "Fish" {
		t.Errorf("the file has %q, %v", got, err)
	}
}
