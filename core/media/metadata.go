package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/draw"
	"io"
	"iter"
	"slices"
)

// metadata goes through what a file says about its picture, by name: "Exif" and "ICC_PROFILE" in a
// JPEG, "eXIf" and "iCCP" in a PNG, "ICCP" in a WebP.
func metadata(data []byte, format string) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		switch format {
		case "jpeg":
			for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
				marker, size := data[i+1], int(binary.BigEndian.Uint16(data[i+2:]))
				const startOfScan, app1, app2 = 0xDA, 0xE1, 0xE2
				if marker == startOfScan || size < 2 || i+2+size > len(data) {
					return
				}
				if marker == app1 || marker == app2 {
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
		case "webp":
			for rest := data[12:]; len(rest) >= 8; {
				size := int64(binary.LittleEndian.Uint32(rest[4:]))
				if size > int64(len(rest)-8) || !yield(string(rest[:4]), rest[8:8+size]) {
					return
				}
				rest = rest[min(8+size+size%2, int64(len(rest))):]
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

// colorProfile returns the ICC profile of an image, which says how strong its colours are: the red of a
// phone is redder than that of the web. It is nil when browsers need none to show a copy, which is
// always in RGB.
func colorProfile(data []byte, format string) []byte {
	var profile []byte
	for name, body := range metadata(data, format) {
		switch name {
		case "ICC_PROFILE":
			profile = append(profile, body[min(2, len(body)):]...) // after which part it is, and of how many
		case "iCCP":
			_, body, _ = bytes.Cut(body, []byte{0})
			if r, err := zlib.NewReader(bytes.NewReader(body[min(1, len(body)):])); err == nil {
				profile, _ = io.ReadAll(io.LimitReader(r, 4<<20))
			}
		case "ICCP":
			profile = body
		}
	}
	if len(profile) < 128 || string(profile[16:20]) != "RGB " || bytes.Contains(profile, []byte("sRGB IEC61966")) {
		return nil
	}
	return profile
}

// withProfile puts an ICC profile into a JPEG or a PNG that this package has encoded.
func withProfile(encoded []byte, format string, profile []byte) []byte {
	var chunk []byte
	at := 2 // behind the first marker of a JPEG
	switch format {
	case "jpeg":
		const most = 0xFFFF - 16 // in one part
		count := (len(profile) + most - 1) / most
		n := 0
		for part := range slices.Chunk(profile, most) {
			n++
			chunk = binary.BigEndian.AppendUint16(append(chunk, 0xFF, 0xE2), uint16(len(part)+16))
			chunk = append(append(chunk, "ICC_PROFILE\x00"...), byte(n), byte(count))
			chunk = append(chunk, part...)
		}
	case "png":
		at = 33 // behind IHDR
		body := bytes.NewBufferString("iCCPprofile\x00\x00")
		w := zlib.NewWriter(body)
		_, _ = w.Write(profile)
		_ = w.Close()
		chunk = append(binary.BigEndian.AppendUint32(nil, uint32(body.Len()-4)), body.Bytes()...)
		chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(body.Bytes()))
	}
	return slices.Insert(encoded, at, chunk...)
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
