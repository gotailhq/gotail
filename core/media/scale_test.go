package media

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// waves is a picture of w x h without any hard edge. From left to right it lets more of what is behind it through, up
// to alpha.
func waves(w, h int, alpha uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			wave := func(across, down float64) uint8 {
				return uint8(128 + 100*math.Sin(across*float64(x)/float64(w)+down*float64(y)/float64(h)))
			}
			img.SetNRGBA(x, y, color.NRGBA{wave(5, 1), wave(2, 4), wave(1, -6), 255 - uint8(int(alpha)*x/w)})
		}
	}
	return img
}

// mostApart is the largest difference between two pictures of one size, in any channel.
func mostApart(t *testing.T, a, b image.Image) (most int) {
	t.Helper()
	if a.Bounds() != b.Bounds() {
		t.Fatalf("one picture is %v, the other %v", a.Bounds(), b.Bounds())
	}
	for y := range a.Bounds().Dy() {
		for x := range a.Bounds().Dx() {
			p, q := color.RGBAModel.Convert(a.At(x, y)).(color.RGBA), color.RGBAModel.Convert(b.At(x, y)).(color.RGBA)
			for _, pair := range [][2]uint8{{p.R, q.R}, {p.G, q.G}, {p.B, q.B}, {p.A, q.A}} {
				most = max(most, int(pair[0])-int(pair[1]), int(pair[1])-int(pair[0]))
			}
		}
	}
	return most
}

// drawnAs is img in another kind of picture.
func drawnAs(img image.Image, to draw.Image) image.Image {
	draw.Draw(to, to.Bounds(), img, image.Point{}, draw.Src)
	return to
}

func inPlanes(img image.Image, ratio image.YCbCrSubsampleRatio) image.Image {
	b := img.Bounds()
	// As from a JPEG: room for whole blocks, with what does not belong to the picture behind it.
	padded := image.NewYCbCr(image.Rect(0, 0, b.Dx()+16, b.Dy()+16), ratio)
	for y := b.Dy() - 1; y >= 0; y-- {
		for x := b.Dx() - 1; x >= 0; x-- {
			r, g, b, _ := img.At(x, y).RGBA()
			c := padded.COffset(x, y)
			padded.Y[padded.YOffset(x, y)], padded.Cb[c], padded.Cr[c] = color.RGBToYCbCr(uint8(r>>8), uint8(g>>8), uint8(b>>8))
		}
	}
	return padded.SubImage(b)
}

// The scaler of golang.org/x/image has the same kernel. It takes far more time and memory.
func TestEveryKindOfPictureIsScaledLikeItsPixels(t *testing.T) {
	const w, h = 121, 83
	whole := waves(w, h, 0)
	kinds := map[string]image.Image{
		"RGBA":     drawnAs(whole, image.NewRGBA(whole.Rect)),
		"NRGBA":    waves(w, h, 255),
		"NRGBA64":  drawnAs(waves(w, h, 200), image.NewNRGBA64(whole.Rect)),
		"Gray":     drawnAs(whole, image.NewGray(whole.Rect)),
		"Gray16":   drawnAs(whole, image.NewGray16(whole.Rect)),
		"CMYK":     drawnAs(whole, image.NewCMYK(whole.Rect)),
		"Paletted": drawnAs(whole, image.NewPaletted(whole.Rect, color.Palette{color.Black, color.White, color.Transparent})),
	}
	for ratio := range chromaSteps {
		kinds[ratio.String()] = inPlanes(whole, ratio)
	}
	for name, img := range kinds {
		for _, kept := range []image.Rectangle{img.Bounds(), image.Rect(31, 17, 114, 82), image.Rect(120, 82, 121, 83)} {
			for _, size := range []image.Point{{40, 27}, {3, 2}, {1, 50}, {121, 83}, {200, 140}} {
				t.Run(fmt.Sprint(name, kept, size), func(t *testing.T) {
					want := image.NewRGBA(image.Rectangle{Max: size})
					xdraw.CatmullRom.Scale(want, want.Rect, img, kept, xdraw.Src, nil)
					from := part{float64(kept.Min.X), float64(kept.Min.Y), float64(kept.Dx()), float64(kept.Dy())}
					allowed := 4
					if _, ok := img.(*image.YCbCr); ok && size.X >= w { // the other scaler shows the colours in blocks
						allowed = 9
					}
					if n := mostApart(t, scale(img, from, size.X, size.Y), want); n > allowed {
						t.Errorf("a pixel is %d away from what it should be", n)
					}
				})
			}
		}
	}
}

func TestACropOfATurnedPhotoIsTheSameAsOfAnUprightOne(t *testing.T) {
	const w, h = 121, 83
	whole := drawnAs(waves(w, h, 0), image.NewRGBA(image.Rect(0, 0, w, h)))
	x, y := 30, 60
	for orientation := 1; orientation <= 8; orientation++ {
		upright := turn(whole, orientation)
		for _, spec := range []string{"fill-20x30", "max-40x40", "width-200", "width-60|fill-30x10", "format-png"} {
			filters, err := ParseFilter(spec)
			if err != nil {
				t.Fatal(err)
			}
			size := upright.Bounds().Size()
			got, err := applyFilters(&original{picture: whole, orientation: orientation, w: size.X, h: size.Y}, filters, &x, &y)
			if err != nil {
				t.Fatal(err)
			}
			want, err := applyFilters(&original{picture: upright, orientation: 1, w: size.X, h: size.Y}, filters, &x, &y)
			if err != nil {
				t.Fatal(err)
			}
			if n := mostApart(t, got, want); n > 1 {
				t.Errorf("orientation %d, %s: a pixel is %d away from what it should be", orientation, spec, n)
			}
		}
	}
}
