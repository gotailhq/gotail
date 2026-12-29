package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"

	"github.com/deepteams/webp"

	"gotail.org/internal/refusal"
)

// MaxImagePixels is the largest image accepted or made, width times height. A small file can
// describe a huge picture, and decoding it takes up to 4 bytes of memory a pixel.
const MaxImagePixels = 128_000_000

// MaxImageDimension is the longest side accepted for an image. The pixels limit alone allows
// a one-pixel-wide picture to be millions of pixels long, and scaling such a strip makes
// weights for all of its pixels at once.
const MaxImageDimension = 16384

var formatExts = map[string]string{"jpeg": ".jpg", "png": ".png", "gif": ".gif", "webp": ".webp", svgFormat: ".svg"}

// imageHeader reads the format and size of an image from its first bytes, and those of an SVG from all of it.
func imageHeader(data []byte) (format string, w, h int, err error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || formatExts[format] == "" {
		if w, h, err := svgSize(data); w > 0 || err != nil {
			return svgFormat, w, h, err
		}
		return "", 0, 0, refusal.New("This is not a JPEG, PNG, GIF, WebP or SVG image.")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return "", 0, 0, refusal.New("This image has no width or height.")
	}
	return format, cfg.Width, cfg.Height, nil
}

// original is an image that copies are made of.
type original struct {
	data        []byte
	format      string
	picture     image.Image // as the file has it, which may be on its side; none for an SVG
	orientation int         // see turn
	w, h        int         // of the upright picture
}

func decodeImage(data []byte) (*original, error) {
	format, w, h, err := imageHeader(data)
	if err != nil {
		return nil, err
	}
	if w > MaxImageDimension || h > MaxImageDimension {
		return nil, refusal.New("The image is %dx%d; each side may be at most %d pixels.",
			w, h, MaxImageDimension)
	}
	if int64(w)*int64(h) > MaxImagePixels {
		return nil, refusal.New("The image is %dx%d, and the limit is %d million pixels.",
			w, h, MaxImagePixels/1_000_000)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		why := refusal.New("The image is damaged and cannot be read.")
		if format == "jpeg" && isRestarted(data) {
			why = refusal.New("The file is fine, but GoTail cannot read this kind of JPEG. Save it again as a normal JPEG with an image editor, and upload that one.")
		}
		return nil, fmt.Errorf("%w (%s: %w)", why, format, err)
	}
	if canvas := image.Rect(0, 0, w, h); img.Bounds() != canvas { // the first frame of an animation may be smaller
		whole := image.NewRGBA(canvas)
		draw.Draw(whole, img.Bounds().Add(firstFrame(data, format)), img, img.Bounds().Min, draw.Src)
		img = whole
	}
	orientation := orientationOf(data, format)
	if onItsSide(orientation) {
		w, h = h, w
	}
	return &original{data, format, img, orientation, w, h}, nil
}

// isRestarted reports whether a JPEG is progressive, has restart markers, and fewer pixels for its colours. Go looks for the markers in
// the wrong places then.
func isRestarted(data []byte) bool {
	isHalved, hasRestarts := false, false
	for name, body := range metadata(data, "jpeg") {
		switch name {
		case "SOF2":
			isHalved = len(body) > 7 && body[7] != 0x11 // how many blocks the brightness has for one of each colour
		case "DRI":
			hasRestarts = !bytes.Equal(body, []byte{0, 0})
		}
	}
	return isHalved && hasRestarts
}

// encodeImage takes the ICC profile of the original, or nil.
func encodeImage(img image.Image, format string, quality int, profile []byte) ([]byte, error) {
	if quality == 0 {
		quality = DefaultQuality
	}
	var buf bytes.Buffer
	var err error
	switch format {
	case "webp":
		options := webp.DefaultOptions()
		options.Quality = float32(quality)
		options.ICC = profile
		if _, ok := img.(*image.YCbCr); ok {
			img = flatten(img) // the encoder would ask for every pixel by itself
		}
		err = webp.Encode(&buf, img, options)
	case "jpeg":
		err = jpeg.Encode(&buf, flatten(img), &jpeg.Options{Quality: quality})
	case "png":
		err = png.Encode(&buf, img)
	default:
		err = errors.New("unsupported output format")
	}
	if err != nil {
		return nil, fmt.Errorf("media: encoding %s: %w", format, err)
	}
	if profile != nil && format != "webp" {
		return withProfile(buf.Bytes(), format, profile), nil
	}
	return buf.Bytes(), nil
}

// flatten composites img onto white, for a format without an alpha channel.
func flatten(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}
