package media_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
)

// rampPNG is an image whose red value is each pixel's share of the way across.
func rampPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / w), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rowOf uploads a ramp, crops it, and returns the red values at both ends of a row.
func rowOf(t *testing.T, w, h int, focalX *int, spec string) (left, right int) {
	t.Helper()
	store, storage := newURLStore(t)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "ramp"}, bytes.NewReader(rampPNG(t, w, h)))
	if err != nil {
		t.Fatal(err)
	}
	if focalX != nil {
		img.FocalPointX = focalX
		if err := store.SaveImage(ctx, img); err != nil {
			t.Fatal(err)
		}
	}
	rd, err := store.Rendition(ctx, img.ID, spec)
	if err != nil {
		t.Fatal(err)
	}
	out, err := png.Decode(strings.NewReader(readStored(t, storage, rd.File)))
	if err != nil {
		t.Fatal(err)
	}
	b := out.Bounds()
	if b.Dx() != rd.Width || b.Dy() != rd.Height {
		t.Errorf("%s is %v, its row says %dx%d", spec, b, rd.Width, rd.Height)
	}
	red := func(x int) int { r, _, _, _ := out.At(x, b.Dy()/2).RGBA(); return int(r >> 8) }
	return red(0), red(b.Dx() - 1)
}

func TestFillCropsAroundTheFocalPoint(t *testing.T) {
	at := func(x int) *int { return &x }
	for _, tc := range []struct {
		name        string
		w, h        int
		focalX      *int
		spec        string
		left, right int // red values, 0 to 255 across the original
	}{
		{"centre", 400, 200, nil, "fill-100x100", 64, 191},
		{"centre, sides that do not divide evenly", 194, 97, nil, "fill-100x100", 64, 191},
		{"focal point at the right edge", 400, 200, at(390), "fill-100x100", 128, 254},
		{"focal point at the left edge", 400, 200, at(5), "fill-100x100", 0, 127},
		{"focal point after another step", 400, 200, at(300), "width-200|fill-50x100", 159, 223},
		{"enlarging", 40, 20, nil, "fill-100x100", 64, 185},
	} {
		left, right := rowOf(t, tc.w, tc.h, tc.focalX, tc.spec)
		if diff := left - tc.left; diff < -5 || diff > 5 {
			t.Errorf("%s: left edge = %d, want about %d", tc.name, left, tc.left)
		}
		if diff := right - tc.right; diff < -5 || diff > 5 {
			t.Errorf("%s: right edge = %d, want about %d", tc.name, right, tc.right)
		}
	}
}

func TestVeryWideAndTallImagesGetAThumbnail(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	for _, size := range [][2]int{{1000, 2}, {2, 1000}} {
		img, err := store.UploadImage(ctx, media.Image{Title: "thin"}, bytes.NewReader(rampPNG(t, size[0], size[1])))
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range []string{"max-400x400|format-webp", "width-100", "height-100", "fill-10x10"} {
			rd, err := store.Rendition(ctx, img.ID, spec)
			if err != nil {
				t.Errorf("%dx%d %s: %v", size[0], size[1], spec, err)
			} else if rd.Width < 1 || rd.Height < 1 {
				t.Errorf("%dx%d %s is %dx%d", size[0], size[1], spec, rd.Width, rd.Height)
			}
		}
	}
}
