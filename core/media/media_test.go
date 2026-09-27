package media_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chai2010/webp"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/internal/testutil"
)

// makeJPEG returns a solid red w×h JPEG.
func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseFilter(t *testing.T) {
	cases := []struct {
		spec string
		want []media.Filter
	}{
		{"width-800", []media.Filter{{Op: "width", Width: 800}}},
		{"height-600", []media.Filter{{Op: "height", Height: 600}}},
		{"fill-300x200", []media.Filter{{Op: "fill", Width: 300, Height: 200}}},
		{"max-800x600", []media.Filter{{Op: "max", Width: 800, Height: 600}}},
		{"original", []media.Filter{{Op: "original"}}},
		{"format-webp", []media.Filter{{Op: "format", Format: "webp"}}},
		{"quality-80", []media.Filter{{Op: "quality", Quality: 80}}},
		{"width-50|format-webp|quality-70", []media.Filter{
			{Op: "width", Width: 50}, {Op: "format", Format: "webp"}, {Op: "quality", Quality: 70},
		}},
	}
	for _, c := range cases {
		got, err := media.ParseFilter(c.spec)
		if err != nil {
			t.Errorf("ParseFilter(%q): %v", c.spec, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("ParseFilter(%q) = %+v", c.spec, got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ParseFilter(%q)[%d] = %+v, want %+v", c.spec, i, got[i], c.want[i])
			}
		}
	}

	for _, bad := range []string{"", "bogus", "width-x", "fill-300", "format-png", "quality-150"} {
		if _, err := media.ParseFilter(bad); err == nil {
			t.Errorf("ParseFilter(%q) should fail", bad)
		}
	}
}

func TestLocalStorage(t *testing.T) {
	ctx := context.Background()
	s := media.NewLocalStorage(t.TempDir())

	if err := s.Save(ctx, "a/b/c.txt", bytes.NewReader([]byte("hello"))); err != nil {
		t.Fatal(err)
	}
	ok, err := s.Exists(ctx, "a/b/c.txt")
	if err != nil || !ok {
		t.Fatalf("Exists = %v, %v", ok, err)
	}

	rc, err := s.Get(ctx, "a/b/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(rc)
	_ = rc.Close()
	if buf.String() != "hello" {
		t.Errorf("Get = %q", buf.String())
	}

	if s.URL("a/b/c.txt") != "/media/a/b/c.txt" {
		t.Errorf("URL = %q", s.URL("a/b/c.txt"))
	}

	if err := s.Delete(ctx, "a/b/c.txt"); err != nil {
		t.Fatal(err)
	}
	ok, _ = s.Exists(ctx, "a/b/c.txt")
	if ok {
		t.Error("file still exists after delete")
	}

	// Path traversal is rejected.
	if err := s.Save(ctx, "../../evil.txt", bytes.NewReader([]byte("x"))); err == nil {
		t.Error("traversal save should fail")
	}
}

// TestLocalStorageRejectsTraversalOnEveryOperation pins the guard that the
// unauthenticated /media/* route depends on: serveMedia hands the URL's path
// straight to Get, so a path that escapes the root would be an arbitrary file
// read. Every operation goes through safePath, and each of these must fail.
func TestLocalStorageRejectsTraversalOnEveryOperation(t *testing.T) {
	root := t.TempDir()
	s := media.NewLocalStorage(root)
	ctx := context.Background()

	// A file outside the root that must stay unreachable.
	outside := filepath.Join(filepath.Dir(root), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"../secret.txt",
		"../../secret.txt",
		"a/../../secret.txt",
		"..\\secret.txt",
		"a\\..\\..\\secret.txt",
		"/../secret.txt",
		"images/../../../secret.txt",
	} {
		if _, err := s.Get(ctx, path); err == nil {
			t.Errorf("Get(%q) should be refused", path)
		}
		if err := s.Save(ctx, path, bytes.NewReader([]byte("x"))); err == nil {
			t.Errorf("Save(%q) should be refused", path)
		}
		if err := s.Delete(ctx, path); err == nil {
			t.Errorf("Delete(%q) should be refused", path)
		}
	}

	// Nothing was written outside the root, and the outside file is untouched.
	if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
		t.Errorf("file outside the root was affected: %q %v", data, err)
	}
}

func TestStoreUploadAndRenditions(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{})
	storage := media.NewLocalStorage(t.TempDir())
	s := media.NewStore(db, storage)
	ctx := context.Background()

	data := makeJPEG(t, 100, 50)
	img, err := s.Upload(ctx, "Test Image", bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	if img.Width != 100 || img.Height != 50 || img.MimeType != "image/jpeg" {
		t.Fatalf("upload = %+v", img)
	}

	got, err := s.GetImage(ctx, img.ID)
	if err != nil || got.Title != "Test Image" {
		t.Fatalf("GetImage = %+v, %v", got, err)
	}

	// width-50: 100x50 -> 50x25.
	rd, err := s.Rendition(ctx, img.ID, "width-50")
	if err != nil {
		t.Fatal(err)
	}
	if rd.Width != 50 || rd.Height != 25 {
		t.Errorf("rendition dims = %dx%d", rd.Width, rd.Height)
	}

	// Cached: second call returns the same file.
	rd2, err := s.Rendition(ctx, img.ID, "width-50")
	if err != nil {
		t.Fatal(err)
	}
	if rd2.File != rd.File || rd2.ID != rd.ID {
		t.Errorf("rendition not cached: %+v vs %+v", rd, rd2)
	}

	// fill-40x20: exact crop.
	rd3, err := s.Rendition(ctx, img.ID, "fill-40x20")
	if err != nil {
		t.Fatal(err)
	}
	if rd3.Width != 40 || rd3.Height != 20 {
		t.Errorf("fill dims = %dx%d", rd3.Width, rd3.Height)
	}

	// max-80x80 on a 100x50 image: fits width-wise -> 80x40.
	rd4, err := s.Rendition(ctx, img.ID, "max-80x80")
	if err != nil {
		t.Fatal(err)
	}
	if rd4.Width != 80 || rd4.Height != 40 {
		t.Errorf("max dims = %dx%d", rd4.Width, rd4.Height)
	}

	// webp conversion.
	rd5, err := s.Rendition(ctx, img.ID, "width-50|format-webp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rd5.File, ".webp") {
		t.Errorf("webp file = %q", rd5.File)
	}
	rc, err := storage.Get(ctx, rd5.File)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(rc)
	_ = rc.Close()
	if _, err := webp.Decode(bytes.NewReader(buf.Bytes())); err != nil {
		t.Errorf("webp decode failed: %v", err)
	}

	// Delete removes image, renditions, and files.
	if err := s.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetImage(ctx, img.ID); err == nil {
		t.Error("image still present after delete")
	}
	ok, _ := storage.Exists(ctx, rd.File)
	if ok {
		t.Error("rendition file still present after delete")
	}
}
