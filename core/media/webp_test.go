package media

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/deepteams/webp/animation"
	xwebp "golang.org/x/image/webp"

	"gotail.org/internal/testutil"
)

// Read with another decoder, because one library can make the same mistake twice.
func TestWebPKeepsTheColourOfTransparentParts(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			src.SetNRGBA(x, y, color.NRGBA{R: 230, G: 40, B: 60, A: 128})
		}
	}
	for _, spec := range []string{"format-webp", "max-16x16|format-webp"} {
		filters, err := ParseFilter(spec)
		if err != nil {
			t.Fatal(err)
		}
		img, err := applyFilters(&original{picture: src, orientation: 1, w: 32, h: 32}, filters, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, err := encodeImage(img, "webp", 80, nil)
		if err != nil {
			t.Fatal(err)
		}
		back, err := xwebp.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if c := color.NRGBAModel.Convert(back.At(8, 8)).(color.NRGBA); c.R < 200 || c.A != 128 {
			t.Errorf("%s: a red of 230 became %v", spec, c)
		}
	}
}

func TestAnimatedWebPIsAccepted(t *testing.T) {
	var file bytes.Buffer
	enc := animation.NewEncoder(&file, 40, 30, nil)
	for _, shade := range []uint8{40, 200} {
		frame := image.NewNRGBA(image.Rect(0, 0, 40, 30))
		for i := range frame.Pix {
			frame.Pix[i] = shade | uint8(i%4/3*255)
		}
		if err := enc.AddFrame(frame, 100*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	s := NewStore(testutil.NewTestDB(t, &Image{}, &StoredRendition{}, &FormerFile{}), NewLocalBackend(t.TempDir()))
	img, err := s.UploadImage(t.Context(), Image{Title: "Animated", OriginalFilename: "a.webp"}, &file)
	if err != nil {
		t.Fatal(err)
	}
	if img.Width != 40 || img.Height != 30 || !strings.HasSuffix(img.File, ".webp") {
		t.Errorf("stored as %+v", img)
	}
	if _, err := s.MakeRendition(t.Context(), img.ID, "max-20x20|format-webp"); err != nil {
		t.Errorf("a thumbnail: %v", err)
	}
}
