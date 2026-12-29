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

// metadata goes through what a file says about its picture, by name: "Exif", "ICC_PROFILE", "SOF2" and "DRI" in a
// JPEG, "eXIf" and "iCCP" in a PNG, "ICCP" and "ANMF" in a WebP.
func metadata(data []byte, format string) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		switch format {
		case "jpeg":
			for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
				marker, size := data[i+1], int(binary.BigEndian.Uint16(data[i+2:]))
				const progressive, startOfScan, restarts, app1, app2 = 0xC2, 0xDA, 0xDD, 0xE1, 0xE2
				if marker == startOfScan || size < 2 || i+2+size > len(data) {
					return
				}
				body := data[i+4 : i+2+size]
				var name []byte
				switch marker {
				case progressive:
					name = []byte("SOF2")
				case restarts:
					name = []byte("DRI")
				case app1, app2:
					name, body, _ = bytes.Cut(body, []byte{0})
				}
				if name != nil && !yield(string(name), body) {
					return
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

// firstFrame is where the first frame of an animated WebP begins. A GIF has that in the bounds of the frame.
func firstFrame(data []byte, format string) image.Point {
	number := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	for name, body := range metadata(data, format) {
		if name == "ANMF" && len(body) >= 6 {
			return image.Pt(number(body), number(body[3:])).Mul(2)
		}
	}
	return image.Point{}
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
		if count > 255 {
			// The part number and the part count are one byte each. Leaving the profile
			// out is better than writing numbers that wrap around.
			return encoded
		}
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

// onItsSide reports whether an EXIF orientation swaps width and height.
func onItsSide(orientation int) bool { return orientation >= 5 }

// beforeTurn returns where the part p of an upright picture of w x h is in the file, which has it in this
// EXIF orientation.
func (p part) beforeTurn(orientation int, w, h float64) part {
	switch orientation {
	case 2, 3, 6, 7:
		p.x = w - p.x - p.w
	}
	switch orientation {
	case 3, 4, 7, 8:
		p.y = h - p.y - p.h
	}
	if onItsSide(orientation) {
		return part{p.y, p.x, p.h, p.w}
	}
	return p
}

// turn applies an EXIF orientation, so that the result is upright.
func turn(img image.Image, orientation int) image.Image {
	if orientation == 1 {
		return img
	}
	b := img.Bounds()
	src, ok := img.(*image.RGBA)
	if !ok {
		src = image.NewRGBA(b)
		draw.Draw(src, b, img, b.Min, draw.Src)
	}
	w, h := b.Dx(), b.Dy()
	if onItsSide(orientation) {
		w, h = h, w
	}
	offset := func(x, y float64) int {
		at := part{x, y, 1, 1}.beforeTurn(orientation, float64(w), float64(h))
		return src.PixOffset(int(at.x), int(at.y))
	}
	start := offset(0, 0)
	right, down := offset(1, 0)-start, offset(0, 1)-start
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			copy(dst.Pix[(y*w+x)*4:][:4], src.Pix[start+x*right+y*down:][:4])
		}
	}
	return dst
}
