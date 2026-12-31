package media_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/internal/testutil"
)

// focus stores an image with this focal point, or without one.
func focus(t *testing.T, store *media.Store, img *media.Image, at ...int) {
	t.Helper()
	img.FocalPointX, img.FocalPointY = nil, nil
	if len(at) == 2 {
		img.FocalPointX, img.FocalPointY = &at[0], &at[1]
	}
	stored, err := store.ImageByID(context.Background(), img.ID)
	if err != nil {
		t.Fatal(err)
	}
	*stored.Base() = *img
	if err := store.DB().Save(stored).Error; err != nil {
		t.Fatal(err)
	}
}

// Browsers, and pages that somebody else keeps, may still have the crop from before. So a new
// focal point makes a new file, and the old one stays.
func TestANewFocalPointMakesANewCrop(t *testing.T) {
	store, storage := newURLStore(t)
	media.UseDefaultStore(store)
	defer media.UseDefaultStore(nil)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "ramp", AltText: "A ramp"}, bytes.NewReader(rampPNG(t, 400, 200)))
	if err != nil {
		t.Fatal(err)
	}
	made := func(spec string) string {
		t.Helper()
		rd, err := store.MakeRendition(ctx, img.ID, spec)
		if err != nil {
			t.Fatal(err)
		}
		return rd.File
	}
	const crop, thenSmaller, whole = "fill-100x100", "fill-200x200|width-50", "width-100|format-webp"
	middle, small, uncut := made(crop), made(thenSmaller), made(whole)

	focus(t, store, img, 390, 100)
	right := made(crop)
	if right == middle || made(thenSmaller) == small {
		t.Errorf("the crop is still %s", right)
	}
	if !strings.HasSuffix(right, "ramp.fill-100x100.at-390-100.png") {
		t.Errorf("the new crop is %s", right)
	}
	if again := made(crop); again != right {
		t.Errorf("asked again, there is %s instead of %s", again, right)
	}
	if now := made(whole); now != uncut {
		t.Errorf("a copy that is not cropped was made again: %s", now)
	}
	sizes, err := img.Renditions(ctx, crop, whole)
	want := []media.Rendition{
		{URL: store.FileURL(right), Alt: "A ramp", Width: 100, Height: 100, Focus: "95% 50%"},
		{URL: store.FileURL(uncut), Alt: "A ramp", Width: 100, Height: 50, Focus: "98% 50%"},
	}
	if err != nil || !slices.Equal(sizes, want) {
		t.Errorf("together there are %v, %v, want %v", sizes, err, want)
	}
	for i, spec := range []string{crop, whole} {
		if one, err := img.Rendition(ctx, spec); err != nil || one != want[i] {
			t.Errorf("%s is %v, %v, want %v", spec, one, err, want[i])
		}
		if one, err := store.Rendition(ctx, img.ID, spec); err != nil || one != want[i] {
			t.Errorf("%s of the store is %v, %v, want %v", spec, one, err, want[i])
		}
	}

	focus(t, store, img, 10, 100)
	left := made(crop)
	focus(t, store, img)
	if now := made(crop); now != middle || left == right || left == middle {
		t.Errorf("without a focal point the crop is %s, at the left it was %s", now, left)
	}
	for _, file := range []string{middle, right, left} {
		if readStored(t, storage, file) == "" {
			t.Errorf("%s is empty", file)
		}
	}
	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{middle, small, uncut, right, left} {
		if exists, err := storage.Exists(ctx, file); exists || err != nil {
			t.Errorf("%s stayed when the image was deleted, %v", file, err)
		}
	}
}

func TestACropIsMadeForEachImageAroundItsOwnPoint(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	points := [][]int{{390, 100}, nil, {10, 100}}
	var files []string
	for range 2 { // the second time they are all there
		files = nil
		for i, at := range points {
			id := uint(i + 1)
			img, err := store.GetImage(ctx, id)
			if err != nil {
				if img, err = store.UploadImage(ctx, media.Image{Title: "ramp"}, bytes.NewReader(rampPNG(t, 400, 200))); err != nil {
					t.Fatal(err)
				}
				focus(t, store, img, at...)
			}
			p, err := store.Rendition(ctx, id, "fill-100x100")
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, p.URL)
		}
	}
	for i, end := range []string{".at-390-100.png", "fill-100x100", ".at-10-100.png"} {
		if !strings.Contains(files[i], end) {
			t.Errorf("image %d is shown as %s, want %s", i+1, files[i], end)
		}
	}
}

// A style sheet crops as well, so it hears where the point is in the copy that it gets.
func TestWhereTheFocalPointIsInACopy(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "ramp"}, bytes.NewReader(rampPNG(t, 400, 200)))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := store.Rendition(ctx, img.ID, "fill-100x100"); err != nil || p.Focus != "" || img.FocalPoint() != "50% 50%" {
		t.Errorf("without a focal point it is at %q and %q, %v", p.Focus, img.FocalPoint(), err)
	}
	focus(t, store, img, 300, 20)
	if at := img.FocalPoint(); at != "75% 10%" {
		t.Errorf("in the original it is at %s", at)
	}
	for spec, want := range map[string]string{
		"":                      "75% 10%",
		"width-100|format-webp": "75% 10%",
		"max-9000x9000":         "75% 10%",
		"fill-100x100":          "50% 10%", // from 200 to 400 across
		"fill-400x50":           "75% 40%", // the upper 50 of 200
		"height-100|fill-50x50": "50% 10%",
	} {
		p, err := store.Rendition(ctx, img.ID, spec)
		if err != nil || p.Focus != want {
			t.Errorf("in %q it is at %s, %v, want %s", spec, p.Focus, err, want)
		}
		if tag := string(p.HTML()); !strings.HasSuffix(tag, ` style="--focal-point: `+want+`">`) {
			t.Errorf("the tag is %s", tag)
		}
	}

	// Code may have stored an image without its size.
	img.Width, img.Height = 0, 0
	focus(t, store, img, 300, 20)
	if at := img.FocalPoint(); at != "50% 50%" {
		t.Errorf("in an image without a size it is at %s", at)
	}
	for _, spec := range []string{"", "width-100", "fill-100x100"} {
		if p, err := store.Rendition(ctx, img.ID, spec); err != nil || p.Focus != "" {
			t.Errorf("in %q of an image without a size it is at %s, %v", spec, p.Focus, err)
		}
	}
}

// oddImage has columns with the names that renditions have, in a table with a name for quotes.
type oddImage struct {
	media.Image
	ImageID    uint
	FilterSpec string
	I          int
}

func (oddImage) TableName() string { return "Order" }

func TestCropsOfAnImageModelOfTheProject(t *testing.T) {
	media.RegisterImageModel(&oddImage{})
	defer media.RegisterImageModel(nil)
	store := media.NewStore(testutil.NewTestDB(t, &oddImage{}, &media.StoredRendition{}, &media.FormerFile{}), media.NewLocalBackend(t.TempDir()))
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "ramp"}, bytes.NewReader(rampPNG(t, 400, 200)))
	if err != nil {
		t.Fatal(err)
	}
	focus(t, store, img, 390, 100)
	for range 2 { // made, and then found
		if rd, err := store.MakeRendition(ctx, img.ID, "fill-100x100"); err != nil || !strings.HasSuffix(rd.File, ".at-390-100.png") {
			t.Fatalf("the crop is %+v, %v", rd, err)
		}
	}
}
