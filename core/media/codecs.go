package media

import (
	"bytes"
	"image"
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

func pngEncode(buf *bytes.Buffer, img image.Image) error {
	return png.Encode(buf, img)
}
