package media

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

// After that both paths are of one file, and writing to the second one would empty it.
func TestACopyOnTheDiskIsNeverWrittenOver(t *testing.T) {
	disk, ctx := NewLocalBackend(t.TempDir()), context.Background()
	s := &Store{storage: disk}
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
