package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"iter"
)

// metadata goes through what a file says about its picture, by name: "Exif" in a JPEG, "eXIf"
// in a PNG.
func metadata(data []byte, format string) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		switch format {
		case "jpeg":
			for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
				marker, size := data[i+1], int(binary.BigEndian.Uint16(data[i+2:]))
				const startOfScan, app1 = 0xDA, 0xE1
				if marker == startOfScan || size < 2 || i+2+size > len(data) {
					return
				}
				if marker == app1 {
					name, body, _ := bytes.Cut(data[i+4:i+2+size], []byte{0})
					if !yield(string(name), body) {
						return
					}
				}
				i += 2 + size
			}
		case "png":
			for rest := data[8:]; len(rest) >= 12; {
				size := int64(binary.BigEndian.Uint32(rest))
				if size > int64(len(rest)-12) || !yield(string(rest[4:8]), rest[8:8+size]) {
					return
				}
				rest = rest[12+size:]
			}
		}
	}
}

// orientationOf returns the EXIF orientation of an image, 1 to 8. Without one it is 1, which means
// upright. That of a WebP does not count, because browsers do not look at it either.
func orientationOf(data []byte, format string) int {
	for name, body := range metadata(data, format) {
		switch name {
		case "Exif":
			return tiffOrientation(bytes.TrimPrefix(body, []byte{0}))
		case "eXIf":
			return tiffOrientation(body)
		}
	}
	return 1
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}
	start := int64(order.Uint32(tiff[4:]))
	if start+2 > int64(len(tiff)) {
		return 1
	}
	entries := tiff[start+2:]
	for range order.Uint16(tiff[start:]) {
		if len(entries) < 12 {
			break
		}
		const orientation = 0x0112
		if order.Uint16(entries) == orientation {
			if o := int(order.Uint16(entries[8:])); o >= 1 && o <= 8 {
				return o
			}
			break
		}
		entries = entries[12:]
	}
	return 1
}

// turn applies an EXIF orientation, so that the result is upright.
func turn(img image.Image, orientation int) image.Image {
	if orientation == 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dst := image.NewRGBA(src.Bounds())
	if orientation >= 5 {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return dst
}
