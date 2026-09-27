package media

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
)

func jpegDecode(data []byte) (image.Image, error) {
	return jpeg.Decode(bytes.NewReader(data))
}

func pngDecode(data []byte) (image.Image, error) {
	return png.Decode(bytes.NewReader(data))
}

func gifDecode(data []byte) (image.Image, error) {
	g, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return g, nil
}

func jpegEncode(buf *bytes.Buffer, img image.Image, quality int) error {
	return jpeg.Encode(buf, img, &jpeg.Options{Quality: quality})
}

// flatten composites img onto white, dropping the alpha channel. A format
// without transparency needs something where the transparency was, and the page
// an image is placed on is usually light.
func flatten(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}

func pngEncode(buf *bytes.Buffer, img image.Image) error {
	return png.Encode(buf, img)
}
