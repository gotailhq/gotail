package media_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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

// differentJPEG returns w×h of blue, for the cases that need two images of the
// same size whose pixels differ.
func differentJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{B: 255, A: 255})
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
		{"format-webp", []media.Filter{{Op: "format", Format: "webp"}}},
		{"format-jpeg", []media.Filter{{Op: "format", Format: "jpeg"}}},
		{"format-png", []media.Filter{{Op: "format", Format: "png"}}},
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

	// "original" is gone: it named the source, which is what asking for no
	// rendition already gets, and a rendition of it was a re-encode.
	for _, bad := range []string{"", "bogus", "width-x", "fill-300", "format-gif", "format-jpg", "quality-150", "original"} {
		if _, err := media.ParseFilter(bad); err == nil {
			t.Errorf("ParseFilter(%q) should fail", bad)
		}
	}
}

func TestLocalBackend(t *testing.T) {
	ctx := context.Background()
	s := media.NewLocalBackend(t.TempDir())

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

// TestLocalBackendRejectsTraversalOnEveryOperation pins the guard that the
// unauthenticated /media/* route depends on: serveMedia hands the URL's path
// straight to Get, so a path that escapes the root would be an arbitrary file
// read. Every operation goes through safePath, and each of these must fail.
func TestLocalBackendRejectsTraversalOnEveryOperation(t *testing.T) {
	root := t.TempDir()
	s := media.NewLocalBackend(root)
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
	storage := media.NewLocalBackend(t.TempDir())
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

	// jpeg and png conversions.
	rd6, err := s.Rendition(ctx, img.ID, "width-50|format-jpeg|quality-80")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rd6.File, ".jpg") {
		t.Errorf("jpeg file = %q", rd6.File)
	}

	// A transparent png converted to jpeg comes out on white, not on whatever
	// the encoder leaves where the alpha was.
	tr := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 20; x < 40; x++ {
			tr.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, tr); err != nil {
		t.Fatal(err)
	}
	trImg, err := s.UploadNamed(ctx, "Transparent", "t.png", bytes.NewReader(pngBuf.Bytes()), 0)
	if err != nil {
		t.Fatal(err)
	}
	rd7, err := s.Rendition(ctx, trImg.ID, "format-jpeg")
	if err != nil {
		t.Fatal(err)
	}
	rc7, err := storage.Get(ctx, rd7.File)
	if err != nil {
		t.Fatal(err)
	}
	var jpegBuf bytes.Buffer
	_, _ = jpegBuf.ReadFrom(rc7)
	_ = rc7.Close()
	dec, err := jpeg.Decode(bytes.NewReader(jpegBuf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := dec.At(2, 10).RGBA()
	if r>>8 != 255 || g>>8 != 255 || b>>8 != 255 {
		t.Errorf("transparent area = %d,%d,%d, want white", r>>8, g>>8, b>>8)
	}

	rd8, err := s.Rendition(ctx, img.ID, "width-20|format-png")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rd8.File, ".png") {
		t.Errorf("png file = %q", rd8.File)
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

// TestOneRowPerSpec: a rendition is its spec, so the table refuses a second row
// for the same (image, spec) rather than keeping two answers to one question.
func TestOneRowPerSpec(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{})

	img := media.NewImage().Base()
	img.Title = "Photo"
	img.File = "images/original/photo-abc.jpg"
	img.MimeType = "image/jpeg"
	if err := db.Create(img).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&media.Rendition{ImageID: img.ID, FilterSpec: "width-50", File: "images/renditions/one.jpg"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&media.Rendition{ImageID: img.ID, FilterSpec: "width-50", File: "images/renditions/two.jpg"}).Error; err == nil {
		t.Error("a second row for the same spec was accepted")
	}
	// A different spec, and the same spec on another image, are both fine.
	if err := db.Create(&media.Rendition{ImageID: img.ID, FilterSpec: "width-60", File: "images/renditions/three.jpg"}).Error; err != nil {
		t.Errorf("a different spec was refused: %v", err)
	}
	other := media.NewImage().Base()
	other.Title = "Other"
	other.File = "images/original/other-def.jpg"
	other.MimeType = "image/jpeg"
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&media.Rendition{ImageID: other.ID, FilterSpec: "width-50", File: "images/renditions/four.jpg"}).Error; err != nil {
		t.Errorf("the same spec on another image was refused: %v", err)
	}
}

// TestRenditionsInOneCall: several sizes in one call come back in the order
// asked for, and a spec named twice is made once.
func TestRenditionsInOneCall(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{})
	s := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	ctx := media.WithStore(context.Background(), s)

	img, err := s.Upload(ctx, "Photo", bytes.NewReader(makeJPEG(t, 400, 300)), 1)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.GetImage(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}

	specs := []string{"width-50", "height-25", "fill-30x20", "width-50", "max-40x40"}
	urls, err := rec.Renditions(ctx, specs...)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != len(specs) {
		t.Fatalf("got %d urls for %d specs", len(urls), len(specs))
	}
	for i, spec := range specs {
		if urls[i] == "" {
			t.Errorf("urls[%d] (%s) is empty", i, spec)
		}
	}
	// The same spec twice is the same URL, and the order is the order asked.
	if urls[0] != urls[3] {
		t.Errorf("width-50 twice gave %q and %q", urls[0], urls[3])
	}

	// Every spec has exactly one row: the duplicate was not generated twice.
	// The upload's own thumbnail is a rendition too, so it is expected here.
	var rows []media.Rendition
	if err := db.Where("image_id = ?", img.ID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, r := range rows {
		seen[r.FilterSpec]++
	}
	for spec, n := range seen {
		if n != 1 {
			t.Errorf("%s has %d rows, want 1", spec, n)
		}
	}
	delete(seen, "max-128x128|format-webp") // made at upload
	if len(seen) != 4 {
		t.Errorf("%d distinct renditions, want 4: %v", len(seen), seen)
	}

	// Sizes are what was asked for.
	dims := map[string][2]int{"width-50": {50, 38}, "height-25": {33, 25}, "fill-30x20": {30, 20}, "max-40x40": {40, 30}}
	for _, r := range rows {
		want, ok := dims[r.FilterSpec]
		if !ok {
			continue
		}
		if r.Width != want[0] || r.Height != want[1] {
			t.Errorf("%s = %dx%d, want %dx%d", r.FilterSpec, r.Width, r.Height, want[0], want[1])
		}
	}
}

// TestRenditionsManySpecs: a whole srcset in one call.
func TestRenditionsManySpecs(t *testing.T) {
	db := testutil.NewTestDB(t, &media.Image{}, &media.Rendition{})
	s := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	ctx := media.WithStore(context.Background(), s)

	img, err := s.Upload(ctx, "Photo", bytes.NewReader(makeJPEG(t, 200, 200)), 1)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.GetImage(ctx, img.ID)
	if err != nil {
		t.Fatal(err)
	}

	var specs []string
	for w := 10; w <= 100; w += 10 {
		specs = append(specs, fmt.Sprintf("width-%d", w))
	}
	urls, err := rec.Renditions(ctx, specs...)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != len(specs) {
		t.Fatalf("got %d urls for %d specs", len(urls), len(specs))
	}
	for i := range urls {
		if urls[i] == "" {
			t.Errorf("urls[%d] (%s) is empty", i, specs[i])
		}
	}

	var n int64
	if err := db.Model(&media.Rendition{}).
		Where("image_id = ? AND filter_spec LIKE 'width-%'", img.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if int(n) != len(specs) {
		t.Errorf("%d rows, want %d", n, len(specs))
	}
}
